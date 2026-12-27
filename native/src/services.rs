use super::*;
fn listener<'a>(state: &'a V, s: &V) -> Option<&'a V> {
    arr(&state["ports"]).iter().find(|l| l["port"] == s["port"])
}
fn route<'a>(state: &'a V, s: &V) -> Option<&'a V> {
    arr(&state["tail"]["routes"])
        .iter()
        .find(|r| r["local"] == s["port"])
}
fn service<'a>(state: &'a V, r: &V) -> Option<&'a V> {
    arr(&state["config"]["services"])
        .iter()
        .find(|s| s["port"] == r["local"])
}
fn mount<'a>(state: &'a V, s: &V) -> Option<&'a V> {
    arr(&state["config"]["mounts"])
        .iter()
        .find(|r| r["local"] == s["port"])
}
fn owned(st: &V, s: &V) -> bool {
    mount(st, s).is_some_and(|m| {
        m["dns"] == st["tail"]["dns"]
            && arr(&st["tail"]["routes"]).iter().any(|r| {
                yes(&r["simple"])
                    && r["remote"] == m["remote"]
                    && r["local"] == m["local"]
                    && r["tcp"] == m["tcp"]
            })
    })
}
fn can_start(s: &V) -> bool {
    !text(&s["managed"]).is_empty() || !text(&s["unit"]).is_empty()
}
fn status<'a>(state: &'a V, s: &V) -> &'a str {
    if !text(&s["managed"]).is_empty() {
        text(&state["processes"][num(&s["port"]).to_string()]["state"])
    } else if !text(&s["unit"]).is_empty() {
        text(&state["states"][text(&s["unit"])])
    } else if listener(state, s).is_some() {
        "running"
    } else if text(&state["warning"]).is_empty() {
        "stopped"
    } else {
        "unknown"
    }
}
fn local(s: &V) -> String {
    let host = format!("127.0.0.1:{}", num(&s["port"]));
    match text(&s["protocol"]) {
        p @ ("https" | "http") => format!("{p}://{host}{}", text(&s["path"])),
        _ => host,
    }
}
// Magpie's local API requires a web key. Its owner-only gateway
// handles authentication, keeping credentials out of browser URLs.
pub(super) fn magpie_gateway(state: &V, port: u16) -> Option<String> {
    if port != 3430 {
        return None;
    }
    arr(&state["tail"]["routes"])
        .iter()
        .find(|r| {
            r["local"] == port && yes(&r["gateway"]) && text(&r["url"]).starts_with("https://")
        })
        .map(|r| text(&r["url"]).to_owned())
}
fn launch_address(st: &V, s: &V) -> String {
    magpie_gateway(st, num(&s["port"]) as u16).unwrap_or_else(|| local(s))
}
fn target(state: &V, r: &V) -> String {
    let url = text(&r["url"]);
    if url.is_empty() {
        let ip = text(&state["tail"]["ip"]);
        return if ip.is_empty() {
            String::new()
        } else if ip.contains(':') {
            format!("[{ip}]:{}", num(&r["remote"]))
        } else {
            format!("{ip}:{}", num(&r["remote"]))
        };
    }
    if yes(&r["simple"]) {
        if let Some(s) = service(state, r) {
            if s["protocol"] == "http" && !text(&s["path"]).is_empty() {
                return format!("{}{}", url.trim_end_matches('/'), text(&s["path"]));
            }
        }
    }
    url.into()
}
fn matches(s: &V, q: &str) -> bool {
    q.is_empty()
        || [
            "name", "unit", "port", "process", "pid", "protocol", "remote", "local", "url", "text",
            "error",
        ]
        .iter()
        .any(|k| match &s[*k] {
            V::String(v) => v.to_lowercase().contains(q),
            V::Number(n) => n.to_string().contains(q),
            _ => false,
        })
}
fn form_line(ui: &mut Ui, key: &str, value: &mut String, hint: &str) {
    ui.horizontal(|ui| {
        ui.add_sized(
            [86., 31.],
            Label::new(RichText::new(key).size(14.).color(TEXT)),
        );
        ui.add(
            TextEdit::singleline(value)
                .desired_width(f32::INFINITY)
                .margin(8)
                .hint_text(hint),
        );
    });
}
fn option(ui: &mut Ui, title: &str, picked: bool) -> bool {
    ui.add(
        Button::new(
            RichText::new(title)
                .size(13.)
                .color(if picked { LILAC } else { MUTED }),
        )
        .fill(if picked {
            Color32::from_rgb(49, 45, 77)
        } else {
            Color32::TRANSPARENT
        })
        .stroke(Stroke::NONE)
        .corner_radius(8)
        .min_size(vec2(43., 30.)),
    )
    .on_hover_cursor(CursorIcon::PointingHand)
    .clicked()
}
enum Task {
    Open(String),
    Edit(V),
    Add(V),
    Control(V, &'static str),
    Share(V),
    Log(V),
    Copy(String),
}
impl Desk {
    pub(super) fn hero(&mut self, ui: &mut Ui) {
        let st = &self.state;
        let (r, _) = ui.allocate_exact_size(vec2(ui.available_width(), 153.), Sense::hover());
        let art = Rect::from_min_max(
            pos2(r.right() - (r.width() * 0.61).min(575.), r.top()),
            r.max,
        );
        sky::draw(
            ui.painter(),
            art,
            (self.start.elapsed().as_secs_f32() / 24.).fract(),
        );
        if ui.ctx().input(|i| i.focused) {
            ui.ctx().request_repaint_after(Duration::from_millis(60));
        }
        let p = ui.painter();
        let x = r.left() + 3.;
        let y = r.top();
        let tail = yes(&st["tail"]["online"]);
        let services = arr(&st["config"]["services"]);
        let n = services
            .iter()
            .filter(|s| status(st, s) == "running")
            .count();
        txt(p, x, y + 29., &short(text(&st["host"]), 22), 29., INK);
        p.circle_filled(pos2(x + 4., y + 63.), 3.4, if tail { MINT } else { AMBER });
        txt(
            p,
            x + 17.,
            y + 63.,
            if tail {
                "Tailscale 已连接"
            } else {
                "Tailscale 未连接"
            },
            13.5,
            TEXT,
        );
        if tail {
            txt(p, x + 153., y + 63., text(&st["tail"]["ip"]), 13., MUTED);
        }
        for (i, (number, name, col)) in [
            (n, "运行中", MINT),
            (services.len(), "全部服务", INK),
            (arr(&st["tail"]["routes"]).len(), "共享入口", LILAC),
        ]
        .iter()
        .enumerate()
        {
            let dx = x + i as f32 * 116.;
            txt(p, dx, y + 110., &number.to_string(), 23., *col);
            txt(
                p,
                dx + if *number < 10 { 24. } else { 38. },
                y + 113.,
                name,
                12.5,
                MUTED,
            );
        }
    }
    pub(super) fn tools(&mut self, ui: &mut Ui) {
        ui.horizontal(|ui| {
            let w = if self.tab == 0 {
                (ui.available_width() - 385.).clamp(190., 383.)
            } else {
                (ui.available_width() - 192.).clamp(280., 440.)
            };
            let input = ui.add(
                TextEdit::singleline(&mut self.query)
                    .hint_text(format!("{}        Ctrl + F", LABELS[self.tab]))
                    .margin(Margin::symmetric(11, 9))
                    .desired_width(w),
            );
            if self.focus {
                input.request_focus();
                self.focus = false
            }
            if self.tab == 0 {
                for (i, k) in ["全部", "运行中", "已共享"].iter().enumerate() {
                    if option(ui, k, i == self.filter) {
                        self.filter = i;
                    }
                }
            }
            ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                if self.tab == 0 && btn(ui, "＋ 添加服务", true) {
                    self.edit(V::Null, V::Null)
                }
                if self.tab == 1 && btn(ui, "系统服务", false) {
                    self.web("#units")
                }
                if self.tab == 2 && btn(ui, "完整共享管理", false) {
                    self.web("#tailscale")
                }
                if btn(ui, "刷新", false) {
                    self.refresh()
                }
            });
        });
        ui.add_space(5.);
        ui.separator();
    }
    pub(super) fn services(&mut self, ui: &mut Ui) {
        let st = &self.state;
        let q = self.query.trim().to_lowercase();
        let rows = arr(&st["config"]["services"])
            .iter()
            .filter(|s| {
                matches(s, &q)
                    && (self.filter == 0
                        || self.filter == 1 && status(st, s) == "running"
                        || self.filter == 2 && route(st, s).is_some())
            })
            .collect::<Vec<_>>();
        let mut job = None;
        if rows.is_empty() {
            ui.add_space(28.);
            label(ui, "没有符合条件的服务", 17., TEXT);
            if btn(ui, "从监听端口添加", true) {
                self.go(1)
            }
            return;
        }
        ScrollArea::vertical()
            .id_salt("svc")
            .auto_shrink([false, false])
            .show_rows(ui, 57., rows.len(), |ui, range| {
                for i in range {
                    let s = rows[i];
                    let port = num(&s["port"]);
                    let name = text(&s["name"]);
                    let stat = status(st, s);
                    let running = stat == "running";
                    let listening = listener(st, s).is_some();
                    let shared = route(st, s).is_some();
                    let managed = can_start(s);
                    let w = ui.available_width();
                    let (r, _) = ui.allocate_exact_size(vec2(w, 57.), Sense::hover());
                    let p = ui.painter_at(r);
                    p.hline(
                        r.x_range(),
                        r.bottom() - 1.,
                        Stroke::new(1f32, LINE.gamma_multiply(0.55)),
                    );
                    let x = r.left();
                    let y = r.center().y;
                    let hue = if running {
                        MINT
                    } else if stat == "stopped" {
                        MUTED
                    } else {
                        AMBER
                    };
                    p.circle_filled(pos2(x + 7., y), 4., hue);
                    if running {
                        p.circle_filled(pos2(x + 7., y), 8., MINT.gamma_multiply(0.09));
                    }
                    let xw = (w - 519.).clamp(124., 293.);
                    let name_box =
                        Rect::from_min_max(pos2(x + 26., r.top()), pos2(x + xw, r.bottom()));
                    let edit = ui
                        .interact(name_box, ui.id().with(("edit", port)), Sense::click())
                        .on_hover_cursor(CursorIcon::PointingHand)
                        .on_hover_text(name);
                    if edit.clicked() {
                        job = Some(Task::Edit(s.clone()))
                    }
                    let painter = ui.painter_at(name_box);
                    txt(
                        &painter,
                        x + 26.,
                        y - 9.,
                        name,
                        15.,
                        if edit.hovered() { LILAC } else { INK },
                    );
                    txt(
                        &painter,
                        x + 26.,
                        y + 12.,
                        if s["managed"].is_string() && !text(&s["managed"]).is_empty() {
                            "Orbit 托管"
                        } else if text(&s["unit"]).starts_with("orbit-local:") {
                            "本机程序"
                        } else if managed {
                            "系统服务"
                        } else {
                            "端口监测"
                        },
                        12.,
                        MUTED,
                    );
                    txt(&p, x + xw + 9., y - 9., &format!(":{}", port), 14., TEXT);
                    txt(
                        &p,
                        x + xw + 9.,
                        y + 12.,
                        &text(&s["protocol"]).to_uppercase(),
                        11.5,
                        MUTED,
                    );
                    let flag = if running && !listening {
                        "启动中"
                    } else {
                        match stat {
                            "running" => "运行中",
                            "stopped" => "已停止",
                            "starting" => "启动中",
                            "stopping" => "停止中",
                            "failed" => "启动失败",
                            _ => "待确认",
                        }
                    };
                    txt(&p, x + xw + 104., y, flag, 12.5, hue);
                    let area = Rect::from_min_max(pos2(r.right() - 328., r.top()), r.max);
                    ui.scope_builder(
                        UiBuilder::new()
                            .id_salt(("ops", port))
                            .max_rect(area)
                            .layout(Layout::right_to_left(Align::Center)),
                        |ui| {
                            ui.spacing_mut().item_spacing.x = 7.;
                            ui.menu_button("•••", |ui| {
                                if ui.button("编辑服务").clicked() {
                                    job = Some(Task::Edit(s.clone()));
                                    ui.close_menu();
                                }
                                if ui.button("复制地址").clicked() {
                                    job = Some(Task::Copy(launch_address(st, s)));
                                    ui.close_menu();
                                }
                                if let Some(r) = route(st, s) {
                                    if ui.button("复制共享地址").clicked() {
                                        job = Some(Task::Copy(target(st, r)));
                                        ui.close_menu();
                                    }
                                }
                                if managed && running && ui.button("重启服务").clicked() {
                                    job = Some(Task::Control(s.clone(), "restart"));
                                    ui.close_menu();
                                }
                                if !text(&s["managed"]).is_empty()
                                    && ui.button("运行日志").clicked()
                                {
                                    job = Some(Task::Log(s.clone()));
                                    ui.close_menu();
                                }
                                if ui.button("移除服务").clicked() {
                                    job = Some(Task::Control(s.clone(), "remove"));
                                    ui.close_menu();
                                }
                            });
                            if managed {
                                ui.add_enabled_ui(
                                    running || stat == "stopped" || stat == "failed",
                                    |ui| {
                                        if btn(ui, if running { "停止" } else { "启动" }, false)
                                        {
                                            job = Some(Task::Control(
                                                s.clone(),
                                                if running { "stop" } else { "start" },
                                            ));
                                        }
                                    },
                                );
                            } else {
                                ui.add_space(53.);
                            }
                            if btn(ui, if shared { "已共享" } else { "共享" }, shared) {
                                job = Some(Task::Share(s.clone()));
                            }
                            ui.add_enabled_ui(listening, |ui| {
                                if btn(
                                    ui,
                                    if s["protocol"] == "tcp" {
                                        "复制"
                                    } else {
                                        "打开"
                                    },
                                    false,
                                ) {
                                    job = Some(Task::Open(launch_address(st, s)))
                                }
                            });
                        },
                    );
                }
            });
        if let Some(t) = job {
            self.task(t, ui.ctx())
        }
    }
    pub(super) fn discovery(&mut self, ui: &mut Ui) {
        let q = self.query.to_lowercase();
        let state = &self.state;
        let mut job = None;
        let data = arr(&state["ports"])
            .iter()
            .filter(|l| matches(l, &q) && num(&l["port"]) != self.port as i64)
            .collect::<Vec<_>>();
        if data.is_empty() {
            label(ui, "当前没有匹配的监听端口", 14., MUTED);
        }
        ScrollArea::vertical()
            .id_salt("discover")
            .show_rows(ui, 66., data.len(), |ui, range| {
                for i in range {
                    let l = data[i];
                    let n = num(&l["port"]);
                    let pid = num(&l["pid"]);
                    let name = if text(&l["process"]).is_empty() {
                        "本机端口"
                    } else {
                        text(&l["process"])
                    };
                    let registered = arr(&state["config"]["services"])
                        .iter()
                        .find(|s| s["port"] == l["port"]);
                    row(
                        ui,
                        &format!(":{}     {}", n, short(name, 40)),
                        &format!("PID  {}     {}", pid, text(&l["unit"])),
                        |ui| {
                            if let Some(s) = registered {
                                if btn(ui, "已添加   编辑", false) {
                                    job = Some(Task::Edit(s.clone()))
                                }
                            } else if btn(ui, "＋ 添加", true) {
                                job = Some(Task::Add(l.clone()))
                            }
                            if btn(ui, "复制地址", false) {
                                job = Some(Task::Copy(format!("127.0.0.1:{n}")))
                            }
                        },
                    );
                }
            });
        if let Some(t) = job {
            self.task(t, ui.ctx())
        }
    }
    pub(super) fn routes(&mut self, ui: &mut Ui) {
        let st = &self.state;
        let q = self.query.to_lowercase();
        let mut job = None;
        let dns = text(&st["tail"]["dns"]);
        label(
            ui,
            if dns.is_empty() {
                "Tailscale 未连接"
            } else {
                dns
            },
            14.,
            LILAC,
        );
        if !text(&st["tail"]["error"]).is_empty() {
            label(ui, text(&st["tail"]["error"]), 13., AMBER);
        }
        ScrollArea::vertical().id_salt("routes").show(ui, |ui| {
            for r in arr(&st["tail"]["routes"]) {
                let s = service(st, r);
                if !matches(r, &q) && !s.is_some_and(|v| matches(v, &q)) {
                    continue;
                }
                let uri = target(st, r);
                let name = s.map(|v| text(&v["name"])).unwrap_or("外部服务");
                let title = format!(
                    "{}     :{}  →  :{}",
                    short(name, 23),
                    num(&r["local"]),
                    num(&r["remote"])
                );
                row(ui, &title, &short(&uri, 63), |ui| {
                    if let Some(s) = s.filter(|v| owned(st, v) && v["remote"] == r["remote"]) {
                        if btn(ui, "关闭共享", false) {
                            job = Some(Task::Share(s.clone()))
                        }
                    } else {
                        label(
                            ui,
                            if yes(&r["gateway"]) {
                                "托管入口"
                            } else {
                                "外部规则"
                            },
                            12.,
                            MUTED,
                        );
                    }
                    if !uri.is_empty() {
                        if btn(ui, "复制", false) {
                            job = Some(Task::Copy(uri.clone()));
                        }
                        if uri.starts_with("http") && btn(ui, "打开", false) {
                            job = Some(Task::Open(uri.clone()));
                        }
                    }
                });
            }
            if arr(&st["tail"]["routes"]).is_empty() {
                label(
                    ui,
                    "还没有共享入口。打开本机服务，选择对应服务的共享按钮。",
                    13.,
                    MUTED,
                );
            }
        });
        if let Some(t) = job {
            self.task(t, ui.ctx())
        }
    }
    pub(super) fn history(&mut self, ui: &mut Ui) {
        let q = self.query.to_lowercase();
        ScrollArea::vertical().id_salt("events").show(ui, |ui| {
            for e in arr(&self.state["config"]["events"])
                .iter()
                .filter(|e| matches(e, &q))
            {
                let dt = text(&e["time"]).replace('T', " ");
                let err = text(&e["error"]);
                ui.horizontal(|ui| {
                    label(ui, short(&dt, 20), 12., MUTED);
                    label(
                        ui,
                        text(&e["text"]),
                        14.,
                        if err.is_empty() { TEXT } else { AMBER },
                    );
                });
                if !err.is_empty() {
                    label(ui, err, 13., AMBER);
                }
                ui.separator();
            }
        });
    }
    pub(super) fn preferences(&mut self, ui: &mut Ui) {
        let st = &self.state;
        let m = &st["metrics"];
        ScrollArea::vertical()
            .id_salt("preferences")
            .show(ui, |ui| {
                label(ui, "当前主机", 17., INK);
                row(ui, text(&st["host"]), text(&m["os"]), |ui| {
                    label(
                        ui,
                        format!(
                            "CPU  {:.0}%      内存  {:.0}%      磁盘  {:.0}%",
                            m["cpu"].as_f64().unwrap_or_default(),
                            m["memory"].as_f64().unwrap_or_default(),
                            m["disk"].as_f64().unwrap_or_default()
                        ),
                        13.,
                        TEXT,
                    );
                });
                row(ui, "快速启动器", "从任何窗口查找服务", |ui| {
                    label(
                        ui,
                        if self.key.is_empty() {
                            "Ctrl + K"
                        } else {
                            &self.key
                        },
                        14.,
                        LILAC,
                    );
                });
                row(
                    ui,
                    "本机后台",
                    "关窗回托盘，保持服务运行",
                    |ui| {
                        if btn(ui, "打开 Web 版", false) {
                            self.web("")
                        }
                    },
                );
                if yes(&st["pairedByLogin"]) {
                    row(ui, "管理会话", "只在当前进程内保存", |ui| {
                        if btn(ui, "退出登录", false) {
                            self.client.logout();
                        }
                    });
                }
                ui.add_space(10.);
                label(ui, "更多管理工具", 17., INK);
                for (name, hash, hint) in [
                    ("工具集成", "#integrations", "连接、启动方式和账号"),
                    ("Mihomo", "#mihomo", "已有内核控制台"),
                    ("网络质量", "#network", "延迟、历史和线路选择"),
                    ("设备控制", "#devices", "远程设备和电源管理"),
                    ("故障诊断", "#diagnosis", "检查和修复建议"),
                    ("自动化", "#automation", "任务和通知"),
                ] {
                    row(ui, name, hint, |ui| {
                        if btn(ui, "在浏览器中打开", false) {
                            self.web(hash);
                        }
                    });
                }
            });
    }
    fn task(&mut self, t: Task, ctx: &Context) {
        if self.busy {
            return;
        }
        match t {
            Task::Open(link) if link.starts_with("http://") || link.starts_with("https://") => {
                windows::open(&link);
            }
            Task::Copy(link) | Task::Open(link) => {
                if !link.is_empty() {
                    ctx.copy_text(link);
                    self.toast("地址已复制")
                }
            }
            Task::Edit(s) => self.edit(s, V::Null),
            Task::Add(l) => self.edit(V::Null, l),
            Task::Log(s) => {
                self.title = format!("{} · 运行日志", text(&s["name"]));
                self.dialog = Dialog::Logs;
                self.previous = s;
                self.err.clear();
                self.logs();
            }
            Task::Control(s, op) => {
                let name = match op {
                    "stop" => "停止",
                    "start" => "启动",
                    "restart" => "重启",
                    _ => "移除",
                };
                let unit = text(&s["unit"]);
                let lock = text(&self.state["unitLocks"][unit]);
                let prompt = op != "remove" && !lock.is_empty();
                if prompt
                    && (op == "restart" || !arr(&self.state["canPrompt"]).contains(&s["unit"]))
                {
                    let msg = if op == "restart" {
                        "请分别停止和启动此服务以请求 Windows 授权"
                    } else {
                        lock
                    }
                    .to_owned();
                    self.toast(&msg);
                    return;
                }
                let impact = matches!(op, "stop" | "restart")
                    && matches!(
                        unit,
                        "orbit-local:paseo" | "clash_verge_service" | "orbit-local:magpie"
                    );
                self.confirm(&format!("{}「{}」？",name,text(&s["name"])),op,json!({"port":s["port"],"service":s,"windowsPrompt":prompt,"confirmImpact":impact}));
            }
            Task::Share(s) => {
                let st = &self.state;
                if owned(st, &s) {
                    let m = mount(st, &s).unwrap();
                    self.confirm(&format!("关闭「{}」的共享？",text(&s["name"])),"unmount",json!({"port":s["port"],"service":s,"dns":st["tail"]["dns"],"expectedExpiry":num(&m["expires"])}))
                } else if route(st, &s).is_some() || mount(st, &s).is_some() {
                    self.toast("已有外部规则或关联已变更，请在完整共享管理中核对")
                } else if !yes(&st["tail"]["online"]) || text(&st["tail"]["dns"]).is_empty() {
                    self.toast("请先连接 Tailscale 并启用 MagicDNS")
                } else if listener(st, &s).is_none() {
                    self.toast("此端口尚未监听，请先启动服务")
                } else {
                    self.confirm(&format!("共享「{}」",text(&s["name"])),"mount",json!({"port":s["port"],"service":s,"dns":st["tail"]["dns"],"minutes":0,"selfOnly":s["protocol"]=="http"}));
                    self.dialog = Dialog::Share;
                }
            }
        }
    }
    fn logs(&mut self) {
        self.draft = V::Null;
        self.err.clear();
        self.client
            .action("logs", json!({"port":self.previous["port"]}));
    }
    fn edit(&mut self, old: V, l: V) {
        let new = old.is_null();
        let src = if new { &l } else { &old };
        let port = if src["port"].is_number() {
            src["port"].to_string()
        } else {
            String::new()
        };
        let proto = if new {
            match num(&src["port"]) {
                443 | 8443 => "https",
                22 | 3306 | 6379 | 5432 | 27017 => "tcp",
                _ => "http",
            }
        } else {
            text(&old["protocol"])
        };
        let remote = if new {
            String::new()
        } else {
            old["remote"].to_string()
        };
        self.form = [
            text(&src[if new { "process" } else { "name" }]).into(),
            port,
            proto.into(),
            text(&src["unit"]).into(),
            remote,
            text(&src["path"]).into(),
        ];
        self.previous = old;
        self.err.clear();
        self.dialog = Dialog::Edit;
        self.title = if new { "添加服务" } else { "编辑服务" }.into();
    }
    fn save(&mut self) {
        let [name, port, proto, unit, remote, path] = self.form.each_ref().map(|s| s.trim());
        let Ok(port) = port.parse::<u16>() else {
            self.err = "请输入有效的本机端口".into();
            return;
        };
        let Ok(remote) = (if remote.is_empty() {
            Ok(port)
        } else {
            remote.parse::<u16>()
        }) else {
            self.err = "请输入有效的共享端口".into();
            return;
        };
        if port == 0 || remote == 0 || name.is_empty() {
            self.err = "名称不能为空，端口范围为 1 到 65535".into();
            return;
        }
        let old = &self.previous;
        let icon = if old.is_null() {
            "server"
        } else {
            text(&old["icon"])
        };
        let service = json!({"name":name,"icon":icon,"port":port,"unit":unit,"remote":remote,"protocol":proto,"path":if proto=="tcp"{""}else{path},"managed":text(&old["managed"])});
        self.post(
            "save",
            json!({"port":num(&old["port"]),"service":service,"previous":old}),
        );
    }
    fn editor(&mut self, ui: &mut Ui) {
        form_line(ui, "服务名称", &mut self.form[0], "例如  开发服务器");
        let managed = !text(&self.previous["managed"]).is_empty();
        ui.add_enabled_ui(!managed, |ui| {
            form_line(ui, "本机端口", &mut self.form[1], "例如  3000");
        });
        ui.horizontal(|ui| {
            ui.add_sized(
                [86., 31.],
                Label::new(RichText::new("访问方式").size(14.).color(TEXT)),
            );
            for p in ["http", "https", "tcp"] {
                if option(ui, &p.to_uppercase(), self.form[2] == p) {
                    self.form[2] = p.into()
                }
            }
        });
        let http = self.form[2] != "tcp";
        ui.add_enabled_ui(http, |ui| {
            form_line(
                ui,
                "打开路径",
                &mut self.form[5],
                if http {
                    "可选，例如  /dashboard"
                } else {
                    "TCP 无需网页路径"
                },
            );
        });
        if !managed {
            form_line(
                ui,
                "系统服务",
                &mut self.form[3],
                "可选，填写 Windows 服务名以关联启停",
            );
        }
        form_line(ui, "共享端口", &mut self.form[4], "默认与本机一致");
        label(ui, "保存后可在列表中单独开启 Tailscale 共享。", 13., MUTED);
    }
    fn sharing(&mut self, ui: &mut Ui) {
        let s = &self.draft["service"];
        let http = s["protocol"] == "http";
        label(
            ui,
            format!(
                "{}   →   {}:{}",
                local(s),
                text(&self.draft["dns"]),
                num(&s["remote"])
            ),
            14.,
            TEXT,
        );
        ui.add_space(8.);
        ui.horizontal(|ui| {
            label(ui, "有效期", 14., MUTED);
            for (mins, k) in [
                (0, "长期"),
                (30, "30 分钟"),
                (120, "2 小时"),
                (1440, "1 天"),
            ] {
                if option(ui, k, self.draft["minutes"] == mins) {
                    self.draft["minutes"] = json!(mins);
                }
            }
        });
        if http {
            ui.horizontal(|ui| {
                let me = yes(&self.draft["selfOnly"]);
                if switch(ui, me) {
                    self.draft["selfOnly"] = json!(!me);
                }
                label(ui, "仅允许本机所属的 Tailscale 账号访问", 14., TEXT);
            });
        }
        if !yes(&self.draft["selfOnly"]) {
            label(
                ui,
                "Tailnet 内有访问权限的其他设备也能连接此服务。",
                13.,
                AMBER,
            );
        }
    }
    fn explanation(&self) -> &str {
        if yes(&self.draft["confirmImpact"]) {
            return "此操作会中断正在使用的连接或会话。请确认已有其他方式恢复访问。";
        }
        if yes(&self.draft["windowsPrompt"]) {
            return "Windows 将请求一次管理员授权，请在系统弹窗中确认。";
        }
        match self.op.as_str() {
            "unmount" => "将移除该入口的 Tailscale 规则，本机服务继续运行。",
            "remove" => "只移除 Orbit 中的服务记录，应用将保留在电脑上。",
            "start" => "将使用已关联的启动方式在本机运行此服务。",
            "stop" | "restart" => "现有连接可能会中断，请先保存正在进行的工作。",
            _ => "操作将同步到同一台设备上的 Orbit。",
        }
    }
    fn launcher(&mut self, ui: &mut Ui) -> Option<Task> {
        let mut choice = None;
        let search = ui.add(
            TextEdit::singleline(&mut self.quick)
                .margin(12)
                .desired_width(f32::INFINITY)
                .hint_text("输入名称或端口，按 Enter 打开"),
        );
        if self.quick_focus {
            search.request_focus();
            self.quick_focus = false
        }
        let q = self.quick.trim().to_lowercase();
        let mut n = 0;
        ScrollArea::vertical().max_height(330.).show(ui, |ui| {
            for s in arr(&self.state["config"]["services"])
                .iter()
                .filter(|s| matches(s, &q))
            {
                let start = can_start(s) && matches!(status(&self.state, s), "stopped" | "failed");
                let verb = if start {
                    "启动"
                } else if s["protocol"] == "tcp" {
                    "复制"
                } else {
                    "打开"
                };
                let caption = format!(
                    "{}     ·     {}    /    {}",
                    text(&s["name"]),
                    num(&s["port"]),
                    verb
                );
                let trigger = ui
                    .add_sized(
                        [ui.available_width(), 40.],
                        Button::new(RichText::new(caption).size(15.).color(if n == 0 {
                            LILAC
                        } else {
                            INK
                        }))
                        .fill(if n == 0 { LINE } else { Color32::TRANSPARENT })
                        .stroke(Stroke::NONE),
                    )
                    .clicked();
                if trigger || n == 0 && ui.input(|i| i.key_pressed(Key::Enter)) {
                    choice = Some(if start {
                        Task::Control(s.clone(), "start")
                    } else {
                        Task::Open(launch_address(&self.state, s))
                    })
                }
                n += 1;
            }
            if n == 0 {
                label(ui, "没有匹配的服务", 14., MUTED);
            }
        });
        choice
    }
    pub(super) fn popup(&mut self, ctx: &Context) {
        if self.dialog == Dialog::None {
            return;
        }
        let mut task = None;
        let modal = Modal::new(Id::new("orbit-actions"))
            .frame(
                Frame::new()
                    .fill(SIDE)
                    .inner_margin(24)
                    .corner_radius(16)
                    .stroke(Stroke::new(1f32, LINE)),
            )
            .show(ctx, |ui| {
                ui.set_width(if self.dialog == Dialog::Logs {
                    650.
                } else {
                    495.
                });
                ui.spacing_mut().item_spacing.y = 11.;
                if self.dialog == Dialog::Quick {
                    task = self.launcher(ui);
                    return;
                }
                label(ui, short(&self.title, 32), 20., INK);
                ui.add_space(5.);
                ui.add_enabled_ui(!self.busy, |ui| match self.dialog {
                    Dialog::Edit => self.editor(ui),
                    Dialog::Share => self.sharing(ui),
                    Dialog::Confirm => label(ui, self.explanation(), 14., TEXT),
                    Dialog::Logs => {
                        if self.draft.is_null() && self.err.is_empty() {
                            ui.spinner();
                        } else if arr(&self.draft["lines"]).is_empty() {
                            label(ui, "暂无运行日志", 14., MUTED);
                        }
                        ScrollArea::vertical()
                            .max_height(340.)
                            .stick_to_bottom(true)
                            .show(ui, |ui| {
                                for line in arr(&self.draft["lines"]) {
                                    ui.add(
                                        Label::new(RichText::new(text(line)).size(13.).color(TEXT))
                                            .wrap()
                                            .selectable(true),
                                    );
                                }
                            });
                    }
                    _ => {}
                });
                if !self.err.is_empty() {
                    label(ui, &self.err, 13., AMBER);
                }
                ui.separator();
                ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                    if self.busy {
                        ui.spinner();
                        return;
                    }
                    let action = match self.dialog {
                        Dialog::Edit => "保存",
                        Dialog::Share => "开启共享",
                        Dialog::Logs => "刷新",
                        _ => "确认",
                    };
                    if btn(ui, action, true) {
                        match self.dialog {
                            Dialog::Edit => self.save(),
                            Dialog::Logs => self.logs(),
                            _ => self.post(&self.op.clone(), self.draft.clone()),
                        }
                    }
                    if btn(
                        ui,
                        if self.dialog == Dialog::Logs {
                            "关闭"
                        } else {
                            "取消"
                        },
                        false,
                    ) {
                        self.dialog = Dialog::None;
                    }
                });
            });
        if modal.should_close() && !self.busy {
            self.dialog = Dialog::None;
        }
        if let Some(t) = task {
            self.dialog = Dialog::None;
            self.task(t, ctx)
        }
    }
}
