//! The native client uses Orbit's normal loopback HTTP API. It does not open
//! services.json, mutate services directly or follow server-provided file paths.
use base64::{engine::general_purpose::STANDARD, Engine};
use serde_json::{json, Value};
use std::{
    fs::File,
    io::Read,
    path::PathBuf,
    sync::{
        atomic::{AtomicBool, Ordering},
        mpsc::{self, Receiver, RecvTimeoutError, Sender},
        Arc,
    },
    thread,
    time::{Duration, Instant},
};

pub const LOGIN_REQUIRED: &str = "需要登录";
const OFFLINE: &str = "无法连接本机 Orbit，请检查后台和端口";
const INVALID: &str = "本机服务响应异常，请检查 Orbit 版本和端口";
const UNSUPPORTED: &str = "不支持此操作或参数";
const PERIOD: Duration = Duration::from_secs(3);
const MAX_RESPONSE: u64 = 24 << 20;

type Outcome = Result<Value, String>;

pub struct Reply {
    pub op: String,
    pub result: Outcome,
}

enum Message {
    Poll,
    Visibility,
    Action(String, Value),
    Credentials(Option<String>),
    Stop,
}

#[derive(Default)]
struct Signals {
    hidden: AtomicBool,
    polling: AtomicBool,
    closing: AtomicBool,
}

pub struct Client {
    tx: Sender<Message>,
    rx: Receiver<Reply>,
    signals: Arc<Signals>,
}

impl Client {
    pub fn new(port: u16, config: PathBuf) -> Self {
        let (tx, requests) = mpsc::channel();
        let (replies, rx) = mpsc::channel();
        let signals = Arc::new(Signals::default());
        let worker = signals.clone();
        thread::spawn(move || {
            Session::new(port, config).run(requests, replies, &worker);
        });
        Self { tx, rx, signals }
    }

    pub fn poll(&self) {
        if !self.signals.polling.swap(true, Ordering::AcqRel) {
            let _ = self.tx.send(Message::Poll);
        }
    }

    pub fn recv(&self) -> Option<Reply> {
        self.rx.try_recv().ok()
    }

    /// GETs take a JSON object of query parameters. For writes use the normal
    /// Web JSON body. Named service actions also populate the action field.
    pub fn action(&self, op: &str, args: Value) {
        let _ = self.tx.send(Message::Action(op.to_owned(), args));
    }

    pub fn visible(&self, visible: bool) {
        if self.signals.hidden.swap(!visible, Ordering::AcqRel) != !visible {
            let _ = self.tx.send(Message::Visibility);
        }
    }

    /// Only submit credentials explicitly entered in the login UI. The worker
    /// sends them only after an Orbit Basic challenge. No disk persistence.
    pub fn login(&self, user: &str, password: &str) {
        let header = if user.is_empty()
            || user.contains(':')
            || user.chars().any(char::is_control)
            || password.is_empty()
            || user.len() + password.len() > 4096
        {
            String::new()
        } else {
            format!("Basic {}", STANDARD.encode(format!("{user}:{password}")))
        };
        let _ = self.tx.send(Message::Credentials(Some(header)));
    }

    pub fn logout(&self) {
        let _ = self.tx.send(Message::Credentials(None));
    }
}

impl Drop for Client {
    fn drop(&mut self) {
        // Don't wait on a slow OS service action in the UI thread. An in-flight
        // request is bounded by its timeout; queued actions are discarded.
        self.signals.closing.store(true, Ordering::Release);
        let _ = self.tx.send(Message::Stop);
    }
}

struct Session {
    agent: ureq::Agent,
    base: String,
    key_file: PathBuf,
    access: Access,
}

enum Access {
    Unknown,
    Local,
    Login,
    Basic(String),
}

impl Session {
    fn new(port: u16, config: PathBuf) -> Self {
        let key_file = if config.is_dir() {
            config.join("operator.key")
        } else {
            config.with_file_name("operator.key")
        };
        Self {
            agent: ureq::AgentBuilder::new()
                .redirects(0)
                .try_proxy_from_env(false)
                .timeout_connect(Duration::from_secs(1))
                .timeout(Duration::from_secs(15))
                .build(),
            base: format!("http://127.0.0.1:{port}/api/"),
            key_file,
            access: Access::Unknown,
        }
    }

    fn run(mut self, rx: Receiver<Message>, tx: Sender<Reply>, signals: &Signals) {
        let send = |op: String, result| {
            if tx.send(Reply { op, result }).is_ok() {
                crate::wake();
            }
        };
        let mut due = Instant::now();
        while !signals.closing.load(Ordering::Acquire) {
            let paused =
                signals.hidden.load(Ordering::Acquire) || matches!(self.access, Access::Login);
            let incoming = if paused {
                rx.recv().map_err(|_| RecvTimeoutError::Disconnected)
            } else {
                rx.recv_timeout(due.saturating_duration_since(Instant::now()))
            };
            if signals.closing.load(Ordering::Acquire) {
                break;
            }
            let fresh = match incoming {
                Ok(Message::Stop) | Err(RecvTimeoutError::Disconnected) => break,
                Ok(Message::Visibility) | Err(RecvTimeoutError::Timeout) => {
                    if signals.hidden.load(Ordering::Acquire)
                        || matches!(self.access, Access::Login)
                    {
                        continue;
                    }
                    false
                }
                Ok(Message::Poll) => {
                    signals.polling.store(false, Ordering::Release);
                    true
                }
                Ok(Message::Credentials(None)) => {
                    self.access = Access::Unknown;
                    true
                }
                Ok(Message::Credentials(Some(header))) => {
                    if header.is_empty() || !matches!(self.access, Access::Login) {
                        send("state".into(), Err(LOGIN_REQUIRED.into()));
                        continue;
                    }
                    self.access = Access::Basic(header);
                    true
                }
                Ok(Message::Action(op, mut args)) => {
                    let (path, write) = match route(&op, &mut args) {
                        Ok(route) => route,
                        Err(reason) => {
                            send(op, Err(reason));
                            continue;
                        }
                    };
                    if path != "state" && matches!(self.access, Access::Unknown) {
                        let check = self.call("state", false, &Value::Null);
                        let failure = check.as_ref().err().cloned();
                        send("state".into(), check);
                        due = Instant::now() + PERIOD;
                        if let Some(reason) = failure {
                            send(op, Err(reason));
                            continue;
                        }
                        if signals.closing.load(Ordering::Acquire) {
                            break;
                        }
                    }
                    let result = self.call(path, write, &args);
                    let refresh = write
                        && !matches!(self.access, Access::Login)
                        && !signals.hidden.load(Ordering::Acquire);
                    send(op, result);
                    if !refresh || signals.closing.load(Ordering::Acquire) {
                        continue;
                    }
                    // A command can time out after the server has acted. Refresh
                    // actual state even after errors, never repeat the command.
                    true
                }
            };
            let args = if fresh {
                json!({"fresh":1})
            } else {
                Value::Null
            };
            send("state".into(), self.call("state", false, &args));
            due = Instant::now() + PERIOD;
        }
    }

    fn key(&self) -> Option<String> {
        // Config paths are supplied by the local launcher, never from a
        // response. Don't resolve credentials through shares or file links.
        let name = self.key_file.to_string_lossy();
        if name.starts_with(r"\\")
            || name.starts_with("//")
            || !self.key_file.symlink_metadata().ok()?.is_file()
        {
            return None;
        }
        let file = File::open(&self.key_file).ok()?;
        let info = file.metadata().ok()?;
        if !info.is_file() || info.len() > 4096 {
            return None;
        }
        let mut key = String::new();
        file.take(4097).read_to_string(&mut key).ok()?;
        let key = key.trim();
        if (24..=4096).contains(&key.len()) && key.bytes().all(|b| b.is_ascii_graphic()) {
            Some(key.into())
        } else {
            None
        }
    }

    fn call(&mut self, path: &str, write: bool, args: &Value) -> Outcome {
        let state = path == "state";
        if !state {
            match self.access {
                Access::Unknown => return Err(OFFLINE.into()),
                Access::Login => return Err(LOGIN_REQUIRED.into()),
                _ => {}
            }
        }
        let url = format!("{}{path}", self.base);
        let mut req = if write {
            let secs = if args["windowsPrompt"] == true {
                150
            } else {
                55
            };
            self.agent.post(&url).timeout(Duration::from_secs(secs))
        } else {
            query(self.agent.get(&url), args)?
        };
        req = req.set("X-Orbit", "1").set("Accept", "application/json");
        match &self.access {
            Access::Basic(header) => req = req.set("Authorization", header),
            Access::Local if !matches!(path, "state" | "units" | "probe" | "ready") => {
                if let Some(key) = self.key() {
                    req = req.set("X-Orbit-Key", &key);
                }
            }
            _ => {}
        }
        let reply = if write {
            req.send_json(args)
        } else {
            req.call()
        };
        match reply {
            Ok(response) if response.status() == 200 => {
                let marker = response.header("X-Orbit-Stream") == Some("1");
                let mut raw = Vec::new();
                let data = response
                    .into_reader()
                    .take(MAX_RESPONSE + 1)
                    .read_to_end(&mut raw)
                    .ok()
                    .filter(|&n| n as u64 <= MAX_RESPONSE)
                    .and_then(|_| serde_json::from_slice::<Value>(&raw).ok())
                    .ok_or_else(|| {
                        self.access = Access::Unknown;
                        INVALID.to_owned()
                    })?;
                if state {
                    // Validate Orbit's local snapshot before accessing operator.key.
                    if !marker || !data["config"].is_object() || !data["tail"].is_object() {
                        self.access = Access::Unknown;
                        return Err(INVALID.into());
                    }
                    if !matches!(self.access, Access::Basic(_)) {
                        self.access = Access::Local;
                    }
                }
                Ok(data)
            }
            Err(ureq::Error::Status(401, response)) => {
                if response
                    .header("WWW-Authenticate")
                    .is_some_and(|value| value.split(',').next() == Some("Basic realm=\"Orbit\""))
                {
                    self.access = Access::Login;
                    Err(LOGIN_REQUIRED.into())
                } else {
                    self.access = Access::Unknown;
                    Err(INVALID.into())
                }
            }
            Err(ureq::Error::Status(code, response)) => {
                if state {
                    self.access = Access::Unknown;
                }
                Err(error_message(code, response))
            }
            Err(ureq::Error::Transport(_)) => {
                self.access = Access::Unknown;
                Err(OFFLINE.into())
            }
            _ => {
                self.access = Access::Unknown;
                Err(INVALID.into())
            }
        }
    }
}

// No caller-supplied URL, alternate authority, redirect or proxy can receive
// credentials. GET query fields are restricted to the non-secret public API.
fn route<'a>(op: &'a str, args: &mut Value) -> Result<(&'a str, bool), String> {
    if !args.is_object() && !args.is_null() {
        return Err(UNSUPPORTED.into());
    }
    match op {
        "state" | "units" | "operator" | "program" | "logs" | "listener" | "ready" | "probe"
        | "activity" | "plugins" | "apps" | "tool-services" | "health" | "jobs" | "network"
        | "network/traffic" | "fleet" | "settings/account" => Ok((op, false)),
        "smartclash" => Ok((op, args["op"].is_string())),
        "plugins/toggle"
        | "tool-services/startup"
        | "apps/save"
        | "apps/remove"
        | "apps/check"
        | "apps/run" => Ok((op, true)),
        "tool-services/register" => Ok(("tool-services", true)),
        "action" if valid_action(args["action"].as_str().unwrap_or_default()) => Ok((op, true)),
        action if valid_action(action) => {
            args["action"] = json!(action);
            if args.get("port").is_none() {
                let source = if action == "save" {
                    "previous"
                } else {
                    "service"
                };
                args["port"] = json!(args[source]["port"].as_u64().unwrap_or_default());
            }
            Ok(("action", true))
        }
        _ => Err(UNSUPPORTED.into()),
    }
}

fn valid_action(action: &str) -> bool {
    matches!(
        action,
        "start"
            | "stop"
            | "restart"
            | "remove"
            | "save"
            | "mount"
            | "unmount"
            | "repair"
            | "restrict"
            | "renew"
            | "forget"
            | "import"
            | "saveWorkspace"
            | "removeWorkspace"
    )
}

fn query(mut request: ureq::Request, args: &Value) -> Result<ureq::Request, String> {
    if let Some(params) = args.as_object() {
        for (key, value) in params {
            if !matches!(
                key.as_str(),
                "port" | "remote" | "workspace" | "fresh" | "host" | "udp" | "since" | "live"
            ) {
                return Err(UNSUPPORTED.into());
            }
            let param = match value {
                Value::Bool(flag) => u8::from(*flag).to_string(),
                Value::Number(n) => n.to_string(),
                Value::String(s) if s.len() <= 512 => s.clone(),
                _ => return Err(UNSUPPORTED.into()),
            };
            request = request.query(key, &param);
        }
    }
    Ok(request)
}

// Never forward a raw server body, OS error, credential, path or URL to the UI.
fn error_message(status: u16, response: ureq::Response) -> String {
    let mut message = String::new();
    let _ = response
        .into_reader()
        .take(768)
        .read_to_string(&mut message);
    let s = message.trim();
    match s {
        "服务已变化，请重新编辑"
        | "服务已被修改，请刷新后重新编辑"
        | "配置已变化，请刷新后重试"
        | "本机端口已添加"
        | "请先关闭此服务的 Tailscale 共享"
        | "请先停止托管程序"
        | "请先停止托管程序，再修改启动配置或端口"
        | "请先关联系统服务"
        | "请先启用对应的工具插件"
        | "请检查服务名称和图标"
        | "请在更多选项中检查系统服务名"
        | "请选用 HTTP、HTTPS 或 TCP 协议"
        | "网页路径应从 / 开始，TCP 服务无需路径"
        | "端口范围为 1 至 65535"
        | "请换一个端口，这个端口由 Orbit 使用"
        | "本机端口未监听，请先启动服务"
        | "请检查共享状态和远程端口"
        | "外部规则仅供查看"
        | "请检查共享时长"
        | "仅本人共享只支持 HTTP 网页"
        | "节点不匹配"
        | "共享规则已变化，请刷新"
        | "服务状态已变化，请刷新后重试"
        | "此操作可能中断当前连接，请在服务详情手动确认"
        | "请核对操作权限和代理连接影响"
        | "SmartClash 插件已停用"
        | "请先启用插件"
        | "另一项操作正在执行，请稍后重试"
        | "其他页面已修改配置，请刷新后重试"
        | "请先在节点组中加入可用节点"
        | "订阅下载失败，请检查网址或网络"
        | "订阅下载超时，请稍后重试"
        | "请使用公网 HTTPS 订阅地址，不支持本机、内网或保留地址"
        | "未能解析订阅域名，请检查 DNS 和网络连接"
        | "订阅域名指向内网或保留地址，已阻止连接"
        | "检测到代理 Fake-IP，无法获取已验证的公网地址，请检查加密 DNS 或粘贴订阅内容"
        | "订阅服务器证书验证失败，请检查域名、系统时间或证书"
        | "无法连接订阅服务器，请检查网络或稍后重试"
        | "没有找到支持的有效节点，请确认订阅格式或套餐是否过期"
        | "订阅重复，请使用更新按钮"
        | "预览已过期，请重新导入"
        | "请检查端口、测速目标与时间设置"
        | "请检查组名、顺序和延迟上限，组名不能重复"
        | "请先关闭代理再移除最后一个组"
        | "没有可测速节点"
        | "请安装 Mihomo 或指定 SMARTCLASH_MIHOMO 后重启" => s.to_owned(),
        "请先验证本机托管密钥" | "请先验证本机操作权限" | "请验证本机操作密钥" => {
            "请检查本机配置目录中的 operator.key 和读取权限".into()
        }
        _ => match status {
            403 => "没有操作权限，请检查本机密钥或插件启用状态".into(),
            404 => "未找到对应服务或功能，请刷新后重试".into(),
            409 => "配置或运行状态已变化，请刷新后重试".into(),
            503 => "后台暂不可用，请稍后重试".into(),
            _ => format!("操作未完成（HTTP {status}），请检查配置及运行状态"),
        },
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::{
        fs,
        io::{BufRead, BufReader, Write},
        net::{TcpListener, TcpStream},
    };

    const SNAPSHOT: &str = r#"{"host":"fixture","config":{"services":[]},"tail":{"online":true}}"#;
    const FAKE_KEY: &str = "test-local-operator-credential";

    struct Fixture {
        listener: TcpListener,
        path: PathBuf,
    }

    struct Received {
        head: String,
        body: Value,
    }

    impl Fixture {
        fn new() -> Self {
            let listener = TcpListener::bind("127.0.0.1:0").unwrap();
            listener.set_nonblocking(true).unwrap();
            let path = std::env::temp_dir().join(format!(
                "orbit-api-{}-{}-{:?}",
                std::process::id(),
                listener.local_addr().unwrap().port(),
                thread::current().id()
            ));
            fs::create_dir(&path).unwrap();
            fs::write(path.join("operator.key"), FAKE_KEY).unwrap();
            Self { listener, path }
        }

        fn client(&self) -> Client {
            Client::new(
                self.listener.local_addr().unwrap().port(),
                self.path.join("services.json"),
            )
        }

        fn accept(&self) -> TcpStream {
            let until = Instant::now() + Duration::from_secs(4);
            loop {
                match self.listener.accept() {
                    Ok((stream, _)) => {
                        stream.set_nonblocking(false).unwrap();
                        stream
                            .set_read_timeout(Some(Duration::from_secs(3)))
                            .unwrap();
                        return stream;
                    }
                    Err(e)
                        if e.kind() == std::io::ErrorKind::WouldBlock && Instant::now() < until =>
                    {
                        thread::sleep(Duration::from_millis(5))
                    }
                    Err(e) => panic!("fixture did not receive request: {e}"),
                }
            }
        }

        fn answer(&self, expected: &str, status: u16, payload: &str) -> Received {
            let mut stream = self.accept();
            let mut reader = BufReader::new(&stream);
            let mut head = String::new();
            while !head.ends_with("\r\n\r\n") {
                assert_ne!(reader.read_line(&mut head).unwrap(), 0);
            }
            assert_eq!(head.lines().next().unwrap(), format!("{expected} HTTP/1.1"));
            let head = head.to_ascii_lowercase();
            assert!(head.contains("\r\nx-orbit: 1\r\n"));
            let size = head
                .lines()
                .find_map(|s| s.strip_prefix("content-length: "))
                .map(|s| s.parse::<usize>().unwrap())
                .unwrap_or_default();
            let mut bytes = vec![0; size];
            reader.read_exact(&mut bytes).unwrap();
            let body = if bytes.is_empty() {
                Value::Null
            } else {
                serde_json::from_slice(&bytes).unwrap()
            };
            let extra = match status {
                401 => "WWW-Authenticate: Basic realm=\"Orbit\", charset=\"UTF-8\"\r\n",
                302 => "Location: /api/unexpected\r\n",
                _ => "X-Orbit-Stream: 1\r\n",
            };
            write!(stream, "HTTP/1.1 {status} Result\r\n{extra}Connection: close\r\nContent-Type: application/json\r\nContent-Length: {}\r\n\r\n{payload}", payload.len()).unwrap();
            Received { head, body }
        }
    }

    impl Drop for Fixture {
        fn drop(&mut self) {
            let _ = fs::remove_file(self.path.join("operator.key"));
            let _ = fs::remove_dir(&self.path);
        }
    }

    fn reply(client: &Client, op: &str) -> Outcome {
        let reply = client.rx.recv_timeout(Duration::from_secs(3)).unwrap();
        assert_eq!(reply.op, op);
        reply.result
    }

    #[test]
    fn state_and_service_actions_use_the_original_payloads() {
        let f = Fixture::new();
        let c = f.client();
        let first = f.answer("GET /api/state", 200, SNAPSHOT);
        assert!(!first.head.contains("x-orbit-key"));
        assert_eq!(
            reply(&c, "state").unwrap(),
            serde_json::from_str::<Value>(SNAPSHOT).unwrap()
        );

        let service = json!({"port":3170,"remote":3170,"name":"test","protocol":"http"});
        c.action(
            "mount",
            json!({"service":service,"dns":"example.test","selfOnly":true,"minutes":60}),
        );
        let req = f.answer("POST /api/action", 200, "{}");
        assert!(req.head.contains(FAKE_KEY));
        assert_eq!(
            req.body,
            json!({"action":"mount","service":service,"port":3170,
            "dns":"example.test","selfOnly":true,"minutes":60})
        );
        reply(&c, "mount").unwrap();
        f.answer("GET /api/state?fresh=1", 200, SNAPSHOT);
        reply(&c, "state").unwrap();

        c.visible(false);
        c.action("plugins", json!({}));
        assert!(f
            .answer("GET /api/plugins", 200, r#"{"plugins":[]}"#)
            .head
            .contains(FAKE_KEY));
        reply(&c, "plugins").unwrap();
        c.action("smartclash", json!({}));
        f.answer("GET /api/smartclash", 200, r#"{"revision":"1"}"#);
        reply(&c, "smartclash").unwrap();
        let body = json!({"op":"preview","revision":"1","data":"fake"});
        c.action("smartclash", body.clone());
        assert_eq!(
            f.answer("POST /api/smartclash", 200, r#"{"ticket":"fixture"}"#)
                .body,
            body
        );
        assert_eq!(reply(&c, "smartclash").unwrap()["ticket"], "fixture");
        c.visible(true);
        f.answer("GET /api/state", 200, SNAPSHOT);
        reply(&c, "state").unwrap();
    }

    #[test]
    fn basic_is_challenged_only_and_logout_clears_credentials() {
        let f = Fixture::new();
        let c = f.client();
        let first = f.answer("GET /api/state", 401, "");
        assert!(!first.head.contains("authorization:"));
        assert_eq!(reply(&c, "state").unwrap_err(), LOGIN_REQUIRED);
        c.login("演示", "example:123");
        let second = f.answer("GET /api/state?fresh=1", 200, SNAPSHOT);
        let encoded = STANDARD.encode("演示:example:123").to_ascii_lowercase();
        assert!(second
            .head
            .contains(&format!("authorization: basic {encoded}\r\n")));
        assert!(!second.head.contains("x-orbit-key:"));
        reply(&c, "state").unwrap();
        c.logout();
        let last = f.answer("GET /api/state?fresh=1", 401, "");
        assert!(!last.head.contains("authorization:"));
        assert_eq!(reply(&c, "state").unwrap_err(), LOGIN_REQUIRED);
    }

    #[test]
    fn redirects_and_unexpected_error_bodies_stay_private() {
        let f = Fixture::new();
        let c = f.client();
        f.answer("GET /api/state", 200, SNAPSHOT);
        reply(&c, "state").unwrap();
        c.action("logs", json!({"port":3170}));
        f.answer(
            "GET /api/logs?port=3170",
            400,
            "https://sub.example.test/?token=private-data",
        );
        let reason = reply(&c, "logs").unwrap_err();
        assert!(!reason.contains("private-data"));
        c.action("plugins", json!({}));
        f.answer("GET /api/plugins", 302, "");
        assert_eq!(reply(&c, "plugins").unwrap_err(), INVALID);
        assert!(f.listener.accept().is_err());
    }

    #[test]
    fn invalid_routes_and_stale_service_edits() {
        for bad in [
            "http://example.org",
            "../config",
            "//example.org",
            "action?op=remove",
            "expire",
        ] {
            assert!(route(bad, &mut json!({})).is_err());
        }
        let mut edit = json!({"service":{"port":2100},"previous":{"port":2099}});
        assert_eq!(route("save", &mut edit).unwrap(), ("action", true));
        assert_eq!(edit["port"], 2099);
        assert_eq!(edit["previous"]["port"], 2099);
        for operation in ["start", "stop", "restart", "unmount", "remove"] {
            let mut args = json!({"service":{"port":2100},"expectedExpiry":3555});
            assert_eq!(route(operation, &mut args).unwrap(), ("action", true));
            assert_eq!(args["action"], operation);
            assert_eq!(args["expectedExpiry"], 3555);
            assert_eq!(args["port"], 2100);
        }
    }
}
