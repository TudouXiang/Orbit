package smartclash

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"orbit/smartclash/feed"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type preview struct {
	key     string
	until   time.Time
	changes []Source
}

func (s *Service) autoRefresh(v *runtime, id string) {
	var f Source
	for _, src := range v.c.Sources {
		if src.ID == id {
			f = src
		}
	}
	fresh, quota, err := feed.Fetch(s.ctx, f.URL, id)
	if err != nil || len(fresh)*4 < len(f.Nodes)*3 {
		v.rt.log(f.Name+" 未更新，下载异常或节点减少超过 25%，已保留原配置", false)
		return
	}
	s.tx.Lock()
	defer s.tx.Unlock()
	if s.live.Load() != v || s.pending != nil || s.ctx.Err() != nil {
		return
	}
	same := sameNodes(f.Nodes, fresh)
	f.Updated = time.Now().Unix()
	f.Nodes = fresh
	f.Quota = quota
	next := merge(v.c, []Source{f})
	if same {
		if err := s.saveRefresh(v, next, f); err != nil {
			v.rt.log(f.Name+" 刷新时间保存失败", false)
		} else {
			v.rt.log(f.Name+" 已检查，节点未变", true)
		}
		return
	}
	before, after := compile(v.c), compile(next)
	for _, g := range next.Groups {
		if len(before.members[g.ID]) > 0 && len(after.members[g.ID]) == 0 {
			v.rt.log("更新将清空 "+g.Name+"，已保留原配置", false)
			return
		}
	}
	if err := s.install(next, true, "apply"); err != nil {
		v.rt.log(f.Name+" 更新未通过，已保留原配置", false)
	} else {
		v.rt.log(f.Name+" 已自动更新", true)
	}
}

// Compare the persisted representation, including credential and TLS changes.
// Numeric YAML fields may be int after parsing and float64 after a restart.
func sameNodes(a, b []feed.Node) bool {
	if len(a) != len(b) {
		return false
	}
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	return err == nil && bytes.Equal(left, right)
}

// Updating quota and timestamps should not interrupt live streams, probes or undo.
func (s *Service) saveRefresh(v *runtime, next config, f Source) error {
	next.Revision = rand.Text()
	if err := persist(filepath.Join(s.dir, "smart.json"), next); err != nil {
		return err
	}
	n := *v
	n.c = next
	s.capture.Lock()
	defer s.capture.Unlock()
	v.rt.mu.Lock()
	v.rt.plan.sources[f.ID] = f.Quota
	clear(v.rt.cache)
	v.rt.mu.Unlock()
	s.live.Store(&n)
	return nil
}
func merge(c config, changes []Source) config {
	c.Sources = slices.Clone(c.Sources)
	for _, f := range changes {
		i := slices.IndexFunc(c.Sources, func(s Source) bool { return s.ID == f.ID })
		if i >= 0 {
			c.Sources[i] = f
		} else {
			c.Sources = append(c.Sources, f)
		}
	}
	if len(c.Groups) == 0 && len(c.Sources) > 0 {
		c.Groups = []Group{{ID: rand.Text(), Name: "全部线路", Limit: 220, Style: "balance", Auto: true}}
	}
	return c
}
func (s *Service) stage(ctx context.Context, v *runtime, a command) (any, error) {
	var jobs []Source
	var report feed.Report
	name := strings.TrimSpace(a.Name)
	raw := strings.TrimSpace(a.Data)
	if a.ID != "" {
		for _, src := range v.c.Sources {
			if src.ID == a.ID && src.URL != "" {
				jobs = append(jobs, src)
			}
		}
		if len(jobs) == 0 {
			return nil, errors.New("请选择有效的远程订阅")
		}
	} else if strings.HasPrefix(raw, "https://") {
		seen := map[string]bool{}
		for _, src := range v.c.Sources {
			seen[src.URL] = true
		}
		for line := range strings.SplitSeq(raw, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if len(jobs) >= 8 {
				return nil, errors.New("每批最多导入 8 个订阅")
			}
			if err := feed.ValidateURL(line); err != nil {
				return nil, err
			}
			if seen[line] {
				return nil, errors.New("订阅重复，请使用更新按钮")
			}
			seen[line] = true
			u, _ := url.Parse(line)
			label := u.Hostname()
			if len(label) > 45 {
				label = "远程订阅"
			}
			jobs = append(jobs, Source{ID: rand.Text(), URL: line, Name: label})
		}
		if len(jobs) == 1 && name != "" {
			jobs[0].Name = name
		}
	} else {
		if name == "" {
			name = "本地导入 " + time.Now().Format("01-02 15:04")
		}
		item := Source{ID: rand.Text(), Name: name}
		var err error
		item.Nodes, report, err = feed.ParseWithReport([]byte(raw), item.ID)
		if err != nil {
			return nil, err
		}
		jobs = []Source{item}
	}
	if len(jobs) == 0 {
		return nil, errors.New("未找到订阅内容")
	}
	failures := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i := range jobs {
		if jobs[i].URL != "" {
			wg.Go(func() { f := &jobs[i]; f.Nodes, f.Quota, failures[i] = feed.Fetch(ctx, f.URL, f.ID) })
		}
	}
	wg.Wait()
	var diff []any
	for i := range jobs {
		f := &jobs[i]
		if failures[i] != nil {
			return nil, failures[i]
		}
		f.Updated = time.Now().Unix()
		prev := map[string]bool{}
		for _, src := range v.c.Sources {
			if f.ID == src.ID {
				for _, n := range src.Nodes {
					prev[n.ID] = true
				}
			}
		}
		regions := map[string]int{}
		added := 0
		for _, n := range f.Nodes {
			if !prev[n.ID] {
				added++
			}
			delete(prev, n.ID)
			regions[n.Region]++
		}
		diff = append(diff, map[string]any{"name": f.Name, "regions": regions, "count": len(f.Nodes), "added": added, "removed": len(prev)})
	}
	next := merge(v.c, jobs)
	if err := next.validate(); err != nil {
		return nil, err
	}
	p := compile(next)
	var empty []string
	for _, g := range next.Groups {
		if len(p.members[g.ID]) == 0 {
			empty = append(empty, g.Name)
		}
	}
	s.pending = &preview{rand.Text(), time.Now().Add(5 * time.Minute), jobs}
	return map[string]any{"ticket": s.pending.key, "sources": diff, "empty": empty, "report": report}, nil
}
