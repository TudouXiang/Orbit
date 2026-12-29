package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func nodeTailPayload(n int) []byte {
	node := func(i int) nodeIdentity {
		return nodeIdentity{ID: fmt.Sprintf("ID-%d", i), DNSName: fmt.Sprintf("pc-%03d.lab.ts.net.", i), TailscaleIPs: []string{"fd7a:1::abc", fmt.Sprintf("100.88.1.%d", i+1)}, UserID: 1, Online: i%2 == 0}
	}
	peers := map[string]nodeIdentity{}
	for i := 1; i <= n; i++ {
		peers[fmt.Sprintf("node_%d", i)] = node(i)
	}
	for _, change := range []func(*nodeIdentity){
		func(p *nodeIdentity) { p.UserID = 9 },
		func(p *nodeIdentity) { p.Tags = []string{"tag:server"} },
		func(p *nodeIdentity) { p.DNSName = "pc-300.example.com" },
		func(p *nodeIdentity) { p.DNSName = "new.elsewhere.ts.net." },
		func(p *nodeIdentity) { p.TailscaleIPs = []string{"127.0.0.1"} },
		func(p *nodeIdentity) { p.ID = "" },
	} {
		p := node(len(peers) + 1)
		change(&p)
		peers[p.DNSName] = p
	}
	raw, _ := json.Marshal(map[string]any{"BackendState": "Running", "Self": node(0), "Peer": peers})
	return raw
}

func TestFleetNodeDiscoveryAndBoundaries(t *testing.T) {
	f := fleetFixture(t)
	count := 0
	f.tail = func(args ...string) ([]byte, error) {
		if !slices.Equal(args, []string{"status", "--json"}) {
			t.Errorf("unexpected request %q", args)
		}
		count++
		return nodeTailPayload(2), nil
	}
	key := f.server.operator
	if w := fleetCall(f, "GET", "/nodes", "", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := fleetCall(f, "POST", "/node", "{}", key); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, m := range []string{"GET", "POST"} {
		w := httptest.NewRecorder()
		f.route(w, httptest.NewRequest(m, "/api/fleet/nodes", nil), "mobile:test")
		if w.Code == 200 {
			t.Fatal("restricted portal allowed node control")
		}
	}
	if count != 0 {
		t.Fatal("unauthorized discovery")
	}
	var inv fleetInventory
	for _, path := range []string{"/nodes", "/nodes", "/nodes?fresh=1"} {
		w := fleetCall(f, "GET", path, "", key)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &inv) != nil || len(inv.Peers) != 2 || inv.Peers[0].Online || !inv.Peers[1].Online || inv.Peers[0].DNS != "pc-001.lab.ts.net" || inv.Self.IP != "100.88.1.1" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if count != 2 {
		t.Fatalf("inventory ran %d times", count)
	}
	for _, bad := range []string{
		`{"id":"local","action":"status","url":"https://127.0.0.1"}`,
		`{"id":"local","action":"status","port":22}`,
		`{"id":"local","action":"power"}`,
		`{"id":"local","action":"start","port":33}`,
		`{"id":"http://127.0.0.1/","action":"status"}`,
	} {
		if w := fleetCall(f, "POST", "/nodes", bad, key); w.Code != 400 {
			t.Fatal(w.Code, bad)
		}
	}
	for _, id := range []string{inv.Peers[0].ID, fleetDigest("missing")} {
		if w := fleetCall(f, "POST", "/nodes", `{"id":"`+id+`","action":"status"}`, key); w.Code != 409 {
			t.Fatal(w.Code, id)
		}
	}
	for i := 0; i < cap(f.nodes.requests); i++ {
		f.nodes.requests <- struct{}{}
	}
	if w := fleetCall(f, "POST", "/nodes", `{"id":"`+inv.Peers[1].ID+`","action":"status"}`, key); w.Code != 429 {
		t.Fatal(w.Code, "unbounded requests")
	}
	if f.nodes.transport != nil {
		t.Fatal("unsolicited network request")
	}
	if _, err := discoverFleetNodes(func(...string) ([]byte, error) { return []byte(`{"BackendState":"Stopped"}`), nil }); err == nil {
		t.Fatal("stopped Tailscale")
	}
}

func nodeFixture(t testing.TB) *fleetManager {
	f := fleetFixture(t)
	f.tail = func(...string) ([]byte, error) { return nodeTailPayload(2), nil }
	cfg := Config{Services: []Service{
		{Name: "editor", Port: 8080, Managed: "hidden-program", Path: "/hidden-path"},
		{Name: "unit", Port: 8081, Unit: "hidden-unit"},
		{Name: "unbound", Port: 8082},
		{Name: "guarded", Port: 8083, Unit: "locked"},
		{Name: "paseo", Port: 8084, Unit: localPaseo},
		{Name: "disabled", Port: 8085, Managed: "disabled-plugin"},
	}, Events: []Event{{Text: "hidden-event"}}}
	f.server.config = cfg
	raw, _ := json.Marshal(map[string]any{
		"config": cfg, "host": "pc", "collectedAt": time.Now(), "metrics": Metrics{CPU: 13, Memory: 58, OS: "Linux"},
		"states":    map[string]string{"hidden-unit": "running", "locked": "stopped", localPaseo: "running"},
		"ports":     []Listener{{Port: 8082, Process: "hidden-process"}},
		"unitLocks": map[string]string{"locked": "permission"},
		"processes": map[int]ProcessStatus{8080: {State: "stopped", Error: "hidden-error"}, 8085: {State: "stopped", Template: true}},
	})
	_, err := f.server.states.get(t.Context(), false, time.Hour, func() ([]byte, error) { return raw, nil })
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFleetNodeReportAndConfirmation(t *testing.T) {
	f := nodeFixture(t)
	ctx := t.Context()
	res, err := f.localNode(ctx, fleetNodeRequest{ID: "local", Action: "status"})
	if err != nil || res.Report == nil || res.Report.Metrics.Memory != 58 {
		t.Fatal(res, err)
	}
	list := res.Report.Services
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), "hidden-") || len(list) != 6 || list[2].State != "running" {
		t.Fatal(string(raw))
	}
	for i, actions := range [][]string{{"start"}, {"stop", "restart"}, nil, nil, nil, nil} {
		if !slices.Equal(list[i].Actions, actions) {
			t.Fatalf("row %d actions %s", i, list[i].Actions)
		}
	}
	cmd := fleetNodeRequest{ID: "local", Action: "start", Port: 8080, Revision: list[0].Revision}
	challenge, err := f.localNode(ctx, cmd)
	if err != nil || challenge.Ticket == "" || challenge.OK {
		t.Fatal(challenge, err)
	}
	cmd.Ticket = challenge.Ticket
	changed := cmd
	changed.ID = fleetDigest("other node")
	if _, err = f.localNode(ctx, changed); err == nil {
		t.Fatal("changed node")
	}
	changed = cmd
	changed.Port = 8081
	if _, err = f.localNode(ctx, changed); !errors.Is(err, errNodeChanged) {
		t.Fatal("changed port")
	}
	f.server.config.Services[0].Managed = "new"
	if _, err = f.localNode(ctx, cmd); !errors.Is(err, errNodeChanged) {
		t.Fatal("stale revision")
	}
	f.server.config.Services[0].Managed = "hidden-program"
	// A missing program forces the normal mutation path to fail without any OS action.
	if _, err = f.localNode(ctx, cmd); err == nil || !strings.Contains(err.Error(), "操作未完成") {
		t.Fatal(err)
	}
	if _, err = f.localNode(ctx, cmd); err == nil || !strings.Contains(err.Error(), "确认已失效") {
		t.Fatal("ticket reused", err)
	}
}

func TestFleetNodeReceiver(t *testing.T) {
	f := nodeFixture(t)
	inv, err := f.nodeInventory(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		owner, serve bool
		id, host     string
		want         int
	}{
		{true, true, inv.Self.ID, inv.Self.DNS, 200},
		{true, false, inv.Self.ID, inv.Self.DNS, 403},
		{false, true, inv.Self.ID, inv.Self.DNS, 403},
		{true, true, inv.Peers[0].ID, inv.Self.DNS, 403},
		{true, true, inv.Self.ID, inv.Peers[0].DNS, 403},
	} {
		r := httptest.NewRequest("POST", "/api/fleet/node", strings.NewReader(`{"action":"status","id":"`+test.id+`"}`))
		r.Host = test.host + ":9780"
		ctx := context.WithValue(r.Context(), ownerKey{}, test.owner)
		ctx = context.WithValue(ctx, servePeerKey{}, func() bool { return test.serve })
		w := httptest.NewRecorder()
		f.server.fleetAPI(w, r.WithContext(ctx))
		if w.Code != test.want {
			t.Fatal(w.Code, test, w.Body.String())
		}
	}
}

type nodeTrip func(*http.Request) (*http.Response, error)

func (t nodeTrip) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func TestFleetNodePinnedTransport(t *testing.T) {
	f := nodeFixture(t)
	inv, err := f.nodeInventory(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	peer := inv.Peers[1]
	tr := f.nodes.link(peer).(*http.Transport)
	defer f.nodes.close()
	if tr.Proxy != nil || f.nodes.link(peer) != tr {
		t.Fatal("connection pool")
	}
	if _, err := tr.DialContext(t.Context(), "tcp4", "127.0.0.1:80"); !errors.Is(err, errNodeAccess) {
		t.Fatal(err)
	}
	cmd := fleetNodeRequest{ID: peer.ID, Action: "status"}
	for _, status := range []int{200, 302, 401, 403, 404} {
		calls := 0
		out, err := contactFleetNode(t.Context(), peer, cmd, nodeTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "POST" || r.URL.String() != "https://pc-002.lab.ts.net:9780/api/fleet/node" || r.Header.Get("Origin") != "https://pc-002.lab.ts.net:9780" || r.Header.Get("X-Orbit") != "1" || len(r.Header) != 3 {
				t.Fatal(r)
			}
			w := httptest.NewRecorder()
			w.Header().Set("X-Orbit-Owner", "1")
			w.Header().Set("Location", "http://127.0.0.1")
			w.WriteHeader(status)
			io.WriteString(w, `{"id":"`+peer.ID+`","report":{"host":"fixture","collectedAt":"2026-01-01T00:00:00Z"},"ticket":"unexpected"}`)
			return w.Result(), nil
		}))
		if calls != 1 || (status == 200) != (err == nil) || out.Ticket != "" || status == 200 && (out.Report == nil || out.Report.Host != "fixture") {
			t.Fatal(status, calls, out, err)
		}
	}
}

// Run a client request through the actual owner-only Orbit handler. Only
// Tailscale's authenticated HTTPS hop is replaced by an in-memory adapter.
func TestFleetNodeOwnerRoundTrip(t *testing.T) {
	f := nodeFixture(t)
	inv, err := f.nodeInventory(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	peer := inv.Self
	saved := f.server.file
	f.server.file = filepath.Join(fixtureDir(t), "node.json")
	t.Cleanup(func() { f.server.file = saved })
	const login = "fixture@example.org"
	if err := storePrivate(f.server.file+".owner", tailAccess{Host: peer.DNS + ":9780", Account: accountID(login)}); err != nil {
		t.Fatal(err)
	}
	h := f.server.handler()
	hello := login
	bridge := nodeTrip(func(req *http.Request) (*http.Response, error) {
		r := httptest.NewRequest(req.Method, req.URL.RequestURI(), req.Body)
		r.Host = req.Host
		r.RemoteAddr = "127.0.0.1:10250"
		r.Header = req.Header.Clone()
		r.Header.Set("X-Forwarded-Host", r.Host)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Tailscale-User-Login", hello)
		ctx := context.WithValue(req.Context(), servePeerKey{}, func() bool { return true })
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r.WithContext(ctx))
		return w.Result(), nil
	})
	get := fleetNodeRequest{ID: peer.ID, Action: "status"}
	result, err := contactFleetNode(t.Context(), peer, get, bridge)
	if err != nil || result.Report == nil || result.Report.Host != "pc" {
		t.Fatal(err, result)
	}
	row := result.Report.Services[0]
	challenge, err := contactFleetNode(t.Context(), peer, fleetNodeRequest{ID: peer.ID, Action: "start", Port: row.Port, Revision: row.Revision}, bridge)
	if err != nil || challenge.Ticket == "" {
		t.Fatal(err, challenge)
	}
	hello = "different@example.org"
	if _, err = contactFleetNode(t.Context(), peer, get, bridge); err == nil {
		t.Fatal("different account reached inventory")
	}
	hello = login
	f.server.password = "example"
	if _, err = contactFleetNode(t.Context(), peer, get, bridge); err == nil || !strings.Contains(err.Error(), "密码") {
		t.Fatal("panel password bypass", err)
	}
}

func BenchmarkFleetNodeDiscovery(b *testing.B) {
	payload := nodeTailPayload(100)
	f := fleetFixture(b)
	f.tail = func(...string) ([]byte, error) { return payload, nil }
	ctx := b.Context()
	b.Run("uncached", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := discoverFleetNodes(f.tail); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("cached", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := f.nodeInventory(ctx, false); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestFleetPeerIdentityBoundary(t *testing.T) {
	self := nodeIdentity{ID: "self", UserID: 42, Tags: []string{"tag:device"}}
	for _, tc := range []struct {
		name, relation string
		peer           nodeIdentity
	}{
		{"owner", "other", nodeIdentity{ID: "a", UserID: 42}},
		{"shared", "shared", nodeIdentity{ID: "b", UserID: 42, ShareeNode: true}},
		{"expired-tagged", "expired", nodeIdentity{ID: "b", Tags: []string{"tag:server"}, Expired: true}},
		{"tagged", "tagged", nodeIdentity{ID: "b", UserID: 42, Tags: []string{"tag:server"}}},
		{"other", "other", nodeIdentity{ID: "b", UserID: 12}},
		{"unknown-user", "other", nodeIdentity{ID: "b"}},
		{"self", "other", nodeIdentity{ID: "self", UserID: 42}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := peerRelation(self, tc.peer); got != tc.relation {
				t.Fatal(got, tc.relation)
			}
		})
	}
	for _, tc := range []struct {
		name string
		peer nodeIdentity
		want int
	}{
		{"owner", nodeIdentity{ID: "a", UserID: 42}, 1},
		{"shared", nodeIdentity{ID: "a", UserID: 42, ShareeNode: true}, 0},
		{"expired", nodeIdentity{ID: "a", UserID: 42, Expired: true}, 0},
		{"tagged", nodeIdentity{ID: "a", UserID: 42, Tags: []string{"tag:server"}}, 0},
		{"other", nodeIdentity{ID: "a", UserID: 12}, 0},
		{"missing", nodeIdentity{ID: "", UserID: 42}, 0},
	} {
		t.Run("discovery-"+tc.name, func(t *testing.T) {
			selfjson, _ := json.Marshal(map[string]any{"BackendState": "Running", "Self": map[string]any{"ID": "self", "UserID": 42, "DNSName": "self.lab.ts.net.", "Online": true, "TailscaleIPs": []string{"100.88.1.1"}}, "Peer": map[string]any{tc.name: map[string]any{"ID": tc.peer.ID, "UserID": tc.peer.UserID, "ShareeNode": tc.peer.ShareeNode, "Expired": tc.peer.Expired, "Tags": tc.peer.Tags, "DNSName": "pc-001.lab.ts.net.", "Online": true, "TailscaleIPs": []string{"100.88.1.2"}}}})
			v, err := discoverFleetNodes(func(...string) ([]byte, error) { return selfjson, nil })
			if err != nil || len(v.Peers) != tc.want {
				t.Fatal(err, len(v.Peers), tc.want)
			}
		})
	}
}

func TestPeerPathKind(t *testing.T) {
	cases := []struct {
		name                        string
		online, active              bool
		cur, peerRelay, relay, want string
	}{
		{"inactive", true, false, "192.168.1.1:41641", "", "hkg", "none"},
		{"offline", false, true, "192.168.1.1:41641", "", "hkg", "none"},
		{"lan", true, true, "192.168.1.1:41641", "", "hkg", "lan"},
		{"lan-v6", true, true, "[fe80::1]:41641", "", "hkg", "lan"},
		{"private-v6", true, true, "[fd7a:115c:a1e0::2]:41641", "", "hkg", "lan"},
		{"mapped-private-v4", true, true, "[::ffff:192.168.1.1]:41641", "", "hkg", "lan"},
		{"direct", true, true, "203.0.113.42:41641", "", "sin", "direct"},
		{"peer-relay", true, true, "", "192.168.1.2:41641", "sin", "peer-relay"},
		{"derp", true, true, "", "", "hkg", "derp"},
		{"derp-no-region", true, true, "", "", "", "active"},
		{"bad", true, true, "not address", "", "", "direct"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := pathKind(tc.online, tc.active, tc.cur, tc.peerRelay, tc.relay, privateEndpoint); got != tc.want {
				t.Fatal(got, tc.want)
			}
		})
	}
}
