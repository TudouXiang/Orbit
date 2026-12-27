package main

func init() {
	registerPlugin(appPlugin{
		appType:     appType{"backrest", "Backrest", "数据", 9898, "history", "执行已有备份计划。历史快照、校验和恢复在 Backrest 中管理。", "https://garethgeorge.github.io/backrest/docs/api", "", "basic", "计划 ID", "运行备份"},
		order:       40,
		recommended: true,
		jsonReply:   true,
		validate:    validActionID,
		build: func(param, text string) (pluginRequest, error) {
			return pluginRequest{"/v1.Backrest/Backup", map[string]string{"value": param}}, nil
		},
	})
}
