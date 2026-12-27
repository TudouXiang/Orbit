package orbit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// Watches share /api/state's immutable snapshot and in-flight collection.
// No permanent ticker, subscriber list or history is needed: a slow writer
// diffs its own last delivered snapshot against the latest available one.
func (c *snapshotCache) watchState() (*snapshot, <-chan struct{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.stopped && c.changed == nil {
		c.changed = make(chan struct{})
	}
	return c.body, c.changed, !c.stopped
}

func (c *snapshotCache) notifyStreamsLocked() {
	if c.changed != nil {
		close(c.changed)
		c.changed = nil
	}
}

func (c *snapshotCache) stopStreams() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	c.notifyStreamsLocked()
}

// Split only the already-sanitized response. Nested objects and arrays are
// replaced, never merged: cleared permissions, deleted services and empty
// listener lists must not leave stale entries on the client.
func (s *snapshot) stateFields() map[string]json.RawMessage {
	s.split.Do(func() {
		if json.Unmarshal(s.raw, &s.fields) != nil {
			s.fields = nil
		}
	})
	return s.fields
}

func (s *snapshot) stateFrame(last *snapshot, since string) (string, []byte) {
	current := s.stateFields()
	if last == nil {
		var stamp string
		if since != "" && json.Unmarshal(current["collectedAt"], &stamp) == nil && stamp == since {
			return "ready", nil
		}
		return "state", s.raw
	}
	previous := last.stateFields()
	if current == nil || len(previous) != len(current) {
		return "state", s.raw
	}
	patch := make(map[string]json.RawMessage)
	for name, value := range current {
		old, ok := previous[name]
		if !ok {
			return "state", s.raw
		}
		if !bytes.Equal(value, old) {
			patch[name] = value
		}
	}
	if len(patch) == 0 {
		return "ready", nil
	}
	if payload, err := json.Marshal(patch); err == nil && len(payload) < len(s.raw) {
		return "patch", payload
	}
	return "state", s.raw
}

func (s *Server) stateStream(w http.ResponseWriter, r *http.Request) {
	// This route runs after the same owner/login checks as /api/state.
	// Fetch keeps the mandatory X-Orbit header out of the URL.
	if site := r.Header.Values("Sec-Fetch-Site"); len(site) > 1 || len(site) == 1 && site[0] != "same-origin" {
		http.Error(w, "仅限同源请求", http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	var every time.Duration
	switch q.Get("seconds") {
	case "5":
		every = 5 * time.Second
	case "", "15":
		every = 15 * time.Second
	case "30":
		every = 30 * time.Second
	case "60":
		every = time.Minute
	default:
		http.Error(w, "请检查自动刷新间隔", http.StatusBadRequest)
		return
	}
	if len(q["seconds"]) > 1 || len(q["since"]) > 1 || len(q.Get("since")) > 64 {
		http.Error(w, "请检查更新参数", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	send := func(event string, payload []byte) bool {
		// End previously authorized streams when login is enabled or rotated.
		if s.panel.current.Load() != panelIdentity(r) || r.Context().Err() != nil {
			return false
		}
		_ = controller.SetWriteDeadline(time.Now().Add(8 * time.Second))
		defer controller.SetWriteDeadline(time.Time{})
		if payload == nil {
			if _, err := io.WriteString(w, ": ready\n\n"); err != nil {
				return false
			}
		} else {
			if _, err := io.WriteString(w, "event: "+event+"\ndata: "); err != nil {
				return false
			}
			if _, err := w.Write(payload); err != nil {
				return false
			}
			if _, err := io.WriteString(w, "\n\n"); err != nil {
				return false
			}
		}
		return controller.Flush() == nil
	}
	s.states.stream(r, every, q.Get("since"), s.stateJSON, send)
}

func (c *snapshotCache) stream(r *http.Request, every time.Duration, since string, collect collector, send func(string, []byte) bool) {
	ctx := r.Context()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	var last *snapshot
	for ctx.Err() == nil {
		current, changed, open := c.watchState()
		if !open {
			return
		}
		if current == nil || time.Since(current.created) >= every {
			// All clients sharing this generation contend for one cache miss.
			// A concurrent manual refresh can satisfy it as well.
			if _, err := c.get(ctx, false, 2*time.Second, collect); err != nil {
				return
			}
			continue
		}
		if current != last {
			kind, body := current.stateFrame(last, since)
			select {
			case <-changed:
				continue // invalidated during serialization
			default:
			}
			if !send(kind, body) {
				return
			}
			last = current
			heartbeat.Reset(15 * time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-time.After(time.Until(current.created.Add(every))):
		case <-heartbeat.C:
			if !send("ready", nil) {
				return
			}
		}
	}
}
