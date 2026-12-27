package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// No network, power or unit APIs in these tests. An unexpected call to an
// unconfigured operation fails the test instead of falling through to production.
func fleetFixture(t testing.TB) *fleetManager {
	t.Helper()
	dir := t.TempDir()
	s := &Server{file: filepath.Join(dir, "orbit.json"), operator: "operator-key", port: 9780}
	s.newFleet(fleetTransport{
		probe: func(context.Context, string, int) bool { t.Error("unexpected probe"); return false },
		remote: func(context.Context, fleetEntry, fleetRequest) (fleetReply, error) {
			t.Error("unexpected peer")
			return fleetReply{}, errors.New("unexpected peer")
		},
		wake: func(string, []byte) error { t.Error("unexpected wake"); return errors.New("unexpected wake") },
		power: func(string) error {
			t.Error("unexpected power operation")
			return errors.New("unexpected power operation")
		},
	})
	t.Cleanup(func() {
		s.fleet.mu.Lock()
		s.fleet.cancelTimerLocked()
		s.fleet.mu.Unlock()
		// Windows may briefly retain a delete-pending handle after atomic
		// replacement. Retry only our own temporary sidecar and its directory.
		for delay := time.Millisecond; delay <= 128*time.Millisecond; delay *= 2 {
			os.Remove(filepath.Join(dir, "orbit.json.fleet"))
			if err := os.Remove(dir); err == nil || os.IsNotExist(err) {
				break
			}
			time.Sleep(delay)
		}
	})
	return &s.fleet
}

func fleetCall(f *fleetManager, method, path, body, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:9780/api/fleet"+path, strings.NewReader(body))
	r.Header.Set("X-Orbit", "1")
	r.Header.Set("X-Orbit-Key", key)
	w := httptest.NewRecorder()
	f.server.fleetAPI(w, r)
	return w
}

func TestFleetConfigurationAndScope(t *testing.T) {
	f := fleetFixture(t)
	key := f.server.operator
	body := `{"device":{"ip":"192.168.2.30","name":"研究室","mac":"02:11:22:33:44:55","rdp":3389,"dev":3000}}`
	if w := fleetCall(f, "POST", "/save", body, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if _, err := os.Stat(f.file); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(body, "192.168.2.30", "8.8.8.8", 1),
		strings.Replace(body, "192.168.2.30", "127.0.0.1", 1),
		strings.Replace(body, "192.168.2.30", "100.100.100.100", 1),
		strings.Replace(body, "192.168.2.30", "10.0.0.0/8", 1),
		strings.Replace(body, "02:11", "ff:11", 1),
		strings.Replace(body, "3389", "65536", 1),
		strings.Replace(body, "3389", "3000", 1),
		strings.Replace(body, `"rdp"`, `"broadcast":"10.1.1.20","rdp"`, 1),
		strings.Replace(body, `"rdp"`, `"at":"19:00","days":[9],"rdp"`, 1),
		body + body, `{"device":{"command":"invalid"}}`,
	} {
		if w := fleetCall(f, "POST", "/save", bad, key); w.Code != 400 {
			t.Fatal(bad, w.Code)
		}
	}
	if w := fleetCall(f, "POST", "/save", body, key); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := fleetCall(f, "GET", "", "", ""); !strings.Contains(w.Body.String(), "locked") || strings.Contains(w.Body.String(), "192.168.") {
		t.Fatal(w.Body.String())
	}
	d := f.data.Devices[0]
	f.io.probe = func(ctx context.Context, addr string, port int) bool {
		if addr != d.IP || port != 3389 && port != 3000 {
			t.Errorf("unknown endpoint %s:%d", addr, port)
		}
		return port == 3000
	}
	for range 2 {
		f.poll(t.Context(), d)
	}
	if len(f.data.Events) != 2 {
		t.Fatal("steady state repeated event", f.data.Events)
	}
	raw := fleetCall(f, "GET", "", "", key).Body.String()
	for _, field := range []string{`"rdp":3389`, `"dev":3000`, `"rdpOpen":false`, `"devOpen":true`, `"state":"online"`} {
		if !strings.Contains(raw, field) {
			t.Errorf("missing %s in %s", field, raw)
		}
	}
	f.io.probe = func(context.Context, string, int) bool { return false }
	f.poll(t.Context(), d)
	if len(f.data.Events) != 3 || !strings.Contains(fleetCall(f, "GET", "", "", key).Body.String(), `"state":"unreachable"`) {
		t.Fatal("missing transition")
	}
	edited := d.fleetDevice
	edited.Name = "工作站"
	if err := f.edit(edited, "", false, false); err != nil {
		t.Fatal(err)
	}
	if err := f.edit(edited, "", false, true); !errors.Is(err, errFleetStale) {
		t.Fatal("stale removal")
	}
	if err := f.edit(f.data.Devices[0].fleetDevice, "", false, true); err != nil {
		t.Fatal(err)
	}
	if len(f.data.Devices) != 0 || len(f.health) != 0 {
		t.Fatal("removed device was retained")
	}
}

func TestFleetWakeScheduleOnceAndManualReplay(t *testing.T) {
	f := fleetFixture(t)
	monday := time.Date(2030, 1, 7, 7, 40, 5, 0, time.Local)
	d := fleetDevice{Name: "书房", IP: "192.168.1.33", MAC: "02:11:22:33:44:55", At: "07:40", Days: []int{1}}
	if err := f.edit(d, "", false, false); err != nil {
		t.Fatal(err)
	}
	id := f.data.Devices[0].ID
	count := 0
	mock := func(addr string, packet []byte) error {
		expected := append(bytes.Repeat([]byte{255}, 6), bytes.Repeat([]byte{2, 17, 34, 51, 68, 85}, 16)...)
		if addr != "255.255.255.255" || !bytes.Equal(expected, packet) {
			t.Fatalf("bad packet %v %v", addr, packet)
		}
		count++
		return nil
	}
	f.io.wake = mock
	for _, at := range []time.Time{monday.Add(-time.Minute), monday, monday.Add(20 * time.Second), monday.Add(24 * time.Hour)} {
		if err := f.wake(id, at, true); err != nil {
			t.Fatal(err)
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	restarted := fleetFixture(t)
	restarted.file = f.file
	if err := restarted.load(); err != nil {
		t.Fatal(err)
	}
	restarted.io.wake = mock
	if err := restarted.wake(id, monday, true); err != nil || count != 1 {
		t.Fatal("restart sent duplicate", err, count)
	}
	cmd := fleetRequest{fleetCommand: fleetCommand{ID: id, Action: "wake"}}
	ticket, err := restarted.command(t.Context(), cmd, "local")
	if err != nil || ticket.Ticket == "" || count != 1 {
		t.Fatal(err, count)
	}
	cmd.Ticket = ticket.Ticket
	if _, err := restarted.command(t.Context(), cmd, "mobile"); err == nil {
		t.Fatal("cross-session ticket")
	}
	if _, err := restarted.command(t.Context(), cmd, "local"); err != nil || count != 2 {
		t.Fatal(err, count)
	}
	if _, err := restarted.command(t.Context(), cmd, "local"); err == nil || count != 2 {
		t.Fatal("replay")
	}
	restarted.file = filepath.Join(t.TempDir(), "missing", "file")
	if err := restarted.wake(id, monday.AddDate(0, 0, 7), true); err == nil || count != 2 {
		t.Fatal("unsafe schedule after save failure")
	}
}

func TestFleetMobileServePort(t *testing.T) {
	tail := Tail{DNS: "demo.private.ts.net", Online: true, Routes: []Route{{Remote: 8443}, {Remote: 9443}}}
	m := fleetPortal{Login: "demo@example.org"}
	for _, port := range []string{"8443", "9443", "443", "65536", "-1", "abc"} {
		m.Host = tail.DNS + ":" + port
		if m.checkServe(tail) == nil {
			t.Fatal("unsafe port accepted", port)
		}
	}
	m.Host = tail.DNS + ":10443"
	if err := m.checkServe(tail); err != nil {
		t.Fatal(err)
	}
	tail.Routes[0].Local = 9798
	if m.checkServe(tail) == nil {
		t.Fatal("shared mobile listener accepted")
	}
}

func TestFleetMobileIsolation(t *testing.T) {
	f := fleetFixture(t)
	token := "abcdef0123456789abcdef0123456789"
	m := &fleetMobile{fleetPortal: fleetPortal{"demo.private.ts.net:8443", "demo@example.org"}, Digest: fleetDigest(token)}
	f.data.Mobile = m
	f.data.Devices = []fleetEntry{{fleetDevice: fleetDevice{ID: "id", Name: "test", MAC: "02:22:22:22:22:22"}, Pair: &fleetPair{Token: "SECRET"}}}
	if view, err := f.snapshot(false); err != nil || !bytes.Contains(view, []byte(m.Login)) {
		t.Fatal("missing local settings")
	}
	for _, test := range []struct {
		name, path, method, ip, login, auth, origin string
		code                                        int
	}{
		{"valid", "/api/fleet", "GET", "127.0.0.1", m.Login, token, "", 200},
		{"headers insufficient", "/api/fleet", "GET", "127.0.0.1", m.Login, "", "", 403},
		{"wrong identity", "/api/fleet", "GET", "127.0.0.1", "other", token, "", 403},
		{"nonlocal", "/api/fleet", "GET", "10.0.0.20", m.Login, token, "", 403},
		{"no origin", "/api/fleet/check", "POST", "127.0.0.1", m.Login, token, "", 403},
		{"wrong origin", "/api/fleet/check", "POST", "127.0.0.1", m.Login, token, "https://wrong", 403},
		{"plain HTTP", "/api/fleet", "GET", "127.0.0.1", m.Login, token, "", 403},
		{"funnel", "/api/fleet", "GET", "127.0.0.1", m.Login, token, "", 403},
		{"wrong target", "/api/fleet", "GET", "127.0.0.1", m.Login, token, "", 403},
		{"configuration", "/api/fleet/save", "POST", "127.0.0.1", m.Login, token, "https://" + m.Host, 403},
		{"general action", "/api/action", "POST", "127.0.0.1", m.Login, token, "https://" + m.Host, 403},
		{"shell", "/", "GET", "127.0.0.1", m.Login, "", "", 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, "http://"+m.Host+test.path, nil)
			req.RemoteAddr = test.ip + ":54321"
			req.Header.Set("Tailscale-User-Login", test.login)
			req.Header.Set("X-Forwarded-Host", m.Host)
			req.Header.Set("X-Forwarded-Proto", "https")
			switch test.name {
			case "plain HTTP":
				req.Header.Set("X-Forwarded-Proto", "http")
			case "funnel":
				req.Header.Set("Tailscale-Funnel-Request", "?1")
			case "wrong target":
				req.Header.Set("X-Forwarded-Host", "wrong.example")
			}
			req.Header.Set("Authorization", "Bearer "+test.auth)
			req.Header.Set("Origin", test.origin)
			req.Header.Set("X-Orbit", "1")
			w := httptest.NewRecorder()
			f.serveMobile(w, req)
			if w.Code != test.code {
				t.Fatal(w.Code, w.Body.String())
			}
			for _, v := range []string{token, m.Digest, m.Login, "02:22:22:22:22:22", "SECRET", "app.js"} {
				if strings.Contains(w.Body.String(), v) {
					t.Errorf("unexpected secret/config %s", v)
				}
			}
		})
	}
}

// Exercise real TLS validation entirely over an in-memory connection.
func TestFleetPairingTrust(t *testing.T) {
	grant := fleetGrant{Bind: "100.90.0.2", Hub: "100.90.0.3"}
	a, _, err := fleetNewReceiver(grant)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := fleetNewReceiver(grant)
	if err != nil {
		t.Fatal(err)
	}
	d := fleetEntry{fleetDevice: fleetDevice{IP: grant.Bind}, Pair: &fleetPair{Certificate: a.Certificate}}
	tr, err := fleetTransportFor(d)
	if err != nil {
		t.Fatal(err)
	}
	tr.TLSClientConfig.ServerName = grant.Bind
	handshake := func(receiver *fleetReceiver) error {
		left, right := net.Pipe()
		defer left.Close()
		defer right.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		cert := tls.Certificate{Certificate: [][]byte{receiver.Certificate}, PrivateKey: ed25519.NewKeyFromSeed(receiver.Private)}
		server := tls.Server(left, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
		client := tls.Client(right, tr.TLSClientConfig)
		done := make(chan error, 1)
		go func() { done <- server.HandshakeContext(ctx) }()
		if err := client.HandshakeContext(ctx); err != nil {
			return err
		}
		return <-done
	}
	if err := handshake(a); err != nil {
		t.Fatal(err)
	}
	if err := handshake(other); err == nil {
		t.Fatal("unpaired server with same IP accepted")
	}
}

func TestFleetProbeLimitsAndInvalidation(t *testing.T) {
	f := fleetFixture(t)
	for i := range 12 {
		f.data.Devices = append(f.data.Devices, fleetEntry{fleetDevice: fleetDevice{ID: fmt.Sprint(i), Name: "测试主机", RDP: 3389}, Last: "online"})
	}
	var running, maxSeen, started atomic.Int32
	f.io.probe = func(context.Context, string, int) bool {
		started.Add(1)
		n := running.Add(1)
		defer running.Add(-1)
		for peak := maxSeen.Load(); n > peak && !maxSeen.CompareAndSwap(peak, n); peak = maxSeen.Load() {
		}
		time.Sleep(3 * time.Millisecond)
		return true
	}
	before, _ := f.snapshot(false)
	f.checkAll(t.Context(), f.data.Devices)
	after, _ := f.snapshot(false)
	if maxSeen.Load() > 4 || started.Load() != 12 || bytes.Equal(before, after) {
		t.Fatal("unexpected poll count or stale snapshot", maxSeen.Load(), started.Load())
	}
	device := f.data.Devices[0]
	ready, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.io.probe = func(context.Context, string, int) bool { close(ready); <-resume; return true }
	go func() { defer close(done); f.poll(t.Context(), device) }()
	<-ready
	f.poll(t.Context(), device) // suppress simultaneous manual refresh
	if err := f.edit(device.fleetDevice, "", false, true); err != nil {
		t.Fatal(err)
	}
	close(resume)
	<-done
	if _, ok := f.health[device.ID]; ok {
		t.Fatal("poll resurrected a removed device")
	}
}

func TestFleetPairedMachine(t *testing.T) {
	f := fleetFixture(t)
	grant, code, err := fleetNewReceiver(fleetGrant{Bind: "100.72.0.2", Hub: "100.72.0.3", Scenes: []string{"ws"}})
	if err != nil {
		t.Fatal(err)
	}
	f.data.Receiver = grant
	raw, err := base64.RawURLEncoding.DecodeString(code)
	var pair fleetPair
	if err != nil || json.Unmarshal(raw, &pair) != nil {
		t.Fatal("pair encoding")
	}
	hub := fleetFixture(t)
	if err := hub.edit(fleetDevice{IP: "100.72.0.5", Name: "电脑"}, code, false, false); err == nil {
		t.Fatal("wrong peer IP")
	}
	if err := hub.edit(fleetDevice{IP: grant.Bind, Name: "电脑"}, code, false, false); err != nil {
		t.Fatal(err)
	}
	ui := fleetCall(hub, "GET", "", "", hub.server.operator).Body.String()
	if strings.Contains(ui, pair.Token) || strings.Contains(ui, "certificate") {
		t.Fatal("pairing credentials leaked")
	}
	device := hub.data.Devices[0]
	tr, err := fleetTransportFor(device)
	if err != nil || tr.Proxy != nil || tr.TLSClientConfig.InsecureSkipVerify || tr.TLSClientConfig.MinVersion != tls.VersionTLS13 {
		t.Fatal("unsafe transport", err)
	}
	testReq := func(from, token string, cmd fleetRequest) (fleetReply, int) {
		raw, _ := json.Marshal(cmd)
		req := httptest.NewRequest("POST", "https://"+grant.Bind+":9797/device", bytes.NewReader(raw))
		req.RemoteAddr = from + ":60000"
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.servePeer(w, req)
		var reply fleetReply
		json.Unmarshal(w.Body.Bytes(), &reply)
		return reply, w.Code
	}
	cmd := fleetRequest{fleetCommand: fleetCommand{ID: device.ID, Action: "shutdown"}}
	if _, status := testReq(grant.Hub, pair.Token, cmd); status != 400 {
		t.Fatal("power not enabled")
	}
	grant.Power = true
	if _, status := testReq("100.72.0.4", pair.Token, cmd); status != 403 {
		t.Fatal("unauthorized address")
	}
	if _, status := testReq(grant.Hub, "bad", cmd); status != 403 {
		t.Fatal("unauthorized token")
	}
	var n atomic.Int32
	f.io.power = func(action string) error {
		if action != "shutdown" {
			t.Error("wrong operation")
		}
		n.Add(1)
		return nil
	}
	hub.io.remote = func(ctx context.Context, e fleetEntry, r fleetRequest) (fleetReply, error) {
		result, code := testReq(grant.Hub, e.Pair.Token, r)
		if code != 200 {
			return result, errors.New(result.Message)
		}
		return result, nil
	}
	stage, err := hub.command(t.Context(), cmd, "local")
	if err != nil || stage.Ticket == "" || n.Load() != 0 {
		t.Fatal("missing challenge", err)
	}
	cmd.Ticket = stage.Ticket
	if _, err := hub.command(t.Context(), cmd, "local"); err == nil || n.Load() != 0 {
		t.Fatal("missing confirmation accepted")
	}
	cmd.Ticket = ""
	stage, err = hub.command(t.Context(), cmd, "local")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Ticket = stage.Ticket
	cmd.Confirm = device.Name
	peer := hub.tickets[cmd.Ticket].Peer
	bad := cmd
	bad.Action = "restart"
	if _, err := hub.command(t.Context(), bad, "local"); err == nil {
		t.Fatal("action substitution")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { hub.command(t.Context(), cmd, "local") })
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatal("duplicate command", n.Load())
	}
	cmd.Ticket = peer
	if _, status := testReq(grant.Hub, pair.Token, cmd); status == 200 || n.Load() != 1 {
		t.Fatal("peer replay")
	}
	cmd.Ticket = ""
	stage, err = hub.command(t.Context(), cmd, "local")
	if err != nil {
		t.Fatal(err)
	}
	expired := hub.tickets[stage.Ticket]
	expired.Deadline = time.Now().Add(-time.Minute)
	hub.tickets[stage.Ticket] = expired
	cmd.Ticket = stage.Ticket
	if _, err := hub.command(t.Context(), cmd, "local"); err == nil || n.Load() != 1 {
		t.Fatal("expired challenge")
	}
}

func TestFleetAllowlistAndCancellation(t *testing.T) {
	f := fleetFixture(t)
	grant := &fleetReceiver{fleetGrant: fleetGrant{Power: true, Scenes: []string{"a"}}}
	f.data.Receiver = grant
	f.server.config = Config{Services: []Service{{Port: 8080}}, Workspaces: []Workspace{{ID: "a", Name: "A", Steps: []Step{{Port: 8080}}}}}
	f.io.probe = func(_ context.Context, addr string, port int) bool { return addr == "127.0.0.1" && port == 8080 }
	command := func(c fleetCommand) error {
		req := fleetRequest{fleetCommand: c}
		issue, err := f.handlePeer(t.Context(), grant, req)
		if err != nil {
			return err
		}
		req.Ticket = issue.Ticket
		_, err = f.handlePeer(t.Context(), grant, req)
		return err
	}
	for _, bad := range []fleetCommand{{Action: "run", Scene: "b"}, {Action: "shell"}, {Action: "restart", Scene: "a"}, {Action: "schedule", Minutes: -1}} {
		if command(bad) == nil {
			t.Fatal("unexpected command accepted", bad)
		}
	}
	if err := command(fleetCommand{Action: "run", Scene: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := command(fleetCommand{Action: "schedule", Minutes: 10}); err != nil {
		t.Fatal(err)
	}
	when := f.pending
	body, _ := f.snapshot(false)
	if !bytes.Contains(body, []byte(fmt.Sprintf(`"pending":%d`, when))) {
		t.Fatal("timer not visible")
	}
	if when <= time.Now().Unix() {
		t.Fatal("no timer")
	}
	if err := command(fleetCommand{Action: "cancel"}); err != nil {
		t.Fatal(err)
	}
	f.timerElapsed(grant, when)
	if f.pending != 0 || f.timer != nil {
		t.Fatal("timer still armed")
	}
	body, _ = f.snapshot(false)
	if bytes.Contains(body, []byte("pending")) {
		t.Fatal("canceled timer still visible")
	}
	count := 0
	f.io.power = func(action string) error {
		if action != "shutdown" {
			t.Fatal(action)
		}
		count++
		return nil
	}
	if err := command(fleetCommand{Action: "schedule", Minutes: 30}); err != nil {
		t.Fatal(err)
	}
	f.timerElapsed(grant, f.pending)
	if count != 1 || f.pending != 0 {
		t.Fatal("mocked power timer did not fire exactly once")
	}
	f.data.Receiver = nil
	if _, err := f.handlePeer(t.Context(), grant, fleetRequest{fleetCommand: fleetCommand{Action: "lock"}}); err == nil {
		t.Fatal("revocation ignored")
	}
}

func BenchmarkFleetPolling(b *testing.B) {
	f := fleetFixture(b)
	f.io.probe = func(context.Context, string, int) bool { time.Sleep(2 * time.Millisecond); return true }
	for i := range 12 {
		f.data.Devices = append(f.data.Devices, fleetEntry{fleetDevice: fleetDevice{ID: fmt.Sprint(i), RDP: 3389, Dev: 3000}, Last: "online"})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		f.checkAll(b.Context(), f.data.Devices)
	}
}

func BenchmarkFleetDashboard(b *testing.B) {
	f := fleetFixture(b)
	for i := range fleetLimit {
		f.data.Devices = append(f.data.Devices, fleetEntry{fleetDevice: fleetDevice{ID: fmt.Sprint(i), Name: "示例电脑", IP: "192.168.1.2", RDP: 3389, Dev: 3000}})
	}
	for range 120 {
		f.data.Events = append(f.data.Events, Event{Time: time.Now(), Text: "设备可达 · 示例电脑"})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		fleetCall(f, "GET", "", "", f.server.operator)
	}
}
