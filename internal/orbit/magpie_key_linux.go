package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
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

// The Linux bridge must never receive the contents of the root-owned file.
func magpieWebKey() (string, error) {
	return "", errors.New("此主机仅支持更新 Magpie WebKey")
}

func setMagpieWebKey(key string) error {
	if !validMagpieKey(key) {
		return errors.New("Magpie WebKey 需为 16–4096 位字母、数字或 -._~")
	}
	_, err := magpieLinuxRequest(key)
	magpieSnapshot.Lock()
	magpieSnapshot.until = time.Time{}
	magpieSnapshot.Unlock()
	return err
}
