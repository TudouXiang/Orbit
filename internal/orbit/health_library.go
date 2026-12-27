package orbit

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Capture milestones from readings already taken by the existing watcher.
// No additional service probes or hardware reads are necessary.
type healthMilestone struct {
	Stage string `json:"stage"`
	vitalPoint
}

func (c *incident) capture(stage string, p vitalPoint) {
	if p.At != 0 {
		c.Milestones = append(c.Milestones, healthMilestone{stage, p})
	}
}

// A guide holds only what a human explicitly chose to retain. It survives
// incident rotation, but never retains logs, model responses, or credentials
// automatically. IDs are deliberately shared with the originating incident.
type healthGuide struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Port    int    `json:"port"`
	Cause   string `json:"cause"`
	Text    string `json:"text"`
	Updated int64  `json:"updated"`
}

const maxHealthGuides = 128

// Called only by the operator-protected endpoint. Keep the shared overview
// and any public/preview snapshots entirely free of the guide text.
func (d *healthMonitor) guideJSON() ([]byte, error) {
	d.mu.Lock()
	guides := slices.Clone(d.book.Guides)
	d.mu.Unlock()
	return json.Marshal(struct {
		Items []healthGuide `json:"items"`
		Limit int           `json:"limit"`
	}{guides, maxHealthGuides})
}

// Caller holds d.mu.
func (d *healthMonitor) hasGuide(id string) bool {
	return slices.ContainsFunc(d.book.Guides, func(g healthGuide) bool { return g.ID == id })
}

// Do not suggest a past remedy just because an unrelated service reuses a
// port. A dependency failure and an individual service failure are distinct.
func (d *healthMonitor) guidesFor(c incident) (*healthGuide, []healthGuide) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var saved *healthGuide
	var matches []healthGuide
	for _, g := range d.book.Guides {
		if g.ID == c.ID {
			saved = &g
		} else if len(matches) < 3 && g.Port == c.Port && g.Label == c.Label && g.Cause == c.Cause {
			matches = append(matches, g)
		}
	}
	return saved, matches
}

func (d *healthMonitor) changeGuide(a diagCommand) error {
	if !a.Confirm || a.ID == "" {
		return errors.New("请确认要保存或删除的解决方案")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.disabled {
		return errors.New("诊断存储没有就绪")
	}
	old := d.book.Guides
	idx := slices.IndexFunc(old, func(g healthGuide) bool { return g.ID == a.ID })
	var next []healthGuide
	switch a.Op {
	case "remove-guide":
		if idx < 0 {
			return errors.New("该方案已移除，请重新打开知识库")
		}
		next = slices.Delete(slices.Clone(old), idx, idx+1)
	case "guide":
		text := strings.TrimSpace(a.Text)
		if text == "" || utf8.RuneCountInString(text) > 5000 {
			return errors.New("请填写 1 到 5000 字的实际修复步骤")
		}
		var g healthGuide
		if idx >= 0 {
			g = old[idx]
		} else {
			i := d.findCase(a.ID)
			if i < 0 || d.book.Cases[i].End == 0 || d.book.Cases[i].Closed != "已恢复" {
				return errors.New("仅可从监测已确认恢复的故障提炼方案")
			}
			if len(old) >= maxHealthGuides {
				return errors.New("知识库已满，请先移除不再需要的方案")
			}
			c := d.book.Cases[i]
			g = healthGuide{ID: c.ID, Label: c.Label, Port: c.Port, Cause: c.Cause}
		}
		if g.Text == text {
			return nil
		}
		g.Text = text
		g.Updated = time.Now().Unix()
		next = make([]healthGuide, 1, len(old)+1)
		next[0] = g
		for i, item := range old {
			if i != idx {
				next = append(next, item)
			}
		}
	default:
		return errors.New("不支持的知识库操作")
	}
	d.book.Guides = next
	if err := d.save(); err != nil {
		d.book.Guides = old
		return err
	}
	d.library.invalidate()
	return nil
}
