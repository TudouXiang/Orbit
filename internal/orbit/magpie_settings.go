package orbit

import (
	"net/http"
	"strings"
)

func validMagpieKey(key string) bool {
	if len(key) < 16 || len(key) > 4096 {
		return false
	}
	for i := range len(key) {
		c := key[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0) {
			return false
		}
	}
	return true
}

func (s *Server) magpieSettings(w http.ResponseWriter, r *http.Request) {
	if !s.operatorOnly(w, r) {
		return
	}
	if !magpieAvailable() {
		http.Error(w, "这台设备未配置 Magpie 管理入口", 404)
		return
	}
	if r.Method == "POST" {
		var req struct {
			Key string `json:"key"`
		}
		if !orbitBody(w, r, &req) {
			return
		}
		if !validMagpieKey(req.Key) {
			http.Error(w, "WebKey 需要 16–4096 位，仅支持英文字母、数字和 - . _ ~", 400)
			return
		}
		if !s.writeMu.TryLock() {
			http.Error(w, "其他服务操作尚未完成，请稍后再试", 409)
			return
		}
		defer s.writeMu.Unlock()
		err := setMagpieWebKey(req.Key)
		s.states.invalidate()
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
	} else if r.Method != "GET" {
		http.Error(w, "操作不支持", 405)
		return
	}
	orbitReply(w, map[string]bool{"running": magpieWebTargetReady(), "configured": magpieConfigured()}, nil)
}
