use super::*;
use std::{
    collections::HashMap,
    sync::Arc,
    time::{SystemTime, UNIX_EPOCH},
};

enum Intent {
    Page(usize),
    Web(&'static str),
    Desktop,
    Post(&'static str, V),
    Confirm(String, &'static str, V),
}

impl Desk {
    fn extension_action(&mut self, intent: Option<Intent>) {
        match intent {
            Some(Intent::Page(index)) => self.go(index),
            Some(Intent::Web(hash)) => self.web(hash),
            Some(Intent::Desktop) => self.open_smart(),
            Some(Intent::Post(op, body)) => self.post(op, body),
            Some(Intent::Confirm(title, op, body)) => self.confirm(&title, op, body),
            None => {}
        }
    }

    pub(crate) fn plugins(&mut self, ui: &mut Ui) {
        let mut intent = None;
        let data = &self.plugins;
        let all = arr(&data["plugins"]);
        let mut attached: HashMap<&str, Vec<(&V, &V)>> = HashMap::new();
        for service in arr(&self.state["config"]["services"]) {
            let process = &self.state["processes"][num(&service["port"]).to_string()];
            let id = text(&process["toolID"]);
            if !id.is_empty() {
                attached.entry(id).or_default().push((service, process));
            }
        }
        let key = ui.id().with("plugin-filter");
        let mut scope = ui.data(|d| d.get_temp::<usize>(key)).unwrap_or_default();
        let active = all.iter().filter(|p| yes(&p["enabled"])).count();
        ui.horizontal(|ui| {
            for (i, name) in ["全部", "推荐", "已接入", "已停用"].iter().enumerate() {
                if btn(ui, name, scope == i) {
                    scope = i;
                    ui.data_mut(|d| d.insert_temp(key, i));
                }
            }
            ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                if btn(ui, "管理插件", false) {
                    intent = Some(Intent::Web("#plugins"));
                }
                label(ui, format!("{active} / {} 已启用", all.len()), 12., MUTED);
            });
        });
        let locked = yes(&data["readOnly"]);
        if locked {
            label(ui, "插件配置暂时只读，请检查配置文件。", 13., AMBER);
        }
        ui.separator();
        let query = self.query.trim().to_lowercase();
        let rows: Vec<_> = all
            .iter()
            .filter(|p| {
                let local = attached.get(text(&p["id"]));
                let included = match scope {
                    1 => yes(&p["recommended"]),
                    2 => local.is_some() || num(&p["connections"]) > 0,
                    3 => !yes(&p["enabled"]),
                    _ => true,
                };
                included
                    && (query.is_empty()
                        || ["name", "id", "help", "group"]
                            .iter()
                            .any(|key| text(&p[*key]).to_lowercase().contains(&query))
                        || local.is_some_and(|list| {
                            list.iter()
                                .any(|(s, _)| num(&s["port"]).to_string().contains(&query))
                        }))
            })
            .collect();
        if rows.is_empty() {
            label(
                ui,
                if data.is_null() {
                    "正在读取插件…"
                } else {
                    "没有符合条件的插件"
                },
                14.,
                MUTED,
            );
        }
        ScrollArea::vertical()
            .id_salt(("plugin-list", scope, &query))
            .auto_shrink([false, false])
            .show_rows(ui, 60., rows.len(), |ui, range| {
                for index in range {
                    let plugin = rows[index];
                    let id = text(&plugin["id"]);
                    let instances = attached.get(id).map(Vec::as_slice).unwrap_or_default();
                    ui.push_id(id, |ui| {
                        if let Some(action) = plugin_row(ui, plugin, instances, locked) {
                            intent = Some(action);
                        }
                    });
                }
            });
        self.extension_action(intent);
    }

    pub(crate) fn smart(&mut self, ui: &mut Ui) {
        let mut intent = None;
        let data = &self.smart;
        let disabled = arr(&self.plugins["plugins"])
            .iter()
            .any(|p| p["id"] == "smartclash" && !yes(&p["enabled"]));
        let ready = data["revision"].is_string() && !disabled;
        let enabled = yes(&data["enabled"]);
        let running = yes(&data["running"]);
        let mode = text(&data["preferences"]["mode"]);
        ui.horizontal(|ui| {
            if ready {
                if switch(ui, enabled) {
                    let body = smart_command(data, "switch", json!({"enable":!enabled}));
                    intent = Some(if enabled {
                        Intent::Confirm("关闭本机代理？".into(), "smartclash", body)
                    } else {
                        Intent::Post("smartclash", body)
                    });
                }
                let (state, color) = if running {
                    ("运行中", MINT)
                } else if enabled {
                    ("启动失败", AMBER)
                } else {
                    ("未启动", MUTED)
                };
                label(ui, state, 14., color);
                label(
                    ui,
                    match mode {
                        "proxy" => "公网仅代理",
                        "direct" => "仅直连",
                        _ => "直连优先",
                    },
                    14.,
                    INK,
                );
                let addr = format!("127.0.0.1:{}", num(&data["preferences"]["port"]));
                if ui.link(&addr).on_hover_text("复制 HTTP 代理地址").clicked() {
                    ui.ctx().copy_text(format!("http://{addr}"));
                }
            } else {
                label(ui, "SmartClash", 16., INK);
            }
            ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                if btn(ui, "打开客户端", false) {
                    intent = Some(Intent::Desktop);
                }
                if ready && btn(ui, "管理分组", false) {
                    intent = Some(Intent::Web("#smartclash"));
                }
            });
        });
        ui.separator();
        if !ready {
            ui.add_space(16.);
            if disabled {
                label(ui, "SmartClash 插件已停用。", 15., TEXT);
                if btn(ui, "前往插件目录", true) {
                    intent = Some(Intent::Page(3));
                }
            } else {
                label(ui, "正在连接本机 SmartClash…", 14., MUTED);
                if btn(ui, "重新读取", false) {
                    intent = Some(Intent::Post("smartclash", json!({})));
                }
            }
            self.extension_action(intent);
            return;
        }
        if !text(&data["warning"]).is_empty() {
            label(ui, text(&data["warning"]), 13., AMBER);
        } else if !yes(&data["core"]) {
            label(
                ui,
                "未检测到 Mihomo 内核，节点测速和代理出口暂不可用。",
                13.,
                AMBER,
            );
        }
        let groups = arr(&data["groups"]);
        let table = node_table(ui, data);
        if groups.is_empty() {
            ui.add_space(18.);
            label(ui, "还没有节点组", 17., INK);
            label(
                ui,
                "导入订阅后，可以自由混合不同来源和地区的节点。",
                13.,
                MUTED,
            );
            if btn(ui, "导入订阅并分组", true) {
                intent = Some(Intent::Web("#smartclash"));
            }
            self.extension_action(intent);
            return;
        }

        let picked = &data["chosen"];
        let active = if mode == "direct" {
            ""
        } else {
            text(&picked["group"])
        };
        let route_name = if mode == "direct" {
            "仅直连"
        } else {
            table
                .nodes
                .get(text(&picked["node"]))
                .map(|item| item.name.as_str())
                .unwrap_or("暂无达标节点")
        };
        ui.horizontal(|ui| {
            label(
                ui,
                if running {
                    "默认出口"
                } else {
                    "选线预览"
                },
                13.,
                MUTED,
            );
            let right = 169.;
            ui.allocate_ui_with_layout(
                vec2((ui.available_width() - right).max(100.), 26.),
                Layout::left_to_right(Align::Center),
                |ui| {
                    clipped(
                        ui,
                        route_name,
                        14.,
                        if mode == "direct" { TEXT } else { MINT },
                    );
                },
            );
            ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                label(
                    ui,
                    format!(
                        "{} 个订阅  ·  {} 个节点",
                        arr(&data["sources"]).len(),
                        table.nodes.len()
                    ),
                    12.,
                    MUTED,
                );
            });
        });
        ui.add_space(4.);
        let selection = ui.id().with("smart-group-id");
        let previous = ui
            .data(|d| d.get_temp::<String>(selection))
            .unwrap_or_default();
        let mut selected = groups
            .iter()
            .position(|g| g["id"] == previous)
            .or_else(|| groups.iter().position(|g| g["id"] == active))
            .unwrap_or(0);
        let width = ui.available_width();
        let rail = (width * 0.26).clamp(180., 235.);
        let height = ui.available_height().max(155.);
        let rect = ui
            .allocate_exact_size(vec2(width, height), Sense::hover())
            .0;
        let mut left = pane(
            ui,
            Rect::from_min_size(rect.min, vec2(rail, height)),
            "smart-groups",
        );
        left.horizontal(|ui| {
            ui.set_min_height(32.);
            label(ui, "优先顺序", 14., INK);
            ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                label(ui, format!("{} 组", groups.len()), 12., MUTED);
            });
        });
        left.separator();
        ScrollArea::vertical()
            .id_salt("group-rail")
            .auto_shrink([false, false])
            .show_rows(&mut left, 54., groups.len(), |ui, range| {
                for index in range {
                    let g = &groups[index];
                    let id = text(&g["id"]);
                    let count = arr(&data["members"][id]).len();
                    let (r, response) =
                        ui.allocate_exact_size(vec2(ui.available_width(), 54.), Sense::click());
                    if selected == index || response.hovered() {
                        ui.painter().rect_filled(
                            r,
                            8,
                            if selected == index {
                                Color32::from_rgb(49, 45, 77)
                            } else {
                                LINE
                            },
                        );
                    }
                    txt(
                        ui.painter(),
                        r.left() + 10.,
                        r.center().y,
                        &format!("{:02}", index + 1),
                        12.,
                        if selected == index { LILAC } else { MUTED },
                    );
                    if active == id {
                        ui.painter()
                            .circle_filled(pos2(r.right() - 11., r.center().y), 3.4, MINT);
                    }
                    let title = text(&g["name"]);
                    let max = ((r.width() - 49.) / 13.7).max(4.) as usize;
                    txt(
                        ui.painter(),
                        r.left() + 34.,
                        r.top() + 17.,
                        &short(title, max),
                        13.5,
                        if selected == index { INK } else { TEXT },
                    );
                    let detail = format!("{count} 个  ·  ≤ {} ms", num(&g["limit"]));
                    txt(
                        ui.painter(),
                        r.left() + 34.,
                        r.top() + 37.,
                        &detail,
                        11.5,
                        MUTED,
                    );
                    if response
                        .on_hover_cursor(CursorIcon::PointingHand)
                        .on_hover_text(title)
                        .clicked()
                    {
                        selected = index;
                    }
                }
            });
        let group = &groups[selected];
        let id = text(&group["id"]);
        if previous != id {
            ui.data_mut(|d| d.insert_temp(selection, id.to_owned()));
        }
        let split = rect.left() + rail + 14.;
        ui.painter()
            .vline(split, rect.y_range(), Stroke::new(1f32, LINE));
        let mut right = pane(
            ui,
            Rect::from_min_max(pos2(split + 17., rect.top()), rect.max),
            "smart-members",
        );
        if let Some(action) = members(&mut right, data, group, &table, self.query.trim()) {
            intent = Some(action);
        }
        self.extension_action(intent);
    }
}

fn pane(ui: &mut Ui, rect: Rect, salt: &str) -> Ui {
    ui.new_child(
        UiBuilder::new()
            .id_salt(salt)
            .max_rect(rect)
            .layout(Layout::top_down(Align::Min)),
    )
}

fn clipped(ui: &mut Ui, value: &str, size: f32, color: Color32) {
    ui.add(Label::new(RichText::new(value).size(size).color(color)).truncate());
}

fn plugin_row(ui: &mut Ui, plugin: &V, instances: &[(&V, &V)], locked: bool) -> Option<Intent> {
    let id = text(&plugin["id"]);
    let name = text(&plugin["name"]);
    let enabled = yes(&plugin["enabled"]);
    let connections = num(&plugin["connections"]);
    let local = instances.first().copied().filter(|_| instances.len() == 1);
    let mut action = None;
    let (r, _) = ui.allocate_exact_size(vec2(ui.available_width(), 60.), Sense::hover());
    let color = if !enabled {
        MUTED
    } else {
        match text(&plugin["group"]) {
            "网络" | "数据" => MINT,
            "开发" | "自动化" => LILAC,
            "通知" => AMBER,
            _ => Color32::from_rgb(140, 193, 250),
        }
    };
    let p = ui.painter();
    let center = pos2(r.left() + 18., r.center().y);
    p.circle_filled(center, 17., color.gamma_multiply(0.14));
    p.text(
        center,
        Align2::CENTER_CENTER,
        name.chars().next().unwrap_or('·'),
        FontId::proportional(17.),
        color,
    );
    p.hline(r.x_range(), r.bottom() + 3., Stroke::new(1f32, LINE));

    let mut detail = pane(
        ui,
        Rect::from_min_max(r.min + vec2(48., 7.), r.max - vec2(265., 0.)),
        "plugin-caption",
    );
    detail.spacing_mut().item_spacing.y = 2.;
    clipped(&mut detail, name, 15., if enabled { INK } else { MUTED });
    let help = text(&plugin["help"]);
    clipped(
        &mut detail,
        if help.is_empty() {
            text(&plugin["group"])
        } else {
            help
        },
        12.5,
        MUTED,
    );

    let mut tools = ui.new_child(
        UiBuilder::new()
            .id_salt("plugin-tools")
            .max_rect(Rect::from_min_max(pos2(r.right() - 257., r.top()), r.max))
            .layout(Layout::right_to_left(Align::Center)),
    );
    tools.add_enabled_ui(!locked, |ui| {
        if switch(ui, enabled) {
            let body = json!({"id":id,"enabled":!enabled});
            action = Some(if enabled {
                Intent::Confirm(
                    format!("停用 {} 插件？", short(name, 20)),
                    "plugins/toggle",
                    body,
                )
            } else {
                Intent::Post("plugins/toggle", body)
            });
        }
    });
    tools.add_space(8.);
    let status = if !enabled {
        "已停用".to_owned()
    } else if let Some((svc, process)) = local {
        let state = match text(&process["state"]) {
            "running" => "运行",
            "starting" => "启动中",
            _ => "已停止",
        };
        format!("{} · {}", state, num(&svc["port"]))
    } else if instances.len() > 1 {
        format!("{} 个实例", instances.len())
    } else if connections > 0 {
        format!("{connections} 个连接")
    } else if yes(&plugin["native"]) {
        "内置模块".to_owned()
    } else if yes(&plugin["custom"]) {
        "自定义".to_owned()
    } else {
        text(&plugin["group"]).to_owned()
    };
    if enabled {
        let (caption, next) = if id == "smartclash" {
            ("打开", Intent::Page(4))
        } else if id == "tailnet" {
            ("管理网络", Intent::Web("#tailnet"))
        } else if id == "mihomo" {
            ("控制台", Intent::Web("#mihomo"))
        } else if let Some((service, process)) = local {
            let body = || json!({"port":service["port"],"service":service});
            match text(&process["state"]) {
                "running" | "starting" => (
                    "停止",
                    Intent::Confirm(format!("停止 {}？", short(name, 20)), "stop", body()),
                ),
                "stopped" => ("启动", Intent::Post("start", body())),
                _ => ("管理", Intent::Web("#plugins")),
            }
        } else if instances.len() > 1 {
            ("管理", Intent::Web("#plugins"))
        } else if connections > 0 {
            ("连接", Intent::Web("#integrations"))
        } else {
            ("接入", Intent::Web("#integrations"))
        };
        if btn(&mut tools, caption, false) {
            action = Some(next);
        }
    }
    tools.add_space(6.);
    clipped(
        &mut tools,
        &status,
        12.5,
        if local.is_some_and(|(_, p)| p["state"] == "running") {
            MINT
        } else {
            MUTED
        },
    );
    action
}

fn smart_command(data: &V, operation: &str, mut body: V) -> V {
    body["revision"] = data["revision"].clone();
    body["op"] = json!(operation);
    body
}

struct Node {
    name: String,
    note: String,
    search: String,
}

struct NodeTable {
    revision: String,
    nodes: HashMap<String, Node>,
}

// A live update replaces samples, not the catalog. Keep only public display
// fields and search text, keyed by the configuration revision.
fn node_table(ui: &Ui, data: &V) -> Arc<NodeTable> {
    let key = ui.id().with("smart-catalog");
    let revision = text(&data["revision"]);
    if let Some(current) = ui.data(|d| d.get_temp::<Arc<NodeTable>>(key)) {
        if current.revision == revision {
            return current;
        }
    }
    let mut nodes = HashMap::new();
    for source in arr(&data["sources"]) {
        let provider = text(&source["name"]);
        for entry in arr(&source["nodes"]) {
            let name = text(&entry["name"]);
            let region = text(&entry["region"]);
            let city = text(&entry["city"]);
            let place = if city.is_empty() { region } else { city };
            let protocol = text(&entry["type"]);
            let mut note = provider.to_owned();
            for item in [place, protocol, if yes(&entry["udp"]) { "UDP" } else { "" }] {
                if !item.is_empty() {
                    if !note.is_empty() {
                        note.push_str("  ·  ");
                    }
                    note.push_str(item);
                }
            }
            if let Some(rate) = entry["rate"].as_f64().filter(|n| *n > 0.) {
                note.push_str(&format!("  ·  {rate}×"));
            }
            let search = format!("{name} {region} {note}").to_lowercase();
            nodes.insert(
                text(&entry["id"]).into(),
                Node {
                    name: name.into(),
                    note,
                    search,
                },
            );
        }
    }
    let result = Arc::new(NodeTable {
        revision: revision.into(),
        nodes,
    });
    ui.data_mut(|d| d.insert_temp(key, result.clone()));
    result
}

struct Matches {
    revision: String,
    group: String,
    query: String,
    rows: Vec<usize>,
}

fn matches_for(
    ui: &Ui,
    table: &NodeTable,
    group: &V,
    ids: &[V],
    query: &str,
) -> Option<Arc<Matches>> {
    if query.is_empty() {
        return None;
    }
    let group_id = text(&group["id"]);
    let slot = ui.id().with("smart-filter");
    if let Some(cache) = ui.data(|d| d.get_temp::<Arc<Matches>>(slot)) {
        if cache.revision == table.revision && cache.group == group_id && cache.query == query {
            return Some(cache);
        }
    }
    let needle = query.to_lowercase();
    let whole_group = text(&group["name"]).to_lowercase().contains(&needle);
    let rows = ids
        .iter()
        .enumerate()
        .filter_map(|(i, id)| {
            (whole_group
                || table
                    .nodes
                    .get(text(id))
                    .is_some_and(|n| n.search.contains(&needle)))
            .then_some(i)
        })
        .collect();
    let list = Arc::new(Matches {
        revision: table.revision.clone(),
        group: group_id.into(),
        query: query.into(),
        rows,
    });
    ui.data_mut(|d| d.insert_temp(slot, list.clone()));
    Some(list)
}

fn members(ui: &mut Ui, data: &V, group: &V, table: &NodeTable, query: &str) -> Option<Intent> {
    let mut intent = None;
    let group_id = text(&group["id"]);
    let ids = arr(&data["members"][group_id]);
    let filtered = matches_for(ui, table, group, ids, query);
    let count = filtered.as_ref().map_or(ids.len(), |m| m.rows.len());
    let style = match text(&group["style"]) {
        "speed" => "低延迟",
        "stable" => "稳定优先",
        "cost" => "节省流量",
        "order" => "原始顺序",
        _ => "综合优选",
    };
    let testing = yes(&data["testing"]);
    let core = yes(&data["core"]);
    ui.horizontal(|ui| {
        ui.set_min_height(32.);
        let summary = if filtered.is_some() {
            format!("匹配 {count} / {} 个节点", ids.len())
        } else {
            format!(
                "{style}  ·  {} / {} 个达标",
                num(&data["good"][group_id]),
                ids.len()
            )
        };
        label(ui, summary, 13., TEXT);
        ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
            if testing {
                let title = format!(
                    "停止测速  {} / {}",
                    num(&data["progress"]),
                    num(&data["total"])
                );
                if btn(ui, &title, false) {
                    intent = Some(Intent::Post(
                        "smartclash",
                        smart_command(data, "stopTest", json!({})),
                    ));
                }
            } else {
                ui.add_enabled_ui(core && !ids.is_empty(), |ui| {
                    if btn(ui, "组内测速", true) {
                        intent = Some(Intent::Post(
                            "smartclash",
                            smart_command(data, "test", json!({"id":group_id})),
                        ));
                    }
                });
            }
        });
    });
    ui.separator();
    if count == 0 {
        ui.add_space(14.);
        label(
            ui,
            if query.is_empty() {
                "本组暂无可用节点，请检查订阅和筛选条件。"
            } else {
                "本组没有匹配的节点。"
            },
            13.,
            MUTED,
        );
        return intent;
    }

    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs() as i64;
    let chosen = if data["preferences"]["mode"] != "direct" && data["chosen"]["group"] == group_id {
        text(&data["chosen"]["node"])
    } else {
        ""
    };
    let ttl = (num(&data["preferences"]["interval"]) * 6).max(180);
    let limit = num(&group["limit"]);
    ScrollArea::vertical()
        .id_salt(("smart-rows", group_id, query))
        .auto_shrink([false, false])
        .show_rows(ui, 53., count, |ui, range| {
            for i in range {
                let slot = filtered.as_ref().map_or(i, |m| m.rows[i]);
                let Some(id) = ids.get(slot).map(text) else {
                    continue;
                };
                let Some(item) = table.nodes.get(id) else {
                    continue;
                };
                let sample = &data["samples"][id];
                let pin = data["pinned"] == id;
                let avoid = num(&sample["avoid"]) > now;
                let (delay, col) = delay_label(sample, avoid, now, ttl, limit);
                let (r, _) =
                    ui.allocate_exact_size(vec2(ui.available_width(), 53.), Sense::hover());
                let p = ui.painter().clone();
                if chosen == id {
                    p.circle_filled(pos2(r.left() + 5., r.center().y), 3.4, MINT);
                }
                p.hline(r.x_range(), r.bottom() + 3., Stroke::new(1f32, LINE));
                let bars = r.width() > 470.;
                let right_edge = r.right() - if bars { 202. } else { 127. };
                let mut name = pane(
                    ui,
                    Rect::from_min_max(r.min + vec2(16., 4.), pos2(right_edge, r.bottom())),
                    id,
                );
                name.spacing_mut().item_spacing.y = 2.;
                clipped(
                    &mut name,
                    &item.name,
                    14.,
                    if chosen == id { MINT } else { INK },
                );
                if pin {
                    clipped(
                        &mut name,
                        &format!("临时优先  ·  {}", item.note),
                        12.,
                        LILAC,
                    );
                } else {
                    clipped(&mut name, &item.note, 12., MUTED);
                }
                if bars {
                    let history = arr(&sample["history"]);
                    for (i, v) in history.iter().rev().take(9).enumerate() {
                        let ms = num(v);
                        let h = (4. + ms as f32 / 22.).clamp(4., 22.);
                        let color = if ms > 0 && ms <= limit { MINT } else { AMBER };
                        let strip = Rect::from_min_size(
                            pos2(r.right() - 137. - 7. * i as f32, r.center().y + 10. - h),
                            vec2(4., h),
                        );
                        p.rect_filled(strip, 2, color.gamma_multiply(0.72));
                    }
                }
                let mut actions = ui.new_child(
                    UiBuilder::new()
                        .id_salt(("node-actions", id))
                        .max_rect(Rect::from_min_max(pos2(r.right() - 125., r.top()), r.max))
                        .layout(Layout::right_to_left(Align::Center)),
                );
                actions.spacing_mut().item_spacing.x = 5.;
                actions.menu_button("···", |ui| {
                    for (title, op, minutes) in [
                        if pin {
                            ("取消优先", "pin", 0)
                        } else {
                            ("优先使用 15 分钟", "pin", 15)
                        },
                        if avoid {
                            ("取消暂避", "avoid", 0)
                        } else {
                            ("暂避 30 分钟", "avoid", 30)
                        },
                    ] {
                        if ui.button(title).clicked() {
                            intent = Some(Intent::Post(
                                "smartclash",
                                smart_command(data, op, json!({"id":id,"minutes":minutes})),
                            ));
                            ui.close_menu();
                        }
                    }
                });
                let button = Button::new(RichText::new(delay).size(12.5).color(col))
                    .min_size(vec2(75., 29.))
                    .corner_radius(7);
                if actions
                    .add_enabled(core && !testing, button)
                    .on_hover_ui(|ui| {
                        if let Some(ms) = sample["median"].as_i64() {
                            ui.label(format!(
                                "中位数 {ms} ms · 成功 {}/{}",
                                num(&sample["success"]),
                                num(&sample["samples"])
                            ));
                        }
                        ui.label("单独测速");
                    })
                    .clicked()
                {
                    intent = Some(Intent::Post(
                        "smartclash",
                        smart_command(data, "test", json!({"id":id})),
                    ));
                }
            }
        });
    intent
}

fn delay_label(sample: &V, avoid: bool, now: i64, ttl: i64, limit: i64) -> (String, Color32) {
    let at = num(&sample["at"]);
    let delay = num(&sample["ms"]);
    if avoid {
        ("已暂避".into(), MUTED)
    } else if at == 0 {
        ("待测".into(), MUTED)
    } else if now.saturating_sub(at) > ttl {
        ("待复测".into(), MUTED)
    } else if num(&sample["fails"]) > 0 || delay <= 0 {
        (
            sample["failure"].as_str().unwrap_or("测速失败").to_owned(),
            AMBER,
        )
    } else {
        (
            format!("{delay} ms"),
            if delay <= limit { MINT } else { AMBER },
        )
    }
}
