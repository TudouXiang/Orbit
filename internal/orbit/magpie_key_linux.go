package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"sync"
	"time"
)

const magpieHelper = "/usr/local/sbin/orbit-magpie-key"

// The helper is installed only on hosts with a managed Magpie service.
// Keep routine dashboard refreshes free of subprocesses.
func magpieAvailable() bool {
	info, err := os.Lstat(magpieHelper)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0001 != 0 && info.Mode().Perm()&0022 == 0
}

type magpieStatus struct {
	Configured bool
	Ready      bool
	OK         bool
	Error      string
}

func magpieLinuxRequest(key string) (magpieStatus, error) {
	var reply magpieStatus
	if !magpieAvailable() {
		return reply, errors.New("未安装 Magpie WebKey 管理助手")
	}
	payload := map[string]string{"action": "status"}
	timeout := 5 * time.Second
	if key != "" {
		payload = map[string]string{"action": "set", "key": key}
		// Allow time for both restart and recovery with the prior settings.
		timeout = 45 * time.Second
	}
	input, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "--", magpieHelper)
	cmd.Stdin = bytes.NewReader(append(input, '\n'))
	output, err := cmd.Output()
	if json.Unmarshal(output, &reply) == nil {
		switch reply.Error {
		case "restored":
			return magpieStatus{}, errors.New("Magpie 重启失败，已恢复旧 WebKey 和服务")
		case "manual":
			return magpieStatus{}, errors.New("Magpie 更新失败，未能确认恢复，请检查配置和服务")
		case "":
			if err == nil && reply.OK {
				return reply, nil
			}
		}
	}
	return magpieStatus{}, errors.New("无法管理 Magpie WebKey，请检查服务配置和管理助手权限")
}

// Both settings fields come from one privileged status request. Cache only
// the two booleans, never the key or command output.
var magpieSnapshot struct {
	sync.Mutex
	until             time.Time
	configured, ready bool
}

func magpieLinuxState() (bool, bool) {
	magpieSnapshot.Lock()
	defer magpieSnapshot.Unlock()
	if time.Now().After(magpieSnapshot.until) {
		status, err := magpieLinuxRequest("")
		magpieSnapshot.configured, magpieSnapshot.ready = err == nil && status.Configured, err == nil && status.Ready
		magpieSnapshot.until = time.Now().Add(500 * time.Millisecond)
	}
	return magpieSnapshot.configured, magpieSnapshot.ready
}

func magpieConfigured() bool { configured, _ := magpieLinuxState(); return configured }

func magpieWebTargetReady() bool { _, ready := magpieLinuxState(); return ready }

// Keep this private, short-lived cache separate from the settings status.
// A whole page of parallel requests shares one helper invocation. Rotating
// the key invalidates it before and after the systemd update.
type magpieCredential struct {
	sync.Mutex
	key   string
	until time.Time
}

var magpieProxyCredential magpieCredential
var errMagpieProxy = errors.New("无法验证 Magpie 本机入口")

func (c *magpieCredential) get(fetch func() (string, error)) (string, error) {
	c.Lock()
	defer c.Unlock()
	if time.Now().After(c.until) {
		c.key = ""
		if k, err := fetch(); err == nil && validMagpieKey(k) {
			c.key = k
			c.until = time.Now().Add(5 * time.Second)
		} else {
			c.until = time.Now().Add(300 * time.Millisecond)
		}
	}
	if c.key == "" {
		return "", errMagpieProxy
	}
	return c.key, nil
}

func readMagpieCredential() (string, error) {
	if !magpieAvailable() {
		return "", errMagpieProxy
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "--", magpieHelper, "--gateway").Output()
	if err != nil {
		return "", errMagpieProxy
	}
	return string(bytes.TrimSuffix(out, []byte{'\n'})), nil
}

// Check the accepted side of each new HTTP connection before writing any
// credential. A different local user taking port 3430 must not get a key.
func dialMagpie(ctx context.Context, _, address string) (net.Conn, error) {
	if address != "127.0.0.1:3430" {
		return nil, errMagpieProxy
	}
	account, err := user.Lookup("magpie")
	if err != nil || account.Uid == "0" {
		return nil, errMagpieProxy
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	c, err := d.DialContext(ctx, "tcp4", address)
	if err != nil {
		return nil, errMagpieProxy
	}
	// The kernel may not have assigned the accepted socket an inode yet.
	for attempt := 0; attempt < 4 && ctx.Err() == nil; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 5 * time.Millisecond)
		}
		table, err := os.Open("/proc/net/tcp")
		if err != nil {
			break
		}
		trusted := loopbackPeerUID(table, 3430, c.LocalAddr().(*net.TCPAddr).Port, account.Uid)
		table.Close()
		if trusted {
			return c, nil
		}
	}
	c.Close()
	return nil, errMagpieProxy
}

func magpieGatewayKey(m Mount, tr *http.Transport) func() (string, error) {
	if m.Remote != 3430 || m.Local != 3430 {
		return nil
	}
	tr.DialContext = dialMagpie
	return func() (string, error) {
		return magpieProxyCredential.get(readMagpieCredential)
	}
}

func setMagpieWebKey(key string) error {
	if !validMagpieKey(key) {
		return errors.New("Magpie WebKey 需为 16–4096 位字母、数字或 -._~")
	}
	magpieProxyCredential.Lock()
	defer magpieProxyCredential.Unlock()
	magpieProxyCredential.key, magpieProxyCredential.until = "", time.Time{}
	_, err := magpieLinuxRequest(key)
	magpieSnapshot.Lock()
	magpieSnapshot.until = time.Time{}
	magpieSnapshot.Unlock()
	return err
}
