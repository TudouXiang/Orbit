package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testNetServer(t *testing.T) *Server {
	t.Helper()
	// Exercise the same plugin gate and cleanup sequence as the real startup.
	s := sampleHub(t)
	t.Cleanup(s.startNetwork())
	return s
}

func netCall(s *Server, path, method, body string, authorized bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:9780/api/network"+path, strings.NewReader(body))
	req.Header.Set("X-Orbit", "1")
	if authorized {
		req.Header.Set("X-Orbit-Key", s.operator)
	}
	w := httptest.NewRecorder()
	s.networkAPI(w, req)
	return w
}

type mockNetHTTP func(*http.Request) (*http.Response, error)

func (f mockNetHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNetworkSitesAndPermissions(t *testing.T) {
	s := testNetServer(t)
	var requests atomic.Int32
	s.network.probeTransport = mockNetHTTP(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.Method != "GET" || len(r.Header) != 1 || r.Header.Get("User-Agent") == "" {
			t.Error("unexpected request headers")
		}
		code := 401
		switch r.URL.Host {
		case "api.openai.com":
		case "api.anthropic.com":
			code = 403
		case "api.github.com":
			code = 200
		case "registry-1.docker.io":
			return nil, errors.New("private detail")
		default:
			t.Error("unexpected target", r.URL.Host)
		}
		return &http.Response{StatusCode: code, Body: http.NoBody}, nil
	})
	for _, endpoint := range []string{"check", "watch", "peers", "ping", "measure", "groups", "switch", "connect", "disconnect", "auto"} {
		if res := netCall(s, "/"+endpoint, "POST", "{}", false); res.Code != 403 {
			t.Fatal(endpoint, res.Code)
		}
	}
	s.network.tick(t.Context(), time.Now())
	if requests.Load() != 0 {
		t.Fatal("unsolicited probes")
	}
	res := netCall(s, "/check", "POST", "{}", true)
	var rows []netResult
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &rows) != nil || len(rows) != 4 {
		t.Fatal(res.Body.String())
	}
	if !rows[0].OK || rows[1].OK || !rows[2].OK || rows[3].OK || strings.Contains(res.Body.String(), "private detail") {
		t.Fatal(rows)
	}
	if netCall(s, "/watch", "POST", `{"enable":true}`, true).Code != 200 {
		t.Fatal("save")
	}
	s.network.tick(t.Context(), time.Now().Add(time.Minute))
	if requests.Load() != 4 {
		t.Fatal("duplicate round")
	}
	s.network.tick(t.Context(), time.Now().Add(time.Hour))
	if requests.Load() != 8 {
		t.Fatal("scheduled round missing")
	}
	public := netCall(s, "", "GET", "", false).Body.String()
	if strings.Contains(public, "secret") || strings.Contains(public, "ranks") || !strings.Contains(public, "401") {
		t.Fatal(public)
	}
	reloaded := &Server{file: s.file, port: s.port}
	defer reloaded.startNetwork()()
	stored, _ := reloaded.network.snapshot()
	if !stored.Watch || len(stored.Sites) != 8 {
		t.Fatal("network history was not persisted")
	}
}

func TestNetworkPeers(t *testing.T) {
	s := testNetServer(t)
	pings := 0
	s.network.runTail = func(ctx context.Context, args ...string) ([]byte, error) {
		if slices.Equal(args, []string{"status", "--json"}) {
			return []byte(`{"BackendState":"Running","Peer":{"one":{"HostName":"office","Online":true,"TailscaleIPs":["100.64.0.1"]},"two":{"Online":false,"TailscaleIPs":["100.64.0.2"]}}}`), nil
		}
		if !slices.Equal(args, []string{"ping", "--c=2", "--timeout=2s", "--until-direct=false", "100.64.0.1"}) {
			t.Fatal(args)
		}
		pings++
		return []byte("pong from office (100.64.0.1) via DERP(hkg) in 83ms\npong from office (100.64.0.1) via 192.168.0.2:41641 in 3ms\n"), nil
	}
	for _, addr := range []string{"100.64.0.2", "8.8.8.8", "--help"} {
		if _, err := s.network.ping(t.Context(), addr); err == nil {
			t.Fatal("accepted unknown peer", addr)
		}
	}
	p, err := s.network.ping(t.Context(), "100.64.0.1")
	if err != nil || pings != 1 || p.Mode != "直连" || p.MS != 43 || p.Received != 2 {
		t.Fatal(p, err)
	}
}

func TestNetworkMihomo(t *testing.T) {
	s := testNetServer(t)
	const group = "工作 分流"
	const secret = "fixture-secret-DO-NOT-RETURN"
	var mu sync.Mutex
	current := "Tokyo"
	var writes, checks int
	var refuseSwitch atomic.Bool
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "no", 401)
			return
		}
		switch r.URL.Path {
		case "/proxies":
			fmt.Fprintf(w, `{"proxies":{"工作 分流":{"type":"Selector","now":%q,"all":["Tokyo","HK 1","DIRECT","Auto"]},"Auto":{"type":"URLTest","all":["Tokyo"]},"Tokyo":{"type":"VMess"},"HK 1":{"type":"Shadowsocks"},"DIRECT":{"type":"DIRECT"}}}`, current)
		case "/proxies/Tokyo/delay", "/proxies/HK 1/delay":
			if r.URL.Query().Get("url") != netTargets[0].URL || r.Method != "GET" {
				t.Error("unexpected delay request", r.URL)
			}
			checks++
			if strings.Contains(r.URL.Path, "Tokyo") {
				io.WriteString(w, `{"delay":300}`)
			} else {
				io.WriteString(w, `{"delay":80}`)
			}
		case "/proxies/" + group:
			if refuseSwitch.Load() {
				http.Error(w, "refused", 409)
				return
			}
			var data struct{ Name string }
			if r.Method != "PUT" || json.NewDecoder(r.Body).Decode(&data) != nil {
				t.Error("unexpected selection")
			}
			writes++
			current = data.Name
			w.WriteHeader(204)
		default:
			t.Error("unexpected controller request", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer fake.Close()
	port := fake.Listener.Addr().(*net.TCPAddr).Port
	connect := netAction{Port: port, Secret: secret}
	ctx := t.Context()
	resp, err := s.network.execute(ctx, "/connect", connect, s.port)
	if err != nil || !slices.Equal(resp.([]netGroup)[0].Nodes, []string{"Tokyo", "HK 1"}) {
		t.Fatal(resp, err)
	}
	for _, allowed := range []bool{true, false} {
		if strings.Contains(netCall(s, "", "GET", "", allowed).Body.String(), secret) {
			t.Fatal("controller secret returned")
		}
	}
	if _, err := s.network.execute(ctx, "/connect", netAction{Port: port + 1, Reuse: true}, s.port); err == nil {
		t.Fatal("forwarded reused secret to changed port")
	}
	action := netAction{Port: port, Group: group, Target: "openai", Current: "Tokyo", Nodes: []string{"Auto"}}
	if _, err := s.network.execute(ctx, "/measure", action, s.port); err == nil {
		t.Fatal("nested group accepted")
	}
	action.Nodes = []string{"Tokyo", "HK 1"}
	if _, err := s.network.execute(ctx, "/measure", action, s.port); err != nil {
		t.Fatal(err)
	}
	action.Enable = true
	if _, err := s.network.execute(ctx, "/auto", action, s.port); err == nil {
		t.Fatal("automatic without confirmation")
	}
	action.Confirm = true
	if _, err := s.network.execute(ctx, "/auto", action, s.port); err != nil {
		t.Fatal(err)
	}
	verify := func(want string, n int) {
		mu.Lock()
		defer mu.Unlock()
		if writes != n || current != want {
			t.Fatalf("wanted %s/%d, got %s/%d", want, n, current, writes)
		}
	}
	now := time.Now()
	s.network.tick(ctx, now)
	verify("Tokyo", 0)
	s.network.tick(ctx, now.Add(time.Minute))
	verify("Tokyo", 0)
	s.network.tick(ctx, now.Add(11*time.Minute))
	verify("HK 1", 1)
	action.Nodes = []string{"Tokyo"}
	if _, err := s.network.execute(ctx, "/switch", action, s.port); err == nil {
		t.Fatal("stale selection accepted")
	}
	if d, _ := s.network.snapshot(); d.Rule == nil {
		t.Fatal("stale selection disabled automatic rule")
	}
	action.Current = "HK 1"
	refuseSwitch.Store(true)
	if _, err := s.network.execute(ctx, "/switch", action, s.port); err == nil {
		t.Fatal("failed selection accepted")
	}
	if d, _ := s.network.snapshot(); d.Rule == nil {
		t.Fatal("failed selection disabled automatic rule")
	}
	refuseSwitch.Store(false)
	if _, err := s.network.execute(ctx, "/switch", action, s.port); err != nil {
		t.Fatal(err)
	}
	verify("Tokyo", 2)
	d, _ := s.network.snapshot()
	if d.Rule != nil || len(d.Ranks) != 6 || checks != 6 {
		t.Fatal("unexpected measurement count or rule after manual switch")
	}
	if _, err := s.network.execute(ctx, "/disconnect", netAction{}, s.port); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.network.path)
	if strings.Contains(string(raw), secret) {
		t.Fatal("secret retained after disconnect")
	}
}

func TestNetworkSwitchPolicy(t *testing.T) {
	now := time.Now()
	rule := netAutoRule{Current: "A", LastSwitch: now.UnixMilli()}
	rows := []netResult{{Node: "A", MS: 360, OK: true}, {Node: "B", MS: 100, OK: true}}
	if rule.decide(rows, now.Add(time.Minute)) != "" || rule.Candidate != "" {
		t.Fatal("cooldown ignored")
	}
	now = now.Add(31 * time.Minute)
	if rule.decide(rows, now) != "" || rule.Candidate != "B" {
		t.Fatal("first round must not switch")
	}
	rows[1].MS = 320
	if rule.decide(rows, now.Add(10*time.Minute)) != "" || rule.Candidate != "" {
		t.Fatal("small improvement should reset streak")
	}
	rows[1].MS = 100
	rows[0].OK = false
	if rule.decide(rows, now.Add(20*time.Minute)) != "" || rule.decide(rows, now.Add(30*time.Minute)) != "B" {
		t.Fatal("no failover after two rounds")
	}
}

func TestNetworkRedirect(t *testing.T) {
	var hits atomic.Int32
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer redirect.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, redirect.URL, 302) }))
	defer origin.Close()
	c := netController{Port: origin.Listener.Addr().(*net.TCPAddr).Port, Secret: "protected"}
	if _, err := c.list(t.Context()); err == nil || hits.Load() != 0 {
		t.Fatal("followed controller redirect")
	}
}

func sampleNetTraffic() *netTraffic {
	rows := make([]netCounter, 24)
	for i := range rows {
		rows[i] = netCounter{Name: fmt.Sprintf("Ethernet adapter %d", i), Kind: "有线", Up: i%2 == 0, RX: 1000000000, TX: 300000}
	}
	return &netTraffic{read: func() ([]netCounter, error) { return slices.Clone(rows), nil }}
}

func BenchmarkNetworkTraffic(b *testing.B) {
	collector := sampleNetTraffic()
	b.ReportAllocs()
	for b.Loop() {
		if data, err := collector.sample(); err != nil || len(data) == 0 {
			b.Fatal(err)
		}
	}
}

func TestNetworkTrafficCache(t *testing.T) {
	var calls atomic.Int32
	collector := netTraffic{read: func() ([]netCounter, error) {
		return []netCounter{{Name: "Wi-Fi", RX: uint64(calls.Add(1))}}, nil
	}}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			data, err := collector.sample()
			if err != nil || !strings.Contains(string(data), `"rx":1`) {
				t.Error("cache miss", err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("native calls %d", calls.Load())
	}
	collector.captured = time.Now().Add(-2 * time.Second)
	data, err := collector.sample()
	if err != nil || !strings.Contains(string(data), `"rx":2`) {
		t.Fatal("stale counter")
	}
}

func TestNetworkUnreadableConfigurationIsReadOnly(t *testing.T) {
	for _, original := range []string{
		`{"controller":{"secret":"private",`,
		`{"controller":{"port":9780,"secret":"private"},"watch":true}`,
		`{"controller":{"port":0,"secret":"private"}}`,
		`null`,
	} {
		s := &Server{file: filepath.Join(fixtureDir(t), "local.json"), port: 9780, operator: "operator"}
		path := s.file + ".network"
		if err := os.WriteFile(path, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
		s.network.probeTransport = mockNetHTTP(func(*http.Request) (*http.Response, error) {
			t.Error("attempted a probe despite read-only state")
			return nil, errors.New("blocked")
		})
		stop := s.startNetwork()
		if !s.network.readOnly {
			t.Fatal("invalid configuration accepted")
		}
		for _, op := range []string{"watch", "check", "connect", "disconnect", "auto", "switch"} {
			if w := netCall(s, "/"+op, "POST", `{"enable":true}`, true); w.Code != 400 || strings.Contains(w.Body.String(), "private") {
				t.Fatal("write accepted or credential exposed", op, w.Code)
			}
		}
		if err := s.network.save(netData{}); err == nil {
			t.Fatal("direct save bypassed read-only state")
		}
		s.network.tick(t.Context(), time.Now())
		stop()
		if raw, err := os.ReadFile(path); err != nil || string(raw) != original {
			t.Fatal("damaged original configuration")
		}
	}
}
