package main

import (
	"encoding/json"
	"fmt"
)

func init() {
	registerPlugin(appPlugin{
		appType:     appType{"syncthing", "Syncthing", "数据", 8384, "refresh", "在这里查看同步引擎运行时间和内存使用。", "https://docs.syncthing.net/rest/system-status-get", "/rest/system/status", "key", "", ""},
		order:       90,
		recommended: true,
		summarize: func(r *appReport, data []byte) {
			var d struct {
				Uptime *int64
				Alloc  int64
			}
			if json.Unmarshal(data, &d) != nil || d.Uptime == nil {
				return
			}
			r.ok("已运行 %d 分钟", *d.Uptime/60)
			r.info("已分配内存", fmt.Sprintf("%.1f MiB", float64(d.Alloc)/(1<<20)))
		},
	})
}
