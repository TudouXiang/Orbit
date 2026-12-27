package main

// Mihomo is a native panel, so it does not accept generic HTTP connections.
func init() {
	registerPlugin(appPlugin{
		local: &toolSpec{
			rank:   9,
			binary: "",
			port:   9090,
			hint:   "请在网络质量中使用 Clash Verge 管道或本机控制端口，复用已有代理核心。",
		},
		appType: appType{"mihomo", "Mihomo", "网络", 9090, "globe", "在网络质量中连接本机 External Controller，检测节点并管理自动切换。", "https://wiki.metacubex.one/api/", "", "", "", ""},
		order:   15, native: true, recommended: true,
	})
}
