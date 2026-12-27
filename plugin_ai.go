package main

import "encoding/json"

func init() {
	registerPlugin(appPlugin{
		appType:     appType{"ai", "AI 分析接口", "自动化", 11434, "orbit", "为诊断提供兼容 Chat Completions 的模型。填 API 基础地址（含 /v1），每次发送前可预览。", "https://platform.openai.com/docs/api-reference/chat/create", "/models", "bearer", "模型名称", ""},
		order:       260,
		recommended: true,
		sensitive:   true,
		validate:    func(p string) bool { return p != "" },
		summarize: func(r *appReport, data []byte) {
			var d struct{ Data []json.RawMessage }
			if json.Unmarshal(data, &d) != nil || d.Data == nil {
				return
			}
			r.ok("已读取 %d 个模型", len(d.Data))
		},
	})
}
