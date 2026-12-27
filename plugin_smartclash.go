package main

import (
	"net/http"
	"sync"

	"orbit/smartclash"
)

func init() {
	registerPlugin(appPlugin{
		appType: appType{ID: "smartclash", Name: "SmartClash", Group: "网络", Port: 17891, Mark: "bolt", Help: "跨订阅混合节点组，优先直连，按站点和延迟自动回退。", Docs: "https://wiki.metacubex.one/"},
		order:   16, native: true, recommended: true,
	})
}

type smartModule struct {
	mu      sync.RWMutex
	service *smartclash.Service
}

func (s *Server) configureSmartClash(enabled bool) {
	m := &s.smart
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.service != nil && !enabled {
		m.service.Close()
		m.service = nil
	}
	if enabled && m.service == nil {
		m.service = smartclash.Open(s.file+".smartclash", 17891)
		m.service.Run()
	}
}
func (s *Server) smartClashAPI(w http.ResponseWriter, r *http.Request) {
	if !s.operatorOnly(w, r) {
		return
	}
	if !s.hub.pinPlugin("smartclash") {
		http.Error(w, "SmartClash 插件已停用", 403)
		return
	}
	defer s.hub.unpinPlugin("smartclash")
	s.smart.mu.RLock()
	defer s.smart.mu.RUnlock()
	if s.smart.service == nil {
		http.Error(w, "插件未就绪，请重新加载", 503)
		return
	}
	s.smart.service.ServeHTTP(w, r)
}
