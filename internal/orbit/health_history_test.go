package orbit

import (
	"strconv"
	"testing"
)

// Simulate repeated all-green rounds at the normal rule and history limits.
// Excludes OS probes, notifications, and disk writes.
func BenchmarkHealthyHistory(b *testing.B) {
	d := healthMonitor{readings: map[string]healthReading{}}
	for i := range 48 {
		id := strconv.Itoa(i)
		d.book.Rules = append(d.book.Rules, watchRule{ID: id})
		d.readings[id] = healthReading{State: "ok"}
	}
	for i := range 80 {
		d.book.Cases = append(d.book.Cases, incident{Rule: strconv.Itoa(i % 48), End: 100})
	}
	now := vitalPoint{At: 1000}
	b.ReportAllocs()
	for b.Loop() {
		for _, r := range d.book.Rules {
			if _, dirty := d.evaluate(watchCheck{rule: r}, now); dirty {
				b.Fatal("unexpected changes")
			}
		}
	}
}
