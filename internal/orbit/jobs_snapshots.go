package orbit

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type jobArchiveInfo struct {
	ID        string `json:"id"`
	Created   int64  `json:"created"`
	Source    string `json:"source"`
	Count     int    `json:"count"`
	Scenes    int    `json:"scenes"`
	Protected int    `json:"protected"`
}

type jobArchive struct {
	jobArchiveInfo
	Services   []Service   `json:"services"`
	Workspaces []Workspace `json:"workspaces"`
}

type jobDiff struct {
	Action string `json:"action"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type jobPreview struct {
	Revision  string    `json:"revision"`
	Changes   []jobDiff `json:"changes"`
	Protected int       `json:"protected"`
	Skipped   int       `json:"skipped"`
}

// Protect whole mixed workspaces, including their dependencies. Restoring
// an address must never silently retarget a step that controls a process.
func jobProtected(cfg Config) map[int]bool {
	ids := map[int]bool{}
	for _, mount := range cfg.Mounts {
		ids[mount.Local] = true
	}
	for _, v := range cfg.Services {
		if v.Managed != "" || v.Unit != "" || strings.ContainsAny(v.Path, "?#") {
			ids[v.Port] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, w := range cfg.Workspaces {
			if slices.ContainsFunc(w.Steps, func(st Step) bool { return ids[st.Port] }) {
				for _, st := range w.Steps {
					if !ids[st.Port] {
						ids[st.Port] = true
						changed = true
					}
				}
			}
		}
	}
	return ids
}

func jobSnapshot(cfg Config, source string) jobArchive {
	protected := jobProtected(cfg)
	a := jobArchive{jobArchiveInfo: jobArchiveInfo{ID: rand.Text(), Created: time.Now().Unix(), Source: source}}
	for _, v := range cfg.Services {
		if protected[v.Port] {
			a.Protected++
			continue
		}
		a.Services = append(a.Services, v)
	}
	for _, w := range cfg.Workspaces {
		if slices.ContainsFunc(w.Steps, func(st Step) bool { return protected[st.Port] }) {
			continue
		}
		w.ID = ""
		w.Steps = slices.Clone(w.Steps)
		a.Workspaces = append(a.Workspaces, w)
	}
	a.Count = len(a.Services)
	a.Scenes = len(a.Workspaces)
	return a
}

func (s *Server) appendArchive(a jobArchive) error {
	m := &s.jobs
	if m.warning != "" {
		return errors.New(m.warning)
	}
	list := append([]jobArchive{a}, m.archives[:min(19, len(m.archives))]...)
	if storePrivate(s.file+".snapshots", list) != nil {
		return errors.New("无法保存配置快照，请检查磁盘权限")
	}
	m.archives = list
	m.cached = nil
	return nil
}

func (s *Server) captureJobs(source string) error {
	m := &s.jobs
	m.mu.Lock()
	defer m.mu.Unlock()
	return s.appendArchive(jobSnapshot(s.currentConfig(), source))
}

func jobServiceLabel(v Service) string {
	return fmt.Sprintf("%s · %s :%d%s → :%d", v.Name, strings.ToUpper(v.Protocol), v.Port, v.Path, v.Remote)
}

func jobSceneLabel(w Workspace) string {
	parts := make([]string, len(w.Steps))
	for i, st := range w.Steps {
		parts[i] = fmt.Sprint(st.Port)
		if st.Open {
			parts[i] += "↗"
		}
	}
	return "场景 · " + w.Name + " · " + strings.Join(parts, " → ")
}

// Called under Server.writeMu. Only the in-memory archive is a candidate,
// never a caller-provided services list. apply("save") is validation only.
func (s *Server) planRestore(cfg Config, a jobArchive) (Config, jobPreview, error) {
	digest, _ := json.Marshal([]any{cfg.Services, cfg.Workspaces, cfg.Mounts, a})
	preview := jobPreview{Revision: fmt.Sprintf("%x", sha256.Sum256(digest)), Changes: []jobDiff{}}
	protected := jobProtected(cfg)
	next := cfg
	next.Services = nil
	next.Workspaces = nil
	old := map[int]Service{}
	oldScenes := map[string]Workspace{}
	keepScenes := map[string]bool{}
	changed := map[int]bool{}
	for _, v := range cfg.Services {
		if protected[v.Port] {
			next.Services = append(next.Services, v)
			preview.Protected++
		} else {
			old[v.Port] = v
		}
	}
	for _, w := range cfg.Workspaces {
		if slices.ContainsFunc(w.Steps, func(st Step) bool { return protected[st.Port] }) {
			next.Workspaces = append(next.Workspaces, w)
			keepScenes[w.Name] = true
		} else {
			oldScenes[w.Name] = w
		}
	}
	for _, v := range a.Services {
		if v.Managed != "" || v.Unit != "" || strings.ContainsAny(v.Path, "?#") {
			return cfg, preview, errors.New("快照包含受保护的配置，已拒绝恢复")
		}
		if protected[v.Port] {
			preview.Skipped++
			continue
		}
		if _, err := s.apply(Action{Action: "save", Service: v}, &next); err != nil {
			return cfg, preview, errors.New("快照中的服务配置无效或端口冲突")
		}
		if prev, ok := old[v.Port]; !ok {
			preview.Changes = append(preview.Changes, jobDiff{"添加", "", jobServiceLabel(v)})
		} else if prev != v {
			changed[v.Port] = true
			preview.Changes = append(preview.Changes, jobDiff{"更新", jobServiceLabel(prev), jobServiceLabel(v)})
		}
		delete(old, v.Port)
	}
	for _, v := range cfg.Services {
		if _, absent := old[v.Port]; absent {
			preview.Changes = append(preview.Changes, jobDiff{"移除", jobServiceLabel(v), ""})
		}
	}
	for _, w := range a.Workspaces {
		if keepScenes[w.Name] || slices.ContainsFunc(w.Steps, func(st Step) bool { return protected[st.Port] }) {
			preview.Skipped++
			continue
		}
		w.ID = ""
		if _, err := next.saveWorkspace(Action{Action: "saveWorkspace", Workspace: w}); err != nil {
			return cfg, preview, errors.New("快照中的场景不完整，无法恢复")
		}
		if prev, ok := oldScenes[w.Name]; !ok {
			preview.Changes = append(preview.Changes, jobDiff{"添加", "", jobSceneLabel(w)})
		} else if !slices.Equal(prev.Steps, w.Steps) {
			preview.Changes = append(preview.Changes, jobDiff{"更新", jobSceneLabel(prev), jobSceneLabel(w)})
		} else if !slices.ContainsFunc(w.Steps, func(st Step) bool { return changed[st.Port] }) {
			next.Workspaces[len(next.Workspaces)-1].ID = prev.ID
		}
		delete(oldScenes, w.Name)
	}
	for _, w := range cfg.Workspaces {
		if _, absent := oldScenes[w.Name]; absent {
			preview.Changes = append(preview.Changes, jobDiff{"移除", jobSceneLabel(w), ""})
		}
	}
	return next, preview, nil
}

func (s *Server) restoreJobs(id, revision string, commit bool) (jobPreview, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	m := &s.jobs
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.archives, func(a jobArchive) bool { return a.ID == id })
	if i < 0 {
		return jobPreview{}, errors.New("未找到该快照，请刷新")
	}
	cfg := s.currentConfig()
	next, preview, err := s.planRestore(cfg, m.archives[i])
	if err != nil || !commit {
		return preview, err
	}
	if revision == "" || revision != preview.Revision {
		return preview, errors.New("配置已变化，请重新预览差异")
	}
	if len(preview.Changes) == 0 {
		return preview, nil
	}
	if err := s.appendArchive(jobSnapshot(cfg, "恢复前自动保存")); err != nil {
		return preview, err
	}
	next.Events = append([]Event{{Time: time.Now(), Text: fmt.Sprintf("恢复配置快照 · %d 项变化", len(preview.Changes))}}, cfg.Events[:min(199, len(cfg.Events))]...)
	if s.save(next) != nil {
		return preview, errors.New("恢复写入失败，原配置保持不变")
	}
	s.configMu.Lock()
	s.config = next
	s.states.invalidate()
	s.configMu.Unlock()
	return preview, nil
}
