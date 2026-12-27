package orbit

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"slices"
	"time"
)

const fleetAgentPort = "9797"

func fleetCert(raw []byte, addr string) (*x509.Certificate, error) {
	cert, err := x509.ParseCertificate(raw)
	if err != nil || !fleetTailIP(addr) || cert.VerifyHostname(addr) != nil || cert.IsCA {
		return nil, errors.New("配对证书与设备地址不符，请重新配对")
	}
	return cert, nil
}

func validateFleetPair(ip string, p *fleetPair) error {
	if len(p.Token) < 26 || len(p.Token) > 64 {
		return errors.New("无效配对码")
	}
	_, err := fleetCert(p.Certificate, ip)
	return err
}

// The Windows endpoint has one trusted controller, one fixed port, and its
// own certificate. Pairing transfers only the public cert and a random token.
func fleetNewReceiver(grant fleetGrant) (*fleetReceiver, string, error) {
	key, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), NotBefore: time.Now().Add(-5 * time.Minute),
		NotAfter: time.Now().AddDate(2, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP(grant.Bind)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key, priv)
	if err != nil {
		return nil, "", err
	}
	pair := fleetPair{Token: rand.Text(), Certificate: der}
	raw, err := json.Marshal(pair)
	if err != nil {
		return nil, "", err
	}
	return &fleetReceiver{grant, fleetDigest(pair.Token), der, priv.Seed()}, base64.RawURLEncoding.EncodeToString(raw), nil
}

func fleetTransportFor(d fleetEntry) (*http.Transport, error) {
	cert, err := fleetCert(d.Pair.Certificate, d.IP)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &http.Transport{
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots},
		TLSHandshakeTimeout:    2 * time.Second,
		MaxResponseHeaderBytes: 8192,
		DialContext:            (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		DisableKeepAlives:      true,
	}, nil
}

func fleetRemote(ctx context.Context, d fleetEntry, a fleetRequest) (fleetReply, error) {
	var reply fleetReply
	transport, err := fleetTransportFor(d)
	if err != nil {
		return reply, err
	}
	timeout := 5 * time.Second
	if a.Action == "run" && a.Ticket != "" {
		timeout = 95 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := json.Marshal(a)
	if err != nil {
		return reply, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+net.JoinHostPort(d.IP, fleetAgentPort)+"/device", bytes.NewReader(raw))
	if err != nil {
		return reply, err
	}
	req.Header.Set("Authorization", "Bearer "+d.Pair.Token)
	req.Header.Set("Content-Type", "application/json")
	// No system proxy and no redirects, even to another host in this tailnet.
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return reply, errors.New("未能确认设备响应，请核对连接和配对状态，勿重复提交")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return reply, errors.New("设备拒绝访问，请检查配对和授权")
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(&reply); err != nil {
		return reply, errors.New("设备的响应无效")
	}
	if resp.StatusCode != http.StatusOK {
		if reply.Message == "" {
			reply.Message = "设备未执行此请求"
		}
		return reply, errors.New(reply.Message)
	}
	return reply, nil
}

func (f *fleetManager) issueLocked(cmd fleetCommand, origin, peer string) (fleetReply, error) {
	now := time.Now()
	for id, t := range f.tickets {
		if !t.Deadline.After(now) {
			delete(f.tickets, id)
		}
	}
	if len(f.tickets) >= 64 {
		return fleetReply{}, errors.New("待确认请求过多，请稍后再试")
	}
	token := rand.Text()
	f.tickets[token] = fleetTicket{cmd, origin, peer, now.Add(time.Minute)}
	return fleetReply{Ticket: token}, nil
}

func (f *fleetManager) consumeLocked(a fleetRequest, origin string) (string, error) {
	t, ok := f.tickets[a.Ticket]
	if !ok || t.Cmd != a.fleetCommand || t.Origin != origin || !t.Deadline.After(time.Now()) {
		return "", errors.New("确认已失效，请重新操作")
	}
	delete(f.tickets, a.Ticket)
	return t.Peer, nil
}

func fleetValidAction(c fleetCommand) bool {
	if c.Action == "run" {
		return c.Scene != "" && c.Minutes == 0
	}
	if c.Scene != "" {
		return false
	}
	if c.Action == "schedule" {
		return slices.Contains([]int{10, 30, 60, 120}, c.Minutes)
	}
	return c.Minutes == 0 && slices.Contains([]string{"wake", "lock", "sleep", "shutdown", "restart", "cancel"}, c.Action)
}

func (f *fleetManager) command(ctx context.Context, a fleetRequest, origin string) (fleetReply, error) {
	var empty fleetReply
	f.mu.Lock()
	i := f.findLocked(a.ID)
	if i < 0 || !fleetValidAction(a.fleetCommand) {
		f.mu.Unlock()
		return empty, errFleetStale
	}
	d := f.data.Devices[i]
	if a.Action != "wake" && d.Pair == nil {
		f.mu.Unlock()
		return empty, errors.New("请先配对电脑")
	}
	if a.Ticket == "" {
		f.mu.Unlock()
		var peer string
		if a.Action != "wake" {
			reply, err := f.io.remote(ctx, d, a)
			if err != nil {
				return empty, err
			}
			if reply.Ticket == "" {
				return empty, errors.New("未收到设备确认请求")
			}
			peer = reply.Ticket
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.findLocked(a.ID) < 0 {
			return empty, errFleetStale
		}
		return f.issueLocked(a.fleetCommand, origin, peer)
	}
	peer, err := f.consumeLocked(a, origin)
	f.mu.Unlock()
	if err != nil {
		return empty, err
	}
	if a.Action == "wake" {
		if err := f.wake(a.ID, time.Now(), false); err != nil {
			return empty, err
		}
		return fleetReply{Message: "唤醒包已发出，等待设备响应"}, nil
	}
	if a.Confirm != d.Name {
		return empty, errors.New("请再次确认设备名称")
	}
	a.Confirm = ""
	a.Ticket = peer
	reply, err := f.io.remote(ctx, d, a)
	f.mu.Lock()
	defer f.mu.Unlock()
	message := "设备已接受请求"
	if err != nil {
		message = "未确认操作结果"
	}
	if err == nil && (a.Action == "schedule" || a.Action == "cancel") {
		if health, ok := f.health[d.ID]; ok && health.Info != nil {
			info := *health.Info
			info.Pending = reply.Pending
			health.Info = &info
			f.health[d.ID] = health
		}
	}
	f.commitLocked(f.data, message+" · "+d.Name+" · "+fleetActionLabel(a.Action))
	select {
	case f.changed <- struct{}{}:
	default:
	}
	return fleetReply{Message: reply.Message}, err
}

func fleetActionLabel(action string) string {
	return map[string]string{"lock": "锁屏", "restart": "重启", "shutdown": "关机", "cancel": "取消定时关机", "schedule": "定时关机", "sleep": "睡眠", "run": "启动场景"}[action]
}

func (f *fleetManager) servePeer(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	receiver := f.data.Receiver
	f.mu.Unlock()
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	if receiver == nil || r.TLS == nil || peer != receiver.Hub || r.Host != net.JoinHostPort(receiver.Bind, fleetAgentPort) || r.Header.Get("Origin") != "" || r.URL.Path != "/device" || r.Method != "POST" || !fleetAuth(r, receiver.Digest) {
		http.Error(w, "无权访问", http.StatusForbidden)
		return
	}
	var a fleetRequest
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if fleetDecode(w, r, &a) != nil {
		http.Error(w, "请求无效", 400)
		return
	}
	reply, err := f.handlePeer(r.Context(), receiver, a)
	if err != nil {
		reply = fleetReply{Message: err.Error()}
		w.WriteHeader(http.StatusBadRequest)
	}
	json.NewEncoder(w).Encode(reply)
}

func (f *fleetManager) handlePeer(ctx context.Context, grant *fleetReceiver, a fleetRequest) (fleetReply, error) {
	var empty fleetReply
	cfg := f.server.currentConfig()
	f.mu.Lock()
	if grant == nil || grant != f.data.Receiver || f.closed {
		f.mu.Unlock()
		return empty, errFleetStale
	}
	if a.Action == "" {
		info := &fleetInfo{Power: grant.Power, Pending: f.pending}
		f.mu.Unlock()
		info.Metrics = metrics()
		for _, w := range cfg.Workspaces {
			if slices.Contains(grant.Scenes, w.ID) {
				info.Scenes = append(info.Scenes, fleetScene{w.ID, w.Name})
			}
		}
		return fleetReply{Info: info}, nil
	}
	if !fleetValidAction(a.fleetCommand) || a.Action == "wake" ||
		(a.Action == "run" && !slices.Contains(grant.Scenes, a.Scene)) ||
		(a.Action != "run" && !grant.Power) {
		f.mu.Unlock()
		return empty, errors.New("电脑未授权此操作")
	}
	if a.Ticket == "" {
		defer f.mu.Unlock()
		return f.issueLocked(a.fleetCommand, "peer:"+grant.Digest, "")
	}
	if _, err := f.consumeLocked(a, "peer:"+grant.Digest); err != nil {
		f.mu.Unlock()
		return empty, err
	}
	if f.busy {
		f.mu.Unlock()
		return empty, errors.New("电脑正在处理上一个请求")
	}
	if a.Action == "schedule" || a.Action == "cancel" {
		defer f.mu.Unlock()
		if a.Action == "cancel" {
			if f.timer == nil {
				return empty, errors.New("没有待取消的定时关机")
			}
			f.cancelTimerLocked()
			f.commitLocked(f.data, "取消定时关机")
			return fleetReply{Message: "已取消定时关机"}, nil
		}
		if f.timer != nil {
			return empty, errors.New("请先取消已有的定时关机")
		}
		delay := time.Duration(a.Minutes) * time.Minute
		msg := fmt.Sprintf("将在 %d 分钟后关机", a.Minutes)
		if err := f.commitLocked(f.data, msg); err != nil {
			return empty, err
		}
		f.pending = time.Now().Add(delay).Unix()
		deadline := f.pending
		f.timer = time.AfterFunc(delay, func() { f.timerElapsed(grant, deadline) })
		return fleetReply{Message: msg, Pending: deadline}, nil
	}
	if f.timer != nil && a.Action != "lock" {
		f.mu.Unlock()
		return empty, errors.New("请先取消定时关机")
	}
	msg := "已提交" + fleetActionLabel(a.Action) + "请求"
	if err := f.commitLocked(f.data, msg); err != nil {
		f.mu.Unlock()
		return empty, err
	}
	f.busy = true
	f.mu.Unlock()
	var err error
	if a.Action == "run" {
		err = f.runScene(ctx, grant, a.Scene)
		if err == nil {
			msg = "场景服务均已就绪"
		}
	} else {
		err = f.io.power(a.Action)
		if err != nil {
			err = errors.New("系统未接受操作，请检查登录状态及权限")
		}
	}
	f.mu.Lock()
	f.busy = false
	if err != nil {
		f.commitLocked(f.data, "未完成 · "+fleetActionLabel(a.Action))
	}
	f.mu.Unlock()
	return fleetReply{Message: msg}, err
}

func (f *fleetManager) cancelTimerLocked() {
	if f.timer != nil {
		f.timer.Stop()
	}
	f.timer = nil
	f.pending = 0
}

func (f *fleetManager) timerElapsed(grant *fleetReceiver, deadline int64) {
	f.mu.Lock()
	if f.timer == nil || f.pending != deadline || f.data.Receiver != grant || !grant.Power {
		f.mu.Unlock()
		return
	}
	f.cancelTimerLocked()
	f.mu.Unlock()
	err := f.io.power("shutdown")
	f.mu.Lock()
	defer f.mu.Unlock()
	if err != nil {
		f.commitLocked(f.data, "系统拒绝了定时关机")
	} else {
		f.commitLocked(f.data, "已提交定时关机请求")
	}
}

// A peer supplies only an approved workspace ID. The local Orbit alone chooses
// the service, program and port. A changed or revoked scene stops the sequence.
func (f *fleetManager) runScene(ctx context.Context, grant *fleetReceiver, id string) error {
	s := f.server
	cfg := s.currentConfig()
	i := slices.IndexFunc(cfg.Workspaces, func(w Workspace) bool { return w.ID == id })
	if i < 0 {
		return errors.New("场景已修改，请在电脑上重新授权")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	for _, st := range cfg.Workspaces[i].Steps {
		j := slices.IndexFunc(cfg.Services, func(v Service) bool { return v.Port == st.Port })
		if j < 0 {
			return errFleetStale
		}
		v := cfg.Services[j]
		started := false
		deadline := time.Now().Add(30 * time.Second)
		for {
			f.mu.Lock()
			valid := grant == f.data.Receiver && !f.closed
			f.mu.Unlock()
			if !valid || !s.currentConfig().containsStep(id, v.Port) {
				return errFleetStale
			}
			if ctx.Err() != nil || time.Now().After(deadline) {
				return errors.New("等待场景服务超时")
			}
			status := "monitor"
			if v.Managed != "" {
				status = s.processes.Status(v.Port).State
			} else if v.Unit != "" {
				status = unitStates([]string{v.Unit})[v.Unit]
			}
			if (status == "running" || status == "monitor") && f.io.probe(ctx, "127.0.0.1", v.Port) {
				break
			}
			if status == "monitor" {
				return errors.New("仅监测的服务未就绪，请在电脑端先运行它")
			}
			if status == "stopped" && !started {
				if err := s.mutate(Action{Action: "start", Service: v, Port: v.Port, Workspace: Workspace{ID: id}, Privileged: true}); err != nil {
					return errors.New("启动失败，请查看电脑端操作记录")
				}
				started = true
				continue
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(750 * time.Millisecond):
			}
		}
	}
	return nil
}
