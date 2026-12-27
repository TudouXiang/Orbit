package orbit

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// A separate file lets the machine owner recover access without resetting
// services, operator.key or Tailscale ownership. Missing means disabled.
type panelCredential struct {
	Version  int    `json:"version"`
	Username string `json:"username"`
	Salt     []byte `json:"salt"`
	Digest   []byte `json:"digest"`
}

type panelLogin struct {
	current  atomic.Pointer[panelVerifier]
	change   sync.Mutex
	elevated bool
}

type panelKey struct{}

func panelIdentity(r *http.Request) *panelVerifier {
	login, _ := r.Context().Value(panelKey{}).(*panelVerifier)
	return login
}

func (s *Server) loginEnabled() bool {
	return s.password != "" || s.panel.current.Load() != nil
}

func validPanelName(name string) bool {
	return name != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 64 &&
		!strings.Contains(name, ":") && strings.TrimSpace(name) == name && strings.IndexFunc(name, unicode.IsControl) < 0
}

func (p *panelLogin) load(path string) error {
	var record panelCredential
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		p.current.Store(nil)
		return nil
	}
	if err != nil || json.Unmarshal(data, &record) != nil || record.Version != 1 ||
		!validPanelName(record.Username) || len(record.Salt) != 16 || len(record.Digest) != sha256.Size {
		return errors.New("面板登录文件无法读取，请检查 " + path + " 或在停机时将它移走以恢复默认设置")
	}
	p.current.Store(newPanelVerifier(record))
	return nil
}

// Version 1 uses PBKDF2-HMAC-SHA-256. Basic auth sends credentials for every
// asset and poll. Memoize only a successful match under an ephemeral key so
// concurrent browser requests need one derivation, without caching plaintext.
type panelVerifier struct {
	record panelCredential
	mu     sync.Mutex
	key    [32]byte
	match  []byte
}

func newPanelVerifier(record panelCredential) *panelVerifier {
	v := &panelVerifier{record: record}
	rand.Read(v.key[:])
	return v
}

func panelDigest(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600000, sha256.Size)
}

func (s *Server) acceptLogin(r *http.Request, v *panelVerifier) bool {
	name, password, ok := r.BasicAuth()
	if !ok {
		return false
	}
	if s.password != "" {
		return name == "orbit" && subtle.ConstantTimeCompare([]byte(password), []byte(s.password)) == 1
	}
	if v == nil || name != v.record.Username || len(password) > 256*utf8.UTFMax {
		return false
	}
	mac := hmac.New(sha256.New, v.key[:])
	mac.Write([]byte(password))
	tag := mac.Sum(nil)
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.match) != 0 {
		return hmac.Equal(tag, v.match)
	}
	if r.Context().Err() != nil {
		return false
	}
	digest, err := panelDigest(password, v.record.Salt)
	if err != nil || !hmac.Equal(digest, v.record.Digest) {
		return false
	}
	v.match = tag
	return true
}

type panelStatus struct {
	Enabled  bool   `json:"enabled"`
	Username string `json:"username"`
	Editable bool   `json:"editable"`
	Reason   string `json:"reason"`
}

func (s *Server) panelStatus() panelStatus {
	status := panelStatus{Username: "orbit", Editable: true}
	if v := s.panel.current.Load(); v != nil {
		status.Enabled = true
		status.Username = v.record.Username
	}
	if s.password != "" {
		status.Enabled = true
		status.Editable = false
		status.Reason = "登录由启动环境管理。移除 ORBIT_PASSWORD 并以普通用户重启后可在此设置。"
	}
	if s.panel.elevated {
		status.Editable = false
		status.Reason = "正在以系统管理员权限运行。以普通用户重启后可在此设置登录。"
	}
	return status
}

func (s *Server) panelAccountAPI(w http.ResponseWriter, r *http.Request) {
	if !s.operatorOnly(w, r) {
		return
	}
	if r.Method == http.MethodGet {
		orbitReply(w, s.panelStatus(), nil)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "不支持此操作", http.StatusMethodNotAllowed)
		return
	}
	if status := s.panelStatus(); !status.Editable {
		http.Error(w, status.Reason, http.StatusForbidden)
		return
	}
	var change struct {
		Enabled  *bool  `json:"enabled"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !orbitBody(w, r, &change) {
		return
	}
	if change.Enabled == nil || s.file == "" {
		http.Error(w, "请确认是否启用面板登录", http.StatusBadRequest)
		return
	}
	s.panel.change.Lock()
	defer s.panel.change.Unlock()
	previous := s.panel.current.Load()
	if previous != panelIdentity(r) {
		http.Error(w, "登录设置已变更，请刷新后重试", http.StatusConflict)
		return
	}
	path := s.file + ".account"
	var next *panelVerifier
	if *change.Enabled {
		if !validPanelName(change.Username) {
			http.Error(w, "用户名应为 1 至 64 个字符，不能包含冒号、控制符或首尾空格", http.StatusBadRequest)
			return
		}
		record := panelCredential{Version: 1, Username: change.Username}
		if change.Password == "" && previous != nil {
			record.Salt, record.Digest = previous.record.Salt, previous.record.Digest
		} else {
			length := utf8.RuneCountInString(change.Password)
			if length < 8 || length > 256 || strings.TrimSpace(change.Password) == "" || strings.IndexFunc(change.Password, unicode.IsControl) >= 0 {
				http.Error(w, "密码应为 8 至 256 个字符，不能全为空格或包含控制符", http.StatusBadRequest)
				return
			}
			record.Salt = make([]byte, 16)
			rand.Read(record.Salt)
			digest, err := panelDigest(change.Password, record.Salt)
			if err != nil {
				http.Error(w, "无法生成面板凭据", http.StatusInternalServerError)
				return
			}
			record.Digest = digest
		}
		if storePrivate(path, record) != nil {
			http.Error(w, "无法保存登录设置，原设置未变更", http.StatusInternalServerError)
			return
		}
		next = newPanelVerifier(record)
	} else if previous != nil {
		if tailOwner(r) && !viaServe(r) {
			http.Error(w, "此转发连接无法免登录管理，为避免失去远程访问，请在本机操作", http.StatusConflict)
			return
		}
		if !tailOwner(r) && s.operator == "" {
			http.Error(w, "请先恢复本机操作密钥，再关闭面板登录", http.StatusConflict)
			return
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			http.Error(w, "无法关闭面板登录，原设置未变更", http.StatusInternalServerError)
			return
		}
	}
	s.panel.current.Store(next)
	s.states.invalidate()
	orbitReply(w, s.panelStatus(), nil)
}
