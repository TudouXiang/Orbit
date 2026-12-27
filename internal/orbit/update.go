package orbit

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

type updateCommand struct {
	Op      string `json:"op"`
	SHA     string `json:"sha256"`
	Confirm bool   `json:"confirm"`
}

type updateRequest struct {
	updateCommand
	ID  string
	PID int
	At  int64
}

func (a updateCommand) valid() bool {
	_, err := hex.DecodeString(a.SHA)
	return a.Confirm && (a.Op == "install" || a.Op == "rollback") && len(a.SHA) == 64 && err == nil
}

type updateReceipt struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message"`
	At      int64  `json:"at"`
}

func (l releaseLayout) last() (v updateReceipt) {
	path := filepath.Join(l.root, "result.json")
	if trustedPath(l.root, true) == nil && trustedPath(path, false) == nil {
		_ = readPrivate(path, &v)
	}
	return
}

func (l releaseLayout) receipt(id, status, message string) error {
	path := filepath.Join(l.root, "result.json")
	if err := storePrivate(path, updateReceipt{id, status, message, time.Now().Unix()}); err != nil {
		return err
	}
	// Linux uses a root-owned worker. Publish no paths, user data or secrets.
	return os.Chmod(path, 0644)
}

func (l releaseLayout) runWorker(r updateRequest, driver releaseDriver) error {
	if !r.valid() || (len(r.ID) < 20 || len(r.ID) > 128) || r.PID < 1 || r.At > time.Now().Unix()+5 || time.Now().Unix()-r.At > 60 {
		return errors.New("版本操作无效或已超时")
	}
	if err := trustedPath(l.root, true); err != nil {
		return err
	}
	if err := l.receipt(r.ID, "pending", "正在切换版本并检查启动状态"); err != nil {
		return err
	}
	err := l.apply(r.updateCommand, driver)
	switch {
	case err == nil:
		return l.receipt(r.ID, "done", "版本已切换，启动检查通过")
	case errors.Is(err, restoredRelease):
		_ = l.receipt(r.ID, "restored", err.Error())
	default:
		_ = l.receipt(r.ID, "failed", "切换失败，请检查更新助手日志和更新目录中的备份")
	}
	return err
}

type updateStatus struct {
	Version  string        `json:"version"`
	Platform string        `json:"platform"`
	Artifact string        `json:"artifact"`
	Folder   string        `json:"folder"`
	Problem  string        `json:"problem,omitempty"`
	Install  string        `json:"install,omitempty"`
	Rollback string        `json:"rollback,omitempty"`
	Check    string        `json:"check,omitempty"`
	Previous string        `json:"previous,omitempty"`
	Last     updateReceipt `json:"last"`
}

func (s *Server) updateAPI(w http.ResponseWriter, r *http.Request) {
	if !s.operatorOnly(w, r) {
		return
	}
	l, err := localRelease()
	if err != nil {
		orbitReply(w, nil, err)
		return
	}
	if r.Method == "GET" {
		last := l.last()
		if r.URL.Query().Get("status") == "1" {
			orbitReply(w, last, nil)
			return
		}
		v := updateStatus{Version: buildVersion, Platform: runtime.GOOS + "/" + runtime.GOARCH, Artifact: l.artifact, Folder: filepath.Join(l.root, "incoming"), Last: last}
		if err = updatePlatform(s, l); err != nil {
			v.Problem = err.Error()
		}
		if s.updatePending.Load() || last.Status == "pending" && time.Since(time.Unix(last.At, 0)) < 2*time.Minute {
			v.Problem = "正在切换版本，请稍后查看结果"
		}
		if v.Problem == "" {
			current := ""
			check := func(op string) (string, string) {
				sha, e := l.inspect(op)
				if os.IsNotExist(e) {
					return "", ""
				}
				if e != nil {
					return "", e.Error()
				}
				if current == "" {
					current, e = digestRelease(l.live, io.Discard)
					if e != nil {
						return "", e.Error()
					}
				}
				if sha == current {
					return "", "与当前版本相同"
				}
				return sha, ""
			}
			v.Install, v.Check = check("install")
			v.Rollback, v.Previous = check("rollback")
		}
		orbitReply(w, v, nil)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "仅支持 GET 和 POST", 405)
		return
	}
	var cmd updateCommand
	if !orbitBody(w, r, &cmd) {
		return
	}
	if !cmd.valid() {
		http.Error(w, "请选择版本并确认校验值", 400)
		return
	}
	req := updateRequest{cmd, rand.Text(), os.Getpid(), time.Now().Unix()}
	if err = s.queueRelease(l, req); err != nil {
		orbitReply(w, nil, err)
		return
	}
	orbitReply(w, map[string]string{"id": req.ID}, nil)
	_ = http.NewResponseController(w).Flush()
	if runtime.GOOS == "windows" {
		s.updateStop()
	}
}

func (s *Server) queueRelease(l releaseLayout, r updateRequest) (err error) {
	if s.updateStop == nil {
		return errors.New("此实例没有配置更新助手")
	}
	if !s.updatePending.CompareAndSwap(false, true) {
		return errors.New("另一个升级任务正在运行")
	}
	defer func() {
		if err != nil {
			s.updatePending.Store(false)
		}
	}()
	if err = updatePlatform(s, l); err != nil {
		return err
	}
	if a := l.last(); a.Status == "pending" && time.Since(time.Unix(a.At, 0)) < 2*time.Minute {
		return errors.New("上一次切换还未完成")
	}
	hash, err := l.inspect(r.Op)
	if err != nil {
		return err
	}
	if hash != r.SHA {
		return errors.New("更新包已改变，请刷新后重新确认")
	}
	current, err := digestRelease(l.live, io.Discard)
	if err != nil {
		return err
	}
	if hash == current {
		return errors.New("已经是当前版本")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	skipped, err := s.pauseForRelease()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			s.resumeAfterRelease()
		}
	}()
	if err = storePrivate(s.file+".update-paused", pausedForUpdate{r.ID, skipped}); err != nil {
		return err
	}
	if err = startUpdateWorker(s, l, r, current); err != nil {
		return err
	}
	// A Linux watcher can be disabled or fail before stopping the service.
	// Release the short-lived start lock on that instance after the hand-off.
	if runtime.GOOS == "linux" {
		time.AfterFunc(75*time.Second, func() {
			s.writeMu.Lock()
			defer s.writeMu.Unlock()
			if s.updatePending.Load() {
				s.resumeAfterRelease()
				s.updatePending.Store(false)
			}
		})
	}
	return nil
}

type pausedForUpdate struct {
	ID   string
	Skip map[string]bool
}

// Never terminate a manually started program for a dashboard update. Only the
// installed templates with an existing startup policy can come back by design.
func (s *Server) pauseForRelease() (map[string]bool, error) {
	cfg := s.currentConfig()
	m := &s.processes
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return nil, errors.New("托管服务正在关闭")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	skipped := map[string]bool{}
	resumable := map[int]bool{}
	for _, svc := range cfg.Services {
		p, ok := cfg.Programs[svc.Managed]
		if !ok || svc.Managed == "" || !p.WithOrbit {
			continue
		}
		if e := m.entries[svc.Port]; e == nil || e.status.State == "stopped" {
			skipped[svc.Managed] = true
			continue
		}
		id := managedToolID(p)
		resumable[svc.Port] = id != "" && s.hub.pluginEnabled(id)
	}
	for port, e := range m.entries {
		if e.status.State != "stopped" && (e.status.State != "running" || !resumable[port]) {
			return nil, fmt.Errorf("请先处理端口 %d 的托管程序。手动启动或正在切换状态的程序无法自动恢复，已取消更新", port)
		}
	}
	m.closed = true
	return skipped, nil
}

func (s *Server) resumeAfterRelease() {
	m := &s.processes
	m.op.Lock()
	m.closed = false
	m.op.Unlock()
}

func (s *Server) updateSkipped() map[string]bool {
	l, err := localRelease()
	if err != nil {
		return nil
	}
	v := l.last()
	if v.Status != "pending" || time.Since(time.Unix(v.At, 0)) > 2*time.Minute {
		return nil
	}
	var paused pausedForUpdate
	if readPrivate(s.file+".update-paused", &paused) != nil || v.ID != paused.ID {
		return nil
	}
	return paused.Skip
}

func (s *Server) finishSharing() {
	if s.updatePending.Load() {
		// Preserve saved owner-only Serve routes for restoreBridges on the new build.
		s.closeBridges()
		return
	}
	s.stopSharing()
}
