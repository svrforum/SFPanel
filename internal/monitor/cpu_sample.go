package monitor

import (
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
)

// cpuMinWindow is the shortest stretch a CPU reading is measured over. A
// reading asked for sooner than this after the last one is that last one.
const cpuMinWindow = 500 * time.Millisecond

// cpuSampler turns the kernel's running CPU counters into "percent busy since
// the last reading", for every reader in the process at once.
//
// gopsutil's cpu.Percent(0) does the same with one baseline for the whole
// process, and moves it on every call. The panel has several callers — the
// minute history, the alert check, the cluster heartbeat, each open dashboard
// — and two of them landing in the same few milliseconds left the second with
// a window a couple of clock ticks long: on a four-core host that reads as 0,
// 66.7 or 100 and nothing in between. The history was the caller that lost
// every time, because its tick fell right behind another's.
type cpuSampler struct {
	mu        sync.Mutex
	read      func() (busy, total float64, err error)
	now       func() time.Time
	primed    bool
	lastBusy  float64
	lastTotal float64
	lastAt    time.Time
	value     float64
}

func (s *cpuSampler) percent() (float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	if s.primed && now.Sub(s.lastAt) < cpuMinWindow {
		return s.value, nil
	}
	busy, total, err := s.read()
	if err != nil {
		return 0, err
	}
	if s.primed {
		if dTotal := total - s.lastTotal; dTotal > 0 {
			v := (busy - s.lastBusy) / dTotal * 100
			if v < 0 {
				v = 0
			}
			if v > 100 {
				v = 100
			}
			s.value = v
		}
	}
	s.primed = true
	s.lastBusy, s.lastTotal, s.lastAt = busy, total, now
	return s.value, nil
}

func readCPUTimes() (busy, total float64, err error) {
	times, err := cpu.Times(false)
	if err != nil {
		return 0, 0, err
	}
	if len(times) == 0 {
		return 0, 0, nil
	}
	t := times[0]
	// Guest time is already counted in user and nice.
	total = t.User + t.Nice + t.System + t.Idle + t.Iowait + t.Irq + t.Softirq + t.Steal
	return total - t.Idle - t.Iowait, total, nil
}

var hostCPU = &cpuSampler{read: readCPUTimes, now: time.Now}

// CPUPercent is how busy the host's CPUs were since the last reading, 0–100.
func CPUPercent() (float64, error) {
	return hostCPU.percent()
}
