package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Management requires a separate, explicit binding. An existing preview file
// must never gain privileges when the binary is upgraded.
type tailAccess struct {
	Host         string `json:"host"`
	Account      string `json:"account"`
	DefaultHTTPS bool   `json:"defaultHTTPS,omitempty"`
	MagpieWeb    bool   `json:"magpieWeb,omitempty"`
	owner        bool
}

func loadTailAccess(file string) tailAccess {
	if file == "" {
		return tailAccess{}
	}
	path := file + ".owner"
	_, err := os.Stat(path)
	p := tailAccess{owner: !errors.Is(err, os.ErrNotExist)}
	if !p.owner {
		path = file + ".preview"
	}
	if readPrivate(path, &p) != nil || len(p.Account) != 64 {
		return tailAccess{}
	}
	name, port, err := net.SplitHostPort(p.Host)
	n, e := strconv.Atoi(port)
	if err != nil || !tailHostname.MatchString(name) || !strings.HasSuffix(name, ".ts.net") || e != nil || !validPort(n) {
		return tailAccess{}
	}
	return p
}

// Only the standard owner binding can opt in to the same machine's HTTPS
// root. Never infer a second origin from the client's forwarded headers.
func (s *Server) ownerDNS(a tailAccess) string {
	if !a.owner || s.port != 9780 || len(a.Account) != 64 {
		return ""
	}
	host, port, err := net.SplitHostPort(a.Host)
	if err != nil || port != "9780" || !tailHostname.MatchString(host) || !strings.HasSuffix(host, ".ts.net") {
		return ""
	}
	return host
}

type servePeerKey struct{}
type ownerKey struct{}

// A loopback client can set HTTP headers. Check the proxy process on the
// actual socket, lazily and at most once per keep-alive connection. The
// Tailscale user and origin still need to be checked on EVERY request.
func serveConnection(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, servePeerKey{}, sync.OnceValue(func() bool {
		return trustedServePeer(c)
	}))
}

func viaServe(r *http.Request) bool {
	check, ok := r.Context().Value(servePeerKey{}).(func() bool)
	return ok && check()
}

func tailOwner(r *http.Request) bool {
	return r.Context().Value(ownerKey{}) == true
}

func (p tailAccess) permits(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if p.Host == "" || r.Host != p.Host || err != nil || peer != "127.0.0.1" || r.URL.IsAbs() {
		return false
	}
	if r.Method != "GET" && r.Method != "HEAD" && !(p.owner && r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/api/")) {
		return false
	}
	single := func(k string) string {
		entries := r.Header.Values(k)
		if len(entries) != 1 {
			return ""
		}
		return entries[0]
	}
	if single("X-Forwarded-Proto") != "https" || single("X-Forwarded-Host") != p.Host || len(r.Header.Values("Tailscale-Funnel-Request")) > 0 {
		return false
	}
	if (r.Method == "POST" || len(r.Header.Values("Origin")) != 0) && single("Origin") != "https://"+p.Host {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/api/") && (single("X-Orbit") != "1" ||
		len(r.Header.Values("Sec-Fetch-Site")) != 0 && single("Sec-Fetch-Site") != "same-origin") {
		return false
	}
	login, err := new(mime.WordDecoder).DecodeHeader(single("Tailscale-User-Login"))
	return err == nil && login != "" && accountID(login) == p.Account
}

func forwarded(r *http.Request) bool {
	for k := range r.Header {
		if strings.HasPrefix(k, "X-Forwarded-") || strings.HasPrefix(k, "Tailscale-") || k == "Forwarded" {
			return true
		}
	}
	return false
}

type previewState struct {
	Preview     bool                  `json:"preview"`
	Host        string                `json:"host"`
	Platform    string                `json:"platform"`
	CollectedAt time.Time             `json:"collectedAt"`
	Metrics     Metrics               `json:"metrics"`
	Tail        Tail                  `json:"tail"`
	Config      Config                `json:"config"`
	Ports       []Listener            `json:"ports"`
	States      map[string]string     `json:"states"`
	Processes   map[int]ProcessStatus `json:"processes"`
	Warning     string                `json:"warning"`
}

func projectPreview(raw []byte) ([]byte, error) {
	var p previewState
	if json.Unmarshal(raw, &p) != nil {
		return nil, errors.New("预览数据暂不可用")
	}
	p.Preview = true
	// Drop launch arguments, URL paths, private error text and other processes.
	p.Config = Config{Services: p.Config.Services, Mounts: p.Config.Mounts}
	known := map[int]bool{}
	for i, svc := range p.Config.Services {
		known[svc.Port] = true
		p.Config.Services[i].Path = ""
		if svc.Managed != "" {
			p.Config.Services[i].Managed = "managed"
		}
	}
	for i := range p.Config.Mounts {
		p.Config.Mounts[i].Guard = 0
		p.Config.Mounts[i].Account = ""
	}
	ports := make([]Listener, 0, len(known))
	for _, v := range p.Ports {
		if known[v.Port] {
			ports = append(ports, Listener{Port: v.Port, Process: "已登记服务"})
		}
	}
	p.Ports = ports
	for port, v := range p.Processes {
		if !known[port] {
			delete(p.Processes, port)
			continue
		}
		p.Processes[port] = ProcessStatus{State: v.State}
	}
	if p.Warning != "" {
		p.Warning = "部分本机状态暂时不可用"
	}
	return json.Marshal(p)
}

func (s *Server) previewAPI(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/state":
		s.previewStates.serve(w, r, 2*time.Second, func() ([]byte, error) {
			snapshot, err := s.states.get(r.Context(), false, 2*time.Second, s.stateJSON)
			if err != nil {
				return nil, err
			}
			return projectPreview(snapshot.raw)
		})
	case "/api/apps":
		orbitReply(w, map[string]any{"catalog": s.hub.activeCatalog(), "items": []appListing{}}, nil)
	case "/api/fleet":
		orbitReply(w, map[string]bool{"locked": true}, nil)
	case "/api/jobs":
		w.Write(s.jobs.overview())
	case "/api/network":
		orbitReply(w, s.network.summary(false), nil)
	case "/api/network/traffic":
		s.networkAPI(w, r)
	case "/api/health":
		d := &s.health
		d.mu.Lock()
		samples := append([]vitalPoint(nil), d.samples...)
		rules := append([]watchRule(nil), d.book.Rules...)
		checks := make(map[string]healthReading, len(d.readings))
		for key, value := range d.readings {
			checks[key] = value
		}
		d.mu.Unlock()
		for i := range rules {
			rules[i].Service.Path = ""
			rules[i].Service.Managed = ""
			rules[i].Parent.Path = ""
			rules[i].Parent.Managed = ""
			rules[i].Notify = ""
		}
		orbitReply(w, map[string]any{"samples": samples, "rules": rules, "checks": checks}, nil)
	default:
		http.Error(w, "当前为只读预览，请在主机上的 Orbit 中操作", http.StatusForbidden)
	}
}
