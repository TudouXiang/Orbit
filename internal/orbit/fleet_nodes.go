package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// Nodes use both ends' existing owner-only HTTPS panels. They are independent
// of the paired PC and restricted mobile protocols, and never open a listener.
type fleetNodes struct {
	inventory *nodeRead
	state     *snapshot
	report    *fleetNodeReport
	mu        sync.Mutex
	active    string
	transport *http.Transport
	requests  chan struct{}
}

// pathKind distinguishes a currently active direct path from DERP. Home relay
// codes are not routing evidence when a peer is idle or has no current path.
func pathKind(online, active bool, current, peerRelay, relay string, private func(string) bool) string {
	if !online || !active {
		return "none"
	}
	if current != "" {
		host, _, err := net.SplitHostPort(current)
		if err == nil && private(host) {
			return "lan"
		}
		return "direct"
	}
	if peerRelay != "" {
		return "peer-relay"
	}
	if relay != "" {
		return "derp"
	}
	return "active"
}

func privateEndpoint(host string) bool {
	if host == "localhost" {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

type fleetNode struct {
	ID     string `json:"id"`
	DNS    string `json:"dns"`
	IP     string `json:"ip"`
	Online bool   `json:"online"`
}
type fleetInventory struct {
	Self  fleetNode   `json:"self"`
	Peers []fleetNode `json:"peers"`
}

type nodeIdentity struct {
	ID, DNSName        string
	TailscaleIPs, Tags []string
	UserID             uint64
	AltSharerUserID    uint64
	Online             bool
	ShareeNode         bool
	Expired            bool
}

var errNodeAccess = errors.New("请检查 Tailscale 连接并使用本人账号登录未标记的设备")
var errNodeChanged = errors.New("设备或服务已变化，请刷新后再试")

// peerRelation describes identity only. It never assumes that a shared,
// tagged or expired node belongs to the device owner or is remotely operable.
func peerRelation(self nodeIdentity, peer nodeIdentity) string {
	if peer.Expired {
		return "expired"
	}
	if peer.ShareeNode {
		return "shared"
	}
	if self.UserID != 0 && len(self.Tags) == 0 && len(peer.Tags) == 0 && peer.UserID == self.UserID && peer.ID != self.ID {
		return "owner"
	}
	if len(peer.Tags) > 0 {
		return "tagged"
	}
	return "other"
}

func (p nodeIdentity) node() (fleetNode, bool) {
	name := strings.ToLower(strings.TrimSuffix(p.DNSName, "."))
	if p.AltSharerUserID != 0 || p.UserID == 0 || p.ID == "" || len(p.Tags) > 0 || p.ShareeNode || p.Expired || !tailHostname.MatchString(name) || !strings.HasSuffix(name, ".ts.net") || strings.Count(name, ".") < 3 {
		return fleetNode{}, false
	}
	for _, ip := range p.TailscaleIPs {
		if fleetTailIP(ip) {
			// Reassignment of a peer name or address invalidates a pending operation.
			return fleetNode{ID: fleetDigest(p.ID + "\n" + name + "\n" + ip), DNS: name, IP: ip, Online: p.Online}, true
		}
	}
	return fleetNode{}, false
}

func discoverFleetNodes(run tailRunner) (fleetInventory, error) {
	var out fleetInventory
	if run == nil {
		return out, errNodeAccess
	}
	payload, err := run("status", "--json")
	if err != nil {
		return out, err
	}
	var status struct {
		BackendState string
		Self         nodeIdentity
		Peer         map[string]nodeIdentity
	}
	if json.Unmarshal(payload, &status) != nil || status.BackendState != "Running" || !status.Self.Online {
		return out, errNodeAccess
	}
	self, ok := status.Self.node()
	if !ok {
		return out, errNodeAccess
	}
	_, suffix, _ := strings.Cut(self.DNS, ".")
	out.Self = self
	out.Peers = make([]fleetNode, 0, len(status.Peer))
	for _, p := range status.Peer {
		if peerRelation(status.Self, p) != "owner" {
			continue
		}
		peer, ok := p.node()
		_, tail, _ := strings.Cut(peer.DNS, ".")
		if !ok || suffix != tail || self.IP == peer.IP || self.DNS == peer.DNS {
			continue
		}
		out.Peers = append(out.Peers, peer)
	}
	slices.SortFunc(out.Peers, func(a, b fleetNode) int { return strings.Compare(a.DNS, b.DNS) })
	return out, nil
}

// Keep the typed result immutable. Both list and lookup requests can share
// one command, even if the browser that first triggered it disconnects.
type nodeRead struct {
	done    chan struct{}
	expires time.Time
	list    fleetInventory
	err     error
}

func (f *fleetManager) nodeInventory(ctx context.Context, fresh bool) (fleetInventory, error) {
	n := &f.nodes
	n.mu.Lock()
	job := n.inventory
	if job == nil || (!job.expires.IsZero() && (fresh || !time.Now().Before(job.expires))) {
		job = &nodeRead{done: make(chan struct{})}
		n.inventory = job
		go func() {
			job.list, job.err = discoverFleetNodes(f.tail)
			n.mu.Lock()
			job.expires = time.Now()
			if job.err == nil {
				job.expires = job.expires.Add(12 * time.Second)
			}
			close(job.done)
			n.mu.Unlock()
		}()
	}
	n.mu.Unlock()
	select {
	case <-ctx.Done():
		return fleetInventory{}, ctx.Err()
	case <-job.done:
		return job.list, job.err
	}
}

// Keep at most the selected node's connection pool. The destination IP is
// taken from Tailscale, never from user input or a DNS resolver. HTTPS still
// verifies the original MagicDNS certificate, including when DNS is disabled.
func (n *fleetNodes) link(peer fleetNode) http.RoundTripper {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.transport != nil && n.active == peer.ID {
		return n.transport
	}
	if n.transport != nil {
		n.transport.CloseIdleConnections()
	}
	dialer := net.Dialer{Timeout: 12 * time.Second}
	n.transport = &http.Transport{
		MaxConnsPerHost: 4, MaxIdleConnsPerHost: 2, IdleConnTimeout: 45 * time.Second,
		TLSHandshakeTimeout: 12 * time.Second, MaxResponseHeaderBytes: 32 << 10,
		DialContext: func(ctx context.Context, _ string, addr string) (net.Conn, error) {
			if addr != peer.DNS+":9780" {
				return nil, errNodeAccess
			}
			return dialer.DialContext(ctx, "tcp4", net.JoinHostPort(peer.IP, "9780"))
		},
	}
	n.active = peer.ID
	return n.transport
}

func (n *fleetNodes) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.transport != nil {
		n.transport.CloseIdleConnections()
	}
}

type fleetNodeRequest struct {
	ID       string `json:"id"`
	Action   string `json:"action"`
	Port     int    `json:"port,omitempty"`
	Revision string `json:"revision,omitempty"`
	Ticket   string `json:"ticket,omitempty"`
}

func (a fleetNodeRequest) valid() bool {
	if a.ID != "local" && len(a.ID) != 43 {
		return false
	}
	switch a.Action {
	case "status":
		return a.Port == 0 && a.Revision == "" && a.Ticket == ""
	case "start", "stop", "restart":
		return validPort(a.Port) && len(a.Revision) == 43 && len(a.Ticket) <= 64
	}
	return false
}

type fleetNodeService struct {
	Name     string   `json:"name"`
	Port     int      `json:"port"`
	State    string   `json:"state"`
	Revision string   `json:"revision"`
	Actions  []string `json:"actions,omitempty"`
}
type fleetNodeReport struct {
	Metrics     Metrics            `json:"metrics"`
	Host        string             `json:"host"`
	CollectedAt time.Time          `json:"collectedAt"`
	Services    []fleetNodeService `json:"services"`
}
type fleetNodeResponse struct {
	ID     string           `json:"id"`
	Report *fleetNodeReport `json:"report,omitempty"`
	Ticket string           `json:"ticket,omitempty"`
	OK     bool             `json:"ok,omitempty"`
}

// Project only what belongs in the device view, never secrets, logs, saved
// commands, service paths, account bindings or Tailscale configuration.
func fleetNodeProjection(raw []byte) (*fleetNodeReport, error) {
	var state struct {
		Config            struct{ Services []Service }
		Host              string
		CollectedAt       time.Time
		Metrics           Metrics
		Processes         map[int]ProcessStatus
		States, UnitLocks map[string]string
		Ports             []struct{ Port int }
		Warning           string
	}
	if json.Unmarshal(raw, &state) != nil || state.CollectedAt.IsZero() {
		return nil, errors.New("无法读取服务状态")
	}
	report := &fleetNodeReport{Metrics: state.Metrics, Host: state.Host, CollectedAt: state.CollectedAt, Services: make([]fleetNodeService, 0, len(state.Config.Services))}
	listeners := make(map[int]bool, len(state.Ports))
	for _, v := range state.Ports {
		listeners[v.Port] = true
	}
	for _, v := range state.Config.Services {
		row := fleetNodeService{Name: v.Name, Port: v.Port, Revision: nodeServiceRevision(v)}
		switch {
		case v.Managed != "":
			row.State = state.Processes[v.Port].State
		case v.Unit != "":
			row.State = state.States[v.Unit]
		case listeners[v.Port]:
			row.State = "running"
		case state.Warning == "":
			row.State = "stopped"
		}
		if row.State == "" {
			row.State = "unknown"
		}
		if (v.Unit != "" || v.Managed != "") && state.UnitLocks[v.Unit] == "" {
			switch row.State {
			case "stopped":
				if process := state.Processes[v.Port]; !process.Template || process.ToolID != "" {
					row.Actions = []string{"start"}
				}
			case "running":
				if v.Unit != localPaseo && !strings.EqualFold(v.Unit, "clash_verge_service") {
					row.Actions = []string{"stop"}
					if process := state.Processes[v.Port]; !process.Template || process.ToolID != "" {
						row.Actions = append(row.Actions, "restart")
					}
				}
			}
		}
		report.Services = append(report.Services, row)
	}
	return report, nil
}

// The ordinary Orbit state cache already coalesces OS probes. Reuse its
// snapshot identity as the lifetime of each immutable reduced report.
func (n *fleetNodes) project(snap *snapshot) (*fleetNodeReport, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.state == snap {
		return n.report, nil
	}
	report, err := fleetNodeProjection(snap.raw)
	if err == nil {
		n.state, n.report = snap, report
	}
	return report, err
}

func nodeServiceRevision(v Service) string {
	raw, _ := json.Marshal(v)
	return fleetDigest(string(raw))
}

// Only a port and a revision are accepted. Resolve the real service again on
// its host and let the ordinary mutation path check ownership and privileges.
func (f *fleetManager) localNode(ctx context.Context, a fleetNodeRequest) (fleetNodeResponse, error) {
	result := fleetNodeResponse{ID: a.ID}
	if !a.valid() {
		return result, errNodeChanged
	}
	s := f.server
	snap, err := s.states.get(ctx, false, 2*time.Second, s.stateJSON)
	if err != nil {
		return result, errors.New("读取目标服务状态失败")
	}
	report, err := f.nodes.project(snap)
	if err != nil {
		return result, err
	}
	if a.Action == "status" {
		result.Report = report
		return result, nil
	}
	if !slices.ContainsFunc(report.Services, func(v fleetNodeService) bool {
		return v.Port == a.Port && v.Revision == a.Revision && slices.Contains(v.Actions, a.Action)
	}) {
		return result, errNodeChanged
	}
	cfg := s.currentConfig()
	idx := slices.IndexFunc(cfg.Services, func(v Service) bool { return v.Port == a.Port && nodeServiceRevision(v) == a.Revision })
	if idx < 0 {
		return result, errNodeChanged
	}
	cmd := fleetCommand{ID: a.ID, Action: a.Action, Scene: a.Revision}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return result, errFleetStale
	}
	if a.Ticket == "" {
		reply, err := f.issueLocked(cmd, "node", "")
		f.mu.Unlock()
		result.Ticket = reply.Ticket
		return result, err
	}
	_, err = f.consumeLocked(fleetRequest{fleetCommand: cmd, Ticket: a.Ticket}, "node")
	f.mu.Unlock()
	if err != nil {
		return result, err
	}
	if ctx.Err() != nil {
		return result, errNodeChanged
	}
	if err := s.mutate(Action{Action: a.Action, Port: a.Port, Service: cfg.Services[idx], Privileged: true}); err != nil {
		return result, errors.New("服务操作未完成，请在目标 Orbit 核对运行状态和权限")
	}
	result.OK = true
	return result, nil
}

func contactFleetNode(ctx context.Context, peer fleetNode, a fleetNodeRequest, tr http.RoundTripper) (fleetNodeResponse, error) {
	var out fleetNodeResponse
	if !a.valid() || a.ID != peer.ID {
		return out, errNodeChanged
	}
	origin := "https://" + peer.DNS + ":9780"
	body, _ := json.Marshal(a)
	timeout := 25 * time.Second
	if a.Ticket != "" {
		timeout = 95 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/api/fleet/node", bytes.NewReader(body))
	if err != nil {
		return out, errNodeAccess
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Orbit", "1")
	// Never follow a redirect or forward browser credentials.
	res, err := tr.RoundTrip(req)
	if err != nil {
		return out, errors.New("未收到响应，请核对对方 9780 入口与连接，刷新确认执行状态")
	}
	defer res.Body.Close()
	if res.StatusCode == 401 {
		return out, errors.New("该节点已开启面板密码，请直接打开目标 Orbit 登录")
	}
	if res.StatusCode == 403 {
		return out, errors.New("目标节点拒绝访问，请检查本人账号与 Serve 配置")
	}
	if res.StatusCode == 404 || res.StatusCode == 405 {
		return out, errors.New("请先升级对方的 Orbit 并核对 9780 入口")
	}
	if res.StatusCode != 200 || res.Header.Get("X-Orbit-Owner") != "1" {
		return out, errors.New("未确认操作，请刷新后检查目标设备")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &out) != nil || out.ID != peer.ID {
		return fleetNodeResponse{}, errNodeChanged
	}
	switch {
	case a.Action == "status" && out.Report != nil && !out.Report.CollectedAt.IsZero():
		return fleetNodeResponse{ID: a.ID, Report: out.Report}, nil
	case a.Action != "status" && a.Ticket == "" && len(out.Ticket) > 0 && len(out.Ticket) <= 64:
		return fleetNodeResponse{ID: a.ID, Ticket: out.Ticket}, nil
	case a.Ticket != "" && out.OK:
		return fleetNodeResponse{ID: a.ID, OK: true}, nil
	}
	return fleetNodeResponse{}, errNodeChanged
}

func (f *fleetManager) nodeAPI(w http.ResponseWriter, r *http.Request) {
	receiving := r.URL.Path == "/api/fleet/node"
	if (receiving && !tailOwner(r)) || (tailOwner(r) && !viaServe(r)) {
		http.Error(w, "仅限本机或同账号 Tailscale 管理入口", 403)
		return
	}
	if !receiving && r.Method == "GET" {
		inventory, err := f.nodeInventory(r.Context(), r.URL.Query().Get("fresh") == "1")
		orbitReply(w, inventory, err)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "不支持此操作", 405)
		return
	}
	var a fleetNodeRequest
	if fleetDecode(w, r, &a) != nil || !a.valid() {
		http.Error(w, "请检查设备请求", 400)
		return
	}
	ctx := r.Context()
	if !receiving && a.ID == "local" {
		reply, err := f.localNode(ctx, a)
		orbitReply(w, reply, err)
		return
	}
	inventory, err := f.nodeInventory(ctx, a.Ticket != "")
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	if receiving {
		if a.ID != inventory.Self.ID || r.Host != inventory.Self.DNS+":9780" {
			http.Error(w, "设备已变化", 403)
			return
		}
		reply, err := f.localNode(ctx, a)
		orbitReply(w, reply, err)
		return
	}
	for _, peer := range inventory.Peers {
		if peer.ID != a.ID {
			continue
		}
		if !peer.Online {
			http.Error(w, "设备离线，可检查唤醒配置", 409)
			return
		}
		// Cap outstanding requests even across rapid device switches and tabs.
		select {
		case f.nodes.requests <- struct{}{}:
			defer func() { <-f.nodes.requests }()
		default:
			http.Error(w, "其他设备请求正在处理，请稍后再试", 429)
			return
		}
		reply, err := contactFleetNode(ctx, peer, a, f.nodes.link(peer))
		orbitReply(w, reply, err)
		return
	}
	http.Error(w, "未找到本人设备，请刷新列表", 409)
}
