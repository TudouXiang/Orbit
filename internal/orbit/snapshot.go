package orbit

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"orbit/web"
)

// One immutable JSON response per endpoint. A manual refresh skips the
// completed response but can share a collection already in progress.
type snapshotCache struct {
	mu      sync.Mutex
	body    *snapshot
	expires time.Time
	pending *snapshotRead
	changed chan struct{}
	stopped bool
}

type snapshot struct {
	raw     []byte
	gzip    func() []byte
	created time.Time
	split   sync.Once
	fields  map[string]json.RawMessage
}

// Prepare just one compressed copy per sample, only if a client asks for it.
func newSnapshot(data []byte) *snapshot {
	return &snapshot{created: time.Now(), raw: data, gzip: sync.OnceValue(func() []byte {
		var b bytes.Buffer
		writer, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
		writer.Write(data)
		writer.Close()
		return b.Bytes()
	})}
}

type snapshotRead struct {
	done      chan struct{}
	body      *snapshot
	err       error
	discarded bool
}

type collector func() ([]byte, error)

func (c *snapshotCache) serve(w http.ResponseWriter, r *http.Request, ttl time.Duration, collect collector) {
	data, err := c.get(r.Context(), r.URL.Query().Get("fresh") == "1", ttl, collect)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	body := data.raw
	if len(body) >= 2048 && web.AcceptsGzip(r.Header.Get("Accept-Encoding")) {
		body = data.gzip()
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Vary", "Accept-Encoding")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
}

func (c *snapshotCache) get(ctx context.Context, fresh bool, ttl time.Duration, collect collector) (*snapshot, error) {
	for {
		c.mu.Lock()
		if !fresh && time.Now().Before(c.expires) {
			body := c.body
			c.mu.Unlock()
			return body, nil
		}
		job := c.pending
		if job == nil {
			job = &snapshotRead{done: make(chan struct{})}
			c.pending = job
			c.expires = time.Time{}
			go c.refresh(job, ttl, collect)
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-job.done:
			if !job.discarded {
				return job.body, job.err
			}
			// A write superseded this job. Join the new generation.
			fresh = false
		}
	}
}

func (c *snapshotCache) refresh(job *snapshotRead, ttl time.Duration, collect collector) {
	data, err := collect()
	body := newSnapshot(data)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending != job {
		return
	}
	if err == nil {
		c.body, c.expires = body, time.Now().Add(ttl)
		c.notifyStreamsLocked()
	}
	job.body, job.err = body, err
	c.pending = nil
	close(job.done)
}

func (c *snapshotCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.body, c.expires = nil, time.Time{}
	c.notifyStreamsLocked()
	if job := c.pending; job != nil {
		job.discarded = true
		c.pending = nil
		close(job.done)
	}
}
