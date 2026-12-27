//go:build linux

package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	updateLive   = "/opt/orbit/orbit"
	updateConfig = "/var/lib/orbit/services.json"
	updateJob    = updateConfig + ".update-request"
	updateWorker = "/opt/orbit/update-worker"
)

func updateOwner(st os.FileInfo) bool {
	info, ok := st.Sys().(*syscall.Stat_t)
	return ok && info.Uid == 0 && st.Mode()&0022 == 0
}

func updatePlatform(s *Server, l releaseLayout) error {
	if runtime.GOARCH != "arm64" || l.live != updateLive || s.file != updateConfig || s.port != 9780 {
		return errors.New("Linux 自更新仅适用于标准 LubanCat ARM64 systemd 部署")
	}
	if err := trustedPath(updateWorker, false); err != nil {
		return errors.New("请先由管理员安装本地更新助手")
	}
	if _, err := systemUpdate(3*time.Second, "is-active", "--quiet", "orbit-update.path"); err != nil {
		return errors.New("更新监听服务 orbit-update.path 未启动")
	}
	return nil
}

func startUpdateWorker(_ *Server, _ releaseLayout, r updateRequest, _ string) error {
	return storePrivate(updateJob, r)
}

func systemUpdate(d time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
	data, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(data)), err
}

// Fixed regular file directly below the service state directory, never a
// user-supplied path. Never follow symlinks or block on a FIFO as root.
func readUpdateJob() (r updateRequest, err error) {
	defer syscall.Unlink(updateJob)
	f, err := os.OpenFile(updateJob, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return r, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 2048 || st.Mode()&0077 != 0 {
		return r, errors.New("无效的更新请求文件")
	}
	owner, err := os.Stat(filepath.Dir(updateConfig))
	if err != nil || owner.Sys().(*syscall.Stat_t).Uid != st.Sys().(*syscall.Stat_t).Uid {
		return r, errors.New("请求文件用户不匹配")
	}
	decoder := json.NewDecoder(io.LimitReader(f, 2049))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&r) != nil || decoder.Decode(new(any)) != io.EOF {
		return r, errors.New("请求格式错误")
	}
	return r, nil
}

func orbitPID() string {
	pid, _ := systemUpdate(2*time.Second, "show", "-p", "MainPID", "--value", "orbit.service")
	if pid == "0" {
		return ""
	}
	return pid
}

func systemRelease() error {
	req, err := readUpdateJob()
	if err != nil {
		return err
	}
	for _, p := range []string{"/opt", "/opt/orbit", "/opt/orbit/updates"} {
		if err = trustedPath(p, true); err != nil {
			return err
		}
	}
	if runtime.GOARCH != "arm64" || orbitPID() != strconv.Itoa(req.PID) {
		return errors.New("原实例已改变")
	}
	l := releaseLayout{updateLive, "/opt/orbit/updates", releaseArtifact()}
	first := true
	driver := releaseDriver{
		stop: func() error {
			if first && orbitPID() != strconv.Itoa(req.PID) {
				return errors.New("原实例已退出")
			}
			first = false
			if out, e := systemUpdate(66*time.Second, "stop", "orbit.service"); e != nil {
				return fmt.Errorf("停止服务失败：%s", out)
			}
			return nil
		},
		start: func() error {
			if out, e := systemUpdate(15*time.Second, "start", "orbit.service"); e != nil {
				return fmt.Errorf("启动服务失败：%s", out)
			}
			pid := orbitPID()
			return awaitOrbit(9780, func() bool { return pid != "" && orbitPID() == pid })
		},
	}
	return l.runWorker(req, driver)
}

func handleUpdateWorker() bool {
	if len(os.Args) != 2 || os.Args[1] != "--orbit-release-worker" {
		return false
	}
	self, err := os.Executable()
	if err != nil || self != updateWorker || os.Geteuid() != 0 {
		return true
	}
	if err = systemRelease(); err != nil {
		log.Print(err)
	}
	return true
}
