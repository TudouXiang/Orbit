#![windows_subsystem = "windows"]
mod api;
mod extensions;
mod services;
mod sky;
mod theme;
mod windows;
use eframe::egui::*;
use serde_json::{json, Value as V};
use std::{
    path::PathBuf,
    sync::mpsc,
    time::{Duration, Instant},
};
use theme::*;
use windows::Event;

// The GUI context is replaced on every tray restore. Notify the current
// viewport or wake the sleeping main thread, even if send races with hide.
#[derive(Default)]
struct Signal {
    pending: bool,
    window: Option<Context>,
}
static NOTIFY: std::sync::LazyLock<(std::sync::Mutex<Signal>, std::sync::Condvar)> =
    std::sync::LazyLock::new(Default::default);
fn wake() {
    let (state, ready) = &*NOTIFY;
    let window = {
        let mut state = state.lock().unwrap();
        state.pending = true;
        state.window.clone()
    };
    ready.notify_one();
    if let Some(ctx) = window {
        ctx.request_repaint();
    }
}
fn wait_hidden() {
    let (state, ready) = &*NOTIFY;
    let mut state = ready
        .wait_while(state.lock().unwrap(), |s| !s.pending)
        .unwrap();
    state.pending = false;
}
const TABS: [&str; 7] = [
    "本机服务",
    "端口发现",
    "Tailscale",
    "插件管理",
    "智能分流",
    "活动记录",
    "设置",
];
const LINKS: [&str; 7] = [
    "",
    "#discover",
    "#tailscale",
    "#plugins",
    "#smartclash",
    "#history",
    "",
];
const LABELS: [&str; 7] = [
    "搜索服务或端口",
    "搜索端口、进程或 PID",
    "查找本机端口或共享地址",
    "搜索插件或用途",
    "搜索节点或来源",
    "筛选操作记录",
    "",
];
#[derive(PartialEq)]
enum Dialog {
    None,
    Edit,
    Confirm,
    Share,
    Quick,
    Logs,
}
struct Desk {
    client: api::Client,
    rx: mpsc::Receiver<Event>,
    port: u16,
    config: PathBuf,
    logo: Option<TextureHandle>,
    state: V,
    plugins: V,
    smart: V,
    tab: usize,
    query: String,
    focus: bool,
    filter: usize,
    dialog: Dialog,
    title: String,
    op: String,
    draft: V,
    previous: V,
    form: [String; 6],
    err: String,
    login: bool,
    user: String,
    pwd: String,
    busy: bool,
    hidden: bool,
    exiting: bool,
    start: Instant,
    last_smart: Instant,
    note: String,
    message: Option<(String, Instant)>,
    key: String,
    attached: bool,
    smart_pending: bool,
    quick: String,
    quick_focus: bool,
}
fn report() {
    use std::io::Write;
    let (tray, hotkey, error) = windows::status();
    let _ = writeln!(
        std::io::stdout(),
        "{}",
        json!({"ready":true,"tray":tray,"hotkey":hotkey,"error":error})
    );
}
impl Desk {
    fn new(
        port: u16,
        config: PathBuf,
        rx: mpsc::Receiver<Event>,
        hidden: bool,
        attached: bool,
    ) -> Self {
        let client = api::Client::new(port, config.clone());
        client.visible(!hidden);
        if hidden {
            client.poll();
        }
        Self {
            client,
            rx,
            port,
            config,
            logo: None,
            state: V::Null,
            plugins: V::Null,
            smart: V::Null,
            tab: 0,
            query: String::new(),
            focus: false,
            filter: 0,
            dialog: Dialog::None,
            title: String::new(),
            op: String::new(),
            draft: V::Null,
            previous: V::Null,
            form: Default::default(),
            err: String::new(),
            login: false,
            user: "orbit".into(),
            pwd: String::new(),
            busy: false,
            hidden,
            exiting: false,
            start: Instant::now(),
            last_smart: Instant::now(),
            note: String::new(),
            message: None,
            key: windows::status().1,
            attached,
            smart_pending: false,
            quick: String::new(),
            quick_focus: false,
        }
    }
    fn toast(&mut self, msg: &str) {
        self.message = Some((msg.into(), Instant::now()));
    }
    fn web(&self, hash: &str) {
        windows::open(&format!("http://127.0.0.1:{}/{}", self.port, hash));
    }
    fn open_smart(&mut self) {
        let linked = self
            .config
            .parent()
            .unwrap_or(std::path::Path::new("."))
            .join("smartclash.path");
        let choice = std::env::var_os("ORBIT_SMARTCLASH_EXE")
            .map(PathBuf::from)
            .or_else(|| {
                std::fs::read_to_string(linked)
                    .ok()
                    .map(|s| PathBuf::from(s.trim()))
            })
            .or_else(|| {
                std::env::current_exe()
                    .ok()?
                    .parent()
                    .map(|p| p.join("SmartClash.exe"))
            });
        if let Some(path) = choice.filter(|p| {
            matches!(p.components().next(),Some(std::path::Component::Prefix(pre)) if matches!(pre.kind(),std::path::Prefix::Disk(_))) && p.is_absolute()
                && !p.components().any(|c| matches!(c,std::path::Component::ParentDir))
                && p.is_file()
                && p.file_name()
                    .is_some_and(|s| s.eq_ignore_ascii_case("SmartClash.exe"))
        }) {
            if std::process::Command::new(&path)
                .env_remove("ORBIT_PASSWORD")
                .spawn()
                .is_ok()
            {
                return;
            }
        }
        self.toast("未关联本机客户端，已打开智能分流页面");
        self.web("#smartclash")
    }
    fn go(&mut self, tab: usize) {
        self.tab = tab;
        self.query.clear();
        self.filter = 0;
        if tab == 3 || tab == 4 {
            self.client.action("plugins", json!({}));
        }
        if tab == 4 {
            self.poll_smart(true)
        }
    }
    fn poll_smart(&mut self, force: bool) {
        if self.smart_pending || self.busy {
            return;
        }
        self.smart_pending = true;
        self.last_smart = Instant::now();
        self.client.action(
            "smartclash",
            if !force && self.smart["stamp"].is_string() {
                json!({"since":self.smart["stamp"]})
            } else {
                json!({})
            },
        )
    }
    fn confirm(&mut self, title: &str, op: &str, body: V) {
        self.title = title.into();
        self.draft = body;
        self.op = op.into();
        self.err.clear();
        self.dialog = Dialog::Confirm;
    }
    fn post(&mut self, op: &str, args: V) {
        if self.busy || op == "smartclash" && self.smart_pending {
            return;
        }
        self.busy = true;
        self.err.clear();
        self.client.action(op, args)
    }
    fn open_quick(&mut self) {
        if !self.login && self.dialog == Dialog::None {
            self.quick_focus = true;
            self.quick.clear();
            self.dialog = Dialog::Quick;
        }
    }
    fn messages(&mut self, ctx: &Context) {
        while let Ok(e) = self.rx.try_recv() {
            match e {
                Event::Show | Event::Palette => {
                    self.hidden = false;
                    self.client.visible(true);
                    self.client.poll();
                    if matches!(e, Event::Palette) {
                        self.open_quick();
                    }
                    ctx.send_viewport_cmd(ViewportCommand::Minimized(false));
                    ctx.send_viewport_cmd(ViewportCommand::Focus)
                }
                Event::Status(key) => {
                    self.key = key;
                    if self.attached {
                        report()
                    }
                }
                Event::Web => self.web(""),
                Event::Exit => {
                    self.exiting = true;
                    ctx.send_viewport_cmd(ViewportCommand::Close);
                }
            }
        }
        while let Some(r) = self.client.recv() {
            let op = r.op.as_str();
            if op == "logs" && self.dialog != Dialog::Logs {
                continue;
            }
            let write = op != "logs"
                && op != "state"
                && op != "plugins"
                && !(op == "smartclash" && self.smart_pending);
            if op == "smartclash" {
                self.smart_pending = false
            }
            if write {
                self.busy = false
            }
            match r.result {
                Err(e) => {
                    if e == api::LOGIN_REQUIRED {
                        if self.login {
                            self.err = "登录失败，请核对用户名和密码".into()
                        }
                        self.state = V::Null;
                        self.smart = V::Null;
                        self.plugins = V::Null;
                        self.login = true;
                        self.dialog = Dialog::None;
                        self.busy = false;
                        windows::update_services(&V::Null);
                        continue;
                    }
                    if op == "state" {
                        self.note = e;
                        windows::update_services(&V::Null)
                    } else if self.dialog != Dialog::None {
                        self.err = e
                    } else {
                        self.toast(&e);
                    }
                }
                Ok(v) => {
                    match op {
                        "logs" => self.draft = v,
                        "state" => {
                            self.login = false;
                            self.note.clear();
                            windows::update_services(&v);
                            self.state = v;
                        }
                        "plugins" | "plugins/toggle" => {
                            self.plugins = v;
                        }
                        "smartclash" => {
                            if !yes(&v["unchanged"]) {
                                self.smart = v;
                            }
                        }
                        _ => {}
                    }
                    if write {
                        self.dialog = Dialog::None;
                        self.err.clear();
                        self.toast("操作已完成");
                    }
                }
            }
        }
        if self.tab == 4
            && !self.hidden
            && !self.login
            && self.last_smart.elapsed() > Duration::from_millis(1700)
            && !self.smart.is_null()
        {
            self.poll_smart(false)
        }
    }
    fn rail(&mut self, ctx: &Context) {
        SidePanel::left("rail")
            .exact_width(190.)
            .resizable(false)
            .show_separator_line(false)
            .frame(Frame::new().fill(SIDE))
            .show(ctx, |ui| {
                let r = ui.max_rect();
                ui.painter().image(
                    self.logo.as_ref().unwrap().id(),
                    Rect::from_min_size(r.min + vec2(19., 21.), vec2(35., 35.)),
                    Rect::from_min_max(pos2(0., 0.), pos2(1., 1.)),
                    Color32::WHITE,
                );
                txt(
                    ui.painter(),
                    r.left() + 64.,
                    r.top() + 38.,
                    "Orbit",
                    23.,
                    INK,
                );
                ui.add_space(90.);
                for (i, title) in TABS.iter().enumerate() {
                    if i == 3 {
                        ui.add_space(10.);
                        ui.painter().hline(
                            (r.left() + 24.)..=(r.right() - 24.),
                            ui.cursor().top() - 6.,
                            Stroke::new(1f32, LINE),
                        );
                        ui.add_space(7.);
                    }
                    let (rect, a) = ui.allocate_exact_size(vec2(190., 40.), Sense::click());
                    if self.tab == i || a.hovered() {
                        ui.painter().rect_filled(
                            rect.shrink2(vec2(13., 0.)),
                            9,
                            if self.tab == i {
                                Color32::from_rgb(49, 45, 77)
                            } else {
                                LINE
                            },
                        );
                    }
                    let c = if i == self.tab { LILAC } else { TEXT };
                    icon(
                        ui.painter(),
                        pos2(r.left() + 36., rect.center().y),
                        [0, 2, 1, 10, 3, 4, 5][i],
                        c,
                    );
                    txt(
                        ui.painter(),
                        r.left() + 60.,
                        rect.center().y,
                        title,
                        14.5,
                        c,
                    );
                    if a.on_hover_cursor(CursorIcon::PointingHand).clicked() {
                        self.go(i)
                    }
                }
                let a = ui
                    .interact(
                        Rect::from_min_size(r.left_bottom() + vec2(15., -117.), vec2(160., 42.)),
                        ui.id().with("web"),
                        Sense::click(),
                    )
                    .on_hover_cursor(CursorIcon::PointingHand);
                let color = if a.hovered() { LILAC } else { MUTED };
                icon(ui.painter(), r.left_bottom() + vec2(35., -96.), 6, color);
                txt(
                    ui.painter(),
                    r.left() + 57.,
                    r.bottom() - 96.,
                    "浏览器打开",
                    13.,
                    color,
                );
                if a.clicked() {
                    self.web(LINKS[self.tab])
                }
                ui.painter().hline(
                    (r.left() + 21.)..=(r.right() - 21.),
                    r.bottom() - 67.,
                    Stroke::new(1f32, LINE),
                );
                let ok = !self.state.is_null() && self.note.is_empty();
                ui.painter().circle_filled(
                    r.left_bottom() + vec2(30., -34.),
                    3.8,
                    if ok { MINT } else { AMBER },
                );
                txt(
                    ui.painter(),
                    r.left() + 45.,
                    r.bottom() - 34.,
                    if ok {
                        "本机已同步"
                    } else {
                        "正在连接…"
                    },
                    12.,
                    MUTED,
                );
            });
    }
    fn header(&mut self, ui: &mut Ui) {
        let (ctx, w) = (ui.ctx().clone(), ui.available_width());
        let (r, a) = ui.allocate_exact_size(vec2(w, 57.), Sense::click_and_drag());
        let maximized = ctx.input(|i| i.viewport().maximized.unwrap_or(false));
        if a.drag_started() {
            ctx.send_viewport_cmd(ViewportCommand::StartDrag)
        }
        if a.double_clicked() {
            ctx.send_viewport_cmd(ViewportCommand::Maximized(!maximized))
        }
        txt(
            ui.painter(),
            r.left() + 32.,
            r.top() + 30.,
            TABS[self.tab],
            16.5,
            INK,
        );
        for i in 0..3 {
            let b = Rect::from_min_size(
                r.right_top() + vec2(-44. * (3 - i) as f32, 0.),
                vec2(44., 38.),
            );
            let response = ui.interact(b, ui.id().with(("win", i)), Sense::click());
            if response.hovered() {
                ui.painter().rect_filled(
                    b,
                    0,
                    if i == 2 {
                        Color32::from_rgb(189, 60, 76)
                    } else {
                        LINE
                    },
                );
            }
            icon(ui.painter(), b.center(), i + 7, TEXT);
            if response.clicked() {
                ctx.send_viewport_cmd(match i {
                    0 => ViewportCommand::Minimized(true),
                    1 => ViewportCommand::Maximized(!maximized),
                    _ => ViewportCommand::Close,
                })
            }
        }
    }
}
struct Window(std::rc::Rc<std::cell::RefCell<Desk>>);
impl eframe::App for Window {
    fn update(&mut self, ctx: &Context, _: &mut eframe::Frame) {
        self.0.borrow_mut().draw(ctx);
    }
}
impl Desk {
    fn draw(&mut self, ctx: &Context) {
        self.messages(ctx);
        if ctx.input(|i| i.viewport().close_requested()) || self.exiting {
            return;
        }
        if self.tab == 4 {
            ctx.request_repaint_after(Duration::from_millis(1700));
        }
        if let Some((_, at)) = &self.message {
            if let Some(t) = Duration::from_millis(3700).checked_sub(at.elapsed()) {
                ctx.request_repaint_after(t);
            }
        }
        if self.dialog == Dialog::None && !self.login {
            if ctx.input(|i| i.modifiers.ctrl && i.key_pressed(Key::K)) {
                self.open_quick()
            }
            if ctx.input(|i| i.modifiers.ctrl && i.key_pressed(Key::F)) {
                self.focus = true;
            }
            if ctx.input(|i| i.key_pressed(Key::F5)) {
                self.refresh()
            }
        }
        self.rail(ctx);
        CentralPanel::default()
            .frame(Frame::new().fill(BG))
            .show(ctx, |ui| {
                self.header(ui);
                Frame::new()
                    .inner_margin(Margin::symmetric(29, 0))
                    .show(ui, |ui| {
                        ui.set_min_width(ui.available_width());
                        if self.login {
                            self.auth(ui);
                            return;
                        }
                        if !self.note.is_empty() {
                            ui.horizontal(|ui| {
                                label(ui, self.note.clone(), 13., AMBER);
                                if btn(ui, "重试", false) {
                                    self.refresh()
                                }
                            });
                        }
                        if self.state.is_null() {
                            ui.centered_and_justified(|ui| {
                                ui.spinner();
                            });
                            return;
                        }
                        if self.tab == 0 {
                            self.hero(ui);
                        }
                        if self.tab < 6 {
                            self.tools(ui)
                        }
                        match self.tab {
                            0 => self.services(ui),
                            1 => self.discovery(ui),
                            2 => self.routes(ui),
                            3 => self.plugins(ui),
                            4 => self.smart(ui),
                            5 => self.history(ui),
                            _ => self.preferences(ui),
                        }
                    });
            });
        self.popup(ctx);
        if let Some((msg, at)) = &self.message {
            if at.elapsed() < Duration::from_millis(3700) {
                Area::new("status".into())
                    .order(Order::Tooltip)
                    .anchor(Align2::CENTER_BOTTOM, vec2(78., -22.))
                    .show(ctx, |ui| {
                        Frame::new()
                            .fill(LINE)
                            .corner_radius(10)
                            .inner_margin(13)
                            .show(ui, |ui| {
                                ui.set_max_width(485.);
                                label(ui, msg, 13., INK);
                            });
                    });
            }
        }
    }
    fn refresh(&mut self) {
        self.client.poll();
        if self.tab == 3 {
            self.client.action("plugins", json!({}))
        }
        if self.tab == 4 {
            self.poll_smart(true)
        }
    }
    fn auth(&mut self, ui: &mut Ui) {
        ui.add_space(68.);
        ui.vertical_centered(|ui| {
            ui.set_max_width(340.);
            label(ui, "登录本机 Orbit", 25., INK);
            ui.add_space(15.);
            ui.add(
                TextEdit::singleline(&mut self.user)
                    .hint_text("用户名")
                    .margin(10)
                    .desired_width(304.),
            );
            let edit = ui.add(
                TextEdit::singleline(&mut self.pwd)
                    .password(true)
                    .hint_text("密码")
                    .margin(10)
                    .desired_width(304.),
            );
            if !self.err.is_empty() {
                label(ui, &self.err, 13., AMBER);
            }
            if btn(ui, "登录", true) || edit.lost_focus() && ui.input(|i| i.key_pressed(Key::Enter))
            {
                self.client.login(&self.user, &self.pwd);
                self.pwd.clear();
                self.err.clear();
            }
        });
    }
}
fn main() -> eframe::Result {
    let args = std::env::args().collect::<Vec<_>>();
    let arg = |n: &str| {
        args.windows(2)
            .find(|pair| pair[0] == n)
            .map(|pair| &pair[1])
    };
    let port = arg("--port")
        .and_then(|v| v.parse::<u16>().ok())
        .unwrap_or(9780);
    let config = arg("--config").map(PathBuf::from).unwrap_or_else(|| {
        PathBuf::from(std::env::var_os("APPDATA").unwrap_or_default()).join("Orbit/services.json")
    });
    let hidden = args.iter().any(|a| a == "--tray");
    let attached = arg("--parent").is_some();
    let (tx, rx) = mpsc::channel();
    if !windows::tray(tx.clone(), port) {
        if attached {
            println!(
                "{}",
                json!({"ready":true,"existing":windows::existing(),"tray":windows::existing(),"hotkey":""})
            );
        }
        return Ok(());
    }
    if attached {
        report();
        std::thread::spawn(move || {
            let _ = std::io::copy(&mut std::io::stdin(), &mut std::io::sink());
            let _ = tx.send(Event::Exit);
            wake();
        });
    }
    let desk = std::rc::Rc::new(std::cell::RefCell::new(Desk::new(
        port, config, rx, hidden, attached,
    )));
    let idle = Context::default();
    let result = loop {
        if desk.borrow().exiting {
            break Ok(());
        }
        if desk.borrow().hidden {
            wait_hidden();
            desk.borrow_mut().messages(&idle);
            continue;
        }
        let icon =
            eframe::icon_data::from_png_bytes(include_bytes!("../icon.png")).expect("app icon");
        let opts = eframe::NativeOptions {
            viewport: ViewportBuilder::default()
                .with_title("Orbit")
                .with_inner_size([1150., 790.])
                .with_min_inner_size([954., 644.])
                .with_decorations(false)
                .with_icon(icon),
            run_and_return: true,
            centered: true,
            ..Default::default()
        };
        let state = desk.clone();
        let r = eframe::run_native(
            "Orbit",
            opts,
            Box::new(move |cc| {
                let ctx = &cc.egui_ctx;
                windows::style_window(cc);
                fonts(ctx);
                NOTIFY.0.lock().unwrap().window = Some(ctx.clone());
                let icon =
                    eframe::icon_data::from_png_bytes(include_bytes!("../icon.png")).unwrap();
                state.borrow_mut().logo = Some(ctx.load_texture(
                    "logo",
                    ColorImage::from_rgba_unmultiplied(
                        [icon.width as usize, icon.height as usize],
                        &icon.rgba,
                    ),
                    TextureOptions::LINEAR,
                ));
                Ok(Box::new(Window(state)))
            }),
        );
        NOTIFY.0.lock().unwrap().window = None;
        windows::finish_window();
        let mut state = desk.borrow_mut();
        state.logo = None;
        state.hidden = true;
        state.client.visible(false);
        if r.is_err() {
            break r;
        }
    };
    windows::stop_tray();
    result
}
