package main

func init() {
	registerPlugin(appPlugin{
		appType:     appType{"olivetin", "OliveTin", "自动化", 1337, "play", "从 Orbit 触发一个已配置的无参数动作。请填写绑定 ID。", "https://docs.olivetin.app/api/start_action.html", "", "bearer", "绑定 ID", "执行动作"},
		order:       30,
		recommended: true,
		jsonReply:   true,
		validate:    validActionID,
		build: func(param, text string) (pluginRequest, error) {
			return pluginRequest{"/olivetin.api.v1.OliveTinApiService/StartAction", map[string]string{"bindingId": param}}, nil
		},
	})
}
