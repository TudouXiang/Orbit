package orbit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Only this sidecar contains peer credentials. Public responses use fleetView.
type fleetData struct {
	Devices  []fleetEntry   `json:"devices,omitempty"`
	Events   []Event        `json:"events,omitempty"`
	Mobile   *fleetMobile   `json:"mobile,omitempty"`
	Receiver *fleetReceiver `json:"receiver,omitempty"`
}

type fleetDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IP        string `json:"ip"`
	MAC       string `json:"mac,omitempty"`
	Broadcast string `json:"broadcast,omitempty"`
	RDP       int    `json:"rdp,omitempty"`
	Dev       int    `json:"dev,omitempty"`
	At        string `json:"at,omitempty"`
	Days      []int  `json:"days,omitempty"`
}

type fleetEntry struct {
	fleetDevice
	Pair  *fleetPair `json:"pair,omitempty"`
	Fired string     `json:"fired,omitempty"`
	Last  string     `json:"last,omitempty"`
}

type fleetHealth struct {
	Checked int64      `json:"checked,omitempty"`
	State   string     `json:"state,omitempty"`
	RDPOpen bool       `json:"rdpOpen"`
	DevOpen bool       `json:"devOpen"`
	Info    *fleetInfo `json:"info,omitempty"`
}

type fleetRow struct {
	fleetDevice
	fleetHealth
	Paired  bool `json:"paired"`
	CanWake bool `json:"canWake"`
}

type fleetView struct {
	Devices  []fleetRow   `json:"devices"`
	Events   []Event      `json:"events"`
	Zone     string       `json:"zone"`
	Warning  string       `json:"warning,omitempty"`
	Receiver *fleetGrant  `json:"receiver,omitempty"`
	Mobile   *fleetPortal `json:"mobile,omitempty"`
	PortalID string       `json:"portalID,omitempty"`
	Revoked  bool         `json:"revoked,omitempty"`
	Pending  int64        `json:"pending,omitempty"`
}

type fleetPair struct {
	Token       string `json:"token"`
	Certificate []byte `json:"certificate"`
}

type fleetPortal struct {
	Host  string `json:"host"`
	Login string `json:"login"`
}

type fleetMobile struct {
	fleetPortal
	Digest  string `json:"digest"`
	Owned   bool   `json:"owned,omitempty"`
	Revoked bool   `json:"revoked,omitempty"`
}

type fleetGrant struct {
	Bind   string   `json:"bind"`
	Hub    string   `json:"hub"`
	Power  bool     `json:"power"`
	Scenes []string `json:"scenes"`
}

type fleetReceiver struct {
	fleetGrant
	Digest      string `json:"digest"`
	Certificate []byte `json:"certificate"`
	Private     []byte `json:"private"`
}

type fleetInfo struct {
	Metrics Metrics      `json:"metrics"`
	Power   bool         `json:"power"`
	Scenes  []fleetScene `json:"scenes,omitempty"`
	Pending int64        `json:"pending,omitempty"`
}

type fleetScene struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type fleetCommand struct {
	ID      string `json:"id,omitempty"`
	Action  string `json:"action,omitempty"`
	Scene   string `json:"scene,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
}

type fleetRequest struct {
	fleetCommand
	Ticket  string `json:"ticket,omitempty"`
	Confirm string `json:"confirm,omitempty"`
}

type fleetReply struct {
	Info    *fleetInfo `json:"info,omitempty"`
	Ticket  string     `json:"ticket,omitempty"`
	Message string     `json:"message,omitempty"`
	Pending int64      `json:"pending,omitempty"`
}

type fleetTicket struct {
	Cmd      fleetCommand
	Origin   string
	Peer     string
	Deadline time.Time
}

type fleetTransport struct {
	probe  func(context.Context, string, int) bool
	wake   func(string, []byte) error
	remote func(context.Context, fleetEntry, fleetRequest) (fleetReply, error)
	power  func(string) error
}

var errFleetStale = errors.New("设备配置已变更，请刷新后重试")

const fleetLimit = 24

func fleetTailIP(addr string) bool {
	ip, err := netip.ParseAddr(addr)
	return err == nil && netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && addr != "100.100.100.100"
}

func (d *fleetDevice) validate() error {
	d.Name = strings.TrimSpace(d.Name)
	addr, err := netip.ParseAddr(d.IP)
	if err != nil || !addr.Is4() || (!fleetTailIP(d.IP) && (!addr.IsPrivate() || addr.As4()[3] == 255 || addr.As4()[3] == 0)) {
		return errors.New("请填写设备的局域网或 Tailscale IPv4 地址")
	}
	if d.Name == "" || len(d.Name) > 96 || strings.IndexFunc(d.Name, unicode.IsControl) >= 0 {
		return errors.New("请填写不超过 32 个汉字的设备名称")
	}
	if d.MAC != "" {
		mac, err := net.ParseMAC(d.MAC)
		if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
			return errors.New("请填写网卡的 6 字节单播 MAC 地址")
		}
		d.MAC = strings.ToUpper(mac.String())
		if d.Broadcast == "" {
			d.Broadcast = "255.255.255.255"
		}
		b, err := netip.ParseAddr(d.Broadcast)
		if err != nil || !b.Is4() || d.Broadcast != "255.255.255.255" && (!b.IsPrivate() || b.As4()[3] != 255) {
			return errors.New("广播地址须为 255.255.255.255 或以 .255 结尾的内网广播地址")
		}
	} else if d.Broadcast != "" || d.At != "" {
		return errors.New("定时唤醒需要网卡 MAC 地址")
	}
	if d.RDP != 0 && !validPort(d.RDP) || d.Dev != 0 && !validPort(d.Dev) || d.Dev != 0 && d.Dev == d.RDP {
		return errors.New("请填入 1 至 65535 之间的不同端口")
	}
	if d.At != "" {
		t, err := time.Parse("15:04", d.At)
		if err != nil || t.Format("15:04") != d.At || len(d.Days) == 0 || len(d.Days) > 7 {
			return errors.New("请选择唤醒时间和重复日期")
		}
		seen := map[int]bool{}
		for _, v := range d.Days {
			if v < 0 || v > 6 || seen[v] {
				return errors.New("请重新选择重复日期")
			}
			seen[v] = true
		}
	} else {
		d.Days = nil
	}
	return nil
}

func (d fleetEntry) validate() error {
	if err := d.fleetDevice.validate(); err != nil {
		return err
	}
	if d.MAC == "" && d.Dev == 0 && d.RDP == 0 && d.Pair == nil {
		return errors.New("至少填写一项唤醒、端口检测或配对配置")
	}
	if d.Pair != nil {
		return validateFleetPair(d.IP, d.Pair)
	}
	return nil
}

func (f *fleetManager) findLocked(id string) int {
	return slices.IndexFunc(f.data.Devices, func(d fleetEntry) bool { return d.ID == id })
}

// Only return a public projection; the mobile endpoint never sees the pairing
// settings, adapter identifiers or the receiver's local policy.
func (f *fleetManager) snapshot(mobile bool) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Use distinct caches: the phone view never includes local settings.
	index := 0
	if mobile {
		index = 1
	}
	if _, offset := time.Now().Zone(); f.cacheZone != offset {
		f.snapshots = [2][]byte{}
		f.cacheZone = offset
	}
	if body := f.snapshots[index]; body != nil {
		return body, nil
	}
	body, err := json.Marshal(f.viewLocked(mobile))
	if err == nil {
		f.snapshots[index] = body
	}
	return body, err
}

func (f *fleetManager) viewLocked(mobile bool) fleetView {
	view := fleetView{Zone: time.Now().Format("MST -07:00"), Devices: make([]fleetRow, 0, len(f.data.Devices)), Events: f.data.Events}
	for _, d := range f.data.Devices {
		row := fleetRow{d.fleetDevice, f.health[d.ID], d.Pair != nil, d.MAC != ""}
		if mobile {
			row.Broadcast = ""
			row.MAC = ""
		}
		view.Devices = append(view.Devices, row)
	}
	if !mobile {
		if m := f.data.Mobile; m != nil {
			view.Mobile = &m.fleetPortal
			view.PortalID, view.Revoked = m.revision(), m.Revoked
		}
		if a := f.data.Receiver; a != nil {
			view.Receiver = &a.fleetGrant
		}
		view.Warning = f.warning
		view.Pending = f.pending
	}
	return view
}

// Data is immutable while published. Save first so an I/O failure cannot arm
// a new schedule, expose a listener, or silently consume a successful edit.
func (f *fleetManager) commitLocked(data fleetData, message string) error {
	f.snapshots = [2][]byte{}
	if message != "" {
		data.Events = append([]Event{{Time: time.Now(), Text: message}}, data.Events[:min(len(data.Events), 119)]...)
	}
	file, err := os.CreateTemp(filepath.Dir(f.file), ".orbit-fleet-*")
	if err == nil {
		defer os.Remove(file.Name())
		err = json.NewEncoder(file).Encode(data)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(file.Name(), f.file)
		}
	}
	if err != nil {
		f.warning = "设备记录无法写入，请检查配置目录"
		return errors.New(f.warning)
	}
	f.data = data
	return nil
}

func (f *fleetManager) edit(d fleetDevice, pairing string, unpair, remove bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	data := f.data
	data.Devices = slices.Clone(data.Devices)
	i := f.findLocked(d.ID)
	if i < 0 && (d.ID != "" || remove) {
		return errFleetStale
	}
	if remove {
		name := data.Devices[i].Name
		data.Devices = slices.Delete(data.Devices, i, i+1)
		if err := f.commitLocked(data, "移除设备 · "+name); err != nil {
			return err
		}
		delete(f.health, d.ID)
		delete(f.woken, d.ID)
		return nil
	}
	if i < 0 && len(data.Devices) >= fleetLimit {
		return errors.New("最多管理 24 台已知设备")
	}
	if err := d.validate(); err != nil {
		return err
	}
	for k, v := range data.Devices {
		if k != i && (v.IP == d.IP || v.Name == d.Name) {
			return errors.New("设备名称或地址已存在")
		}
	}
	oldID := d.ID
	d.ID = rand.Text()
	entry := fleetEntry{fleetDevice: d}
	if i >= 0 && !unpair {
		entry.Pair = data.Devices[i].Pair
	}
	if pairing != "" {
		raw, err := base64.RawURLEncoding.DecodeString(pairing)
		var p fleetPair
		if err != nil || json.Unmarshal(raw, &p) != nil {
			return errors.New("请粘贴完整的 Windows 配对码")
		}
		cert, err := fleetCert(p.Certificate, d.IP)
		if err != nil {
			return err
		}
		if cert.NotBefore.After(time.Now()) || cert.NotAfter.Before(time.Now()) {
			return errors.New("请检查两台设备的时间或生成新的配对码")
		}
		entry.Pair = &p
	}
	if err := entry.validate(); err != nil {
		return err
	}
	now := time.Now()
	if d.At != "" && d.At <= now.Format("15:04") {
		entry.Fired = now.Format(time.DateOnly)
	}
	if i < 0 {
		data.Devices = append(data.Devices, entry)
	} else {
		data.Devices[i] = entry
	}
	if err := f.commitLocked(data, "保存设备 · "+d.Name); err != nil {
		return err
	}
	delete(f.health, oldID)
	delete(f.woken, oldID)
	select {
	case f.changed <- struct{}{}:
	default:
	}
	return nil
}

func fleetDecode(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("请检查请求内容")
	}
	return nil
}

func fleetDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func fleetAuth(r *http.Request, digest string) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && len(token) >= 26 && len(r.Header.Values("Authorization")) == 1 && subtle.ConstantTimeCompare([]byte(fleetDigest(token)), []byte(digest)) == 1
}

func fleetPacket(mac string) []byte {
	b, err := net.ParseMAC(mac)
	if err != nil || len(b) != 6 {
		return nil
	}
	packet := make([]byte, 102)
	for i := range 6 {
		packet[i] = 255
	}
	for i := range 16 {
		copy(packet[6+6*i:], b)
	}
	return packet
}

func fleetSend(broadcast string, packet []byte) error {
	conn, err := net.DialTimeout("udp4", net.JoinHostPort(broadcast, "9"), time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err = conn.Write(packet)
	return err
}

func fleetProbe(ctx context.Context, addr string, port int) bool {
	if port == 0 {
		return false
	}
	d := net.Dialer{Timeout: 800 * time.Millisecond}
	conn, err := d.DialContext(ctx, "tcp4", fmt.Sprintf("%s:%d", addr, port))
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// The scheduler and manual actions share the same gate. Persist the date
// before the datagram, including across restarts and a repeated DST hour.
func (f *fleetManager) wake(id string, now time.Time, schedule bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.findLocked(id)
	if i < 0 {
		return errFleetStale
	}
	d := f.data.Devices[i]
	date := now.Format(time.DateOnly)
	if d.MAC == "" {
		return errors.New("请先设置网卡 MAC 地址")
	}
	if schedule {
		if d.At != now.Format("15:04") || d.Fired >= date || !slices.Contains(d.Days, int(now.Weekday())) {
			return nil
		}
		data := f.data
		data.Devices = slices.Clone(data.Devices)
		data.Devices[i].Fired = date
		if err := f.commitLocked(data, ""); err != nil {
			return err
		}
	}
	if now.Sub(f.woken[id]) < 10*time.Second {
		return errors.New("刚刚已发送，请稍候再试")
	}
	f.woken[id] = now
	msg := "发送唤醒包 · " + d.Name
	if schedule {
		msg = "定时唤醒 · " + d.Name
	}
	if err := f.io.wake(d.Broadcast, fleetPacket(d.MAC)); err != nil {
		f.commitLocked(f.data, "唤醒包发送失败 · "+d.Name)
		return errors.New("广播发送失败，请检查网络接口")
	}
	return f.commitLocked(f.data, msg)
}

func (f *fleetManager) poll(ctx context.Context, d fleetEntry) {
	if d.Dev == 0 && d.RDP == 0 && d.Pair == nil {
		return
	}
	f.mu.Lock()
	if f.checking[d.ID] || f.findLocked(d.ID) < 0 {
		f.mu.Unlock()
		return
	}
	f.checking[d.ID] = true
	f.mu.Unlock()
	// The same limit applies to background and manual checks. Poll only the
	// two explicitly configured ports on each device.
	select {
	case f.slots <- struct{}{}:
		defer func() { <-f.slots }()
	case <-ctx.Done():
		f.mu.Lock()
		delete(f.checking, d.ID)
		f.mu.Unlock()
		return
	}
	f.mu.Lock()
	if f.findLocked(d.ID) < 0 {
		delete(f.checking, d.ID)
		f.mu.Unlock()
		return
	}
	f.mu.Unlock()
	var health fleetHealth
	if d.RDP != 0 {
		health.RDPOpen = f.io.probe(ctx, d.IP, d.RDP)
	}
	if d.Dev != 0 {
		health.DevOpen = f.io.probe(ctx, d.IP, d.Dev)
	}
	if d.Pair != nil {
		result, err := f.io.remote(ctx, d, fleetRequest{})
		if err == nil {
			health.Info = result.Info
		}
	}
	health.Checked = time.Now().Unix()
	health.State = "unreachable"
	if health.Info != nil || health.RDPOpen || health.DevOpen {
		health.State = "online"
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.checking, d.ID)
	i := f.findLocked(d.ID)
	if i < 0 || ctx.Err() != nil {
		return
	}
	f.health[d.ID] = health
	f.snapshots = [2][]byte{}
	if f.data.Devices[i].Last == health.State {
		return
	}
	data := f.data
	data.Devices = slices.Clone(data.Devices)
	data.Devices[i].Last = health.State
	status := "端口未响应"
	if health.State == "online" {
		status = "设备可达"
	}
	f.commitLocked(data, status+" · "+d.Name)
}

func (f *fleetManager) checkAll(ctx context.Context, devices []fleetEntry) {
	var workers sync.WaitGroup
	n := min(len(devices), cap(f.slots))
	for i := range n {
		workers.Go(func() {
			for j := i; j < len(devices) && ctx.Err() == nil; j += n {
				f.poll(ctx, devices[j])
			}
		})
	}
	workers.Wait()
}

func (f *fleetManager) loop(ctx context.Context) {
	var next time.Time
	nextRestore := time.Now().Add(time.Minute)
	var pending sync.WaitGroup
	defer pending.Wait()
	running := make(chan struct{}, 1)
	for {
		f.mu.Lock()
		devices := f.data.Devices
		hasReceiver := f.data.Receiver != nil
		f.mu.Unlock()
		if len(devices) == 0 && !hasReceiver {
			// No timer or polling when the feature is not in use.
			select {
			case <-ctx.Done():
				return
			case <-f.changed:
				next = time.Time{}
				continue
			}
		}
		now := time.Now()
		if hasReceiver && !now.Before(nextRestore) {
			nextRestore = now.Add(time.Minute)
			f.restore()
		}
		for _, d := range devices {
			if d.At != "" && d.At == now.Format("15:04") {
				f.wake(d.ID, now, true)
			}
		}
		if len(devices) > 0 && !now.Before(next) {
			select {
			case running <- struct{}{}:
				next = now.Add(30 * time.Second)
				pending.Go(func() { defer func() { <-running }(); f.checkAll(ctx, devices) })
			default:
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		case <-f.changed:
			next = time.Time{}
		}
	}
}
