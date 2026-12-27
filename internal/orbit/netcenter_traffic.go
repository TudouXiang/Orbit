package orbit

import (
	"encoding/json"
	"sort"
	"sync"
	"time"
)

type netCounter struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Up   bool   `json:"up"`
	RX   uint64 `json:"rx"`
	TX   uint64 `json:"tx"`
}

type netTraffic struct {
	mu       sync.Mutex
	read     func() ([]netCounter, error)
	captured time.Time
	payload  []byte
}

// A dashboard samples every two seconds. Coalesce overlapping tabs and manual
// refreshes into one native read and one immutable JSON buffer per second.
// No tab polling means no interface enumeration, timer, or background sampler.
func (t *netTraffic) sample() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.payload != nil && time.Since(t.captured) < time.Second {
		return t.payload, nil
	}
	read := t.read
	if read == nil {
		read = readNetCounters
	}
	ports, err := read()
	if err != nil {
		return nil, err
	}
	sort.Slice(ports, func(i, j int) bool {
		if ports[i].Up != ports[j].Up {
			return ports[i].Up
		}
		return ports[i].Name < ports[j].Name
	})
	now := time.Now()
	payload, err := json.Marshal(struct {
		At    int64        `json:"at"`
		Ports []netCounter `json:"ports"`
	}{now.UnixMilli(), ports})
	if err == nil {
		t.payload, t.captured = payload, now
	}
	return payload, err
}
