package docker

import (
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
)

// cpuBaselines remembers each container's last CPU reading.
//
// Docker's one-shot stats carry no previous sample: precpu_stats is all
// zeroes, and a rate taken against zero is the average since the host booted
// (0.1% for a container that has just filled a core). Docker takes the two
// samples itself when asked, at a second or two per container per call, so the
// previous one is kept here instead.
type cpuBaselines struct {
	mu   sync.Mutex
	byID map[string]cpuReadings
}

type cpuReading struct {
	stats container.CPUStats
	at    time.Time
}

// cpuReadings holds two: several pages read the same container moments apart,
// and a rate over a few milliseconds is noise, so a reading that follows the
// last one too closely is measured against the one before it.
type cpuReadings struct{ before, last cpuReading }

const (
	cpuMinWindow   = time.Second
	cpuForgetAfter = 10 * time.Minute
)

// fill gives stats the previous sample it is missing. It reports false when
// there is none to give, and remembers this reading either way.
func (b *cpuBaselines) fill(id string, stats *container.StatsResponse, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.byID == nil {
		b.byID = map[string]cpuReadings{}
	}
	for other, r := range b.byID {
		if now.Sub(r.last.at) > cpuForgetAfter {
			delete(b.byID, other)
		}
	}
	current := cpuReading{stats.CPUStats, now}
	kept, known := b.byID[id]
	// A container that restarted counts from zero again.
	if known && kept.last.stats.CPUUsage.TotalUsage > stats.CPUStats.CPUUsage.TotalUsage {
		known = false
	}
	if !known {
		b.byID[id] = cpuReadings{last: current}
		return false
	}
	base := kept.last
	if now.Sub(kept.last.at) < cpuMinWindow {
		if kept.before.at.IsZero() {
			return false
		}
		base = kept.before
	} else {
		b.byID[id] = cpuReadings{before: kept.last, last: current}
	}
	stats.PreCPUStats = base.stats
	return true
}
