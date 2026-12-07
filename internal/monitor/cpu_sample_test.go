package monitor

import (
	"testing"
	"time"
)

// Two readers a millisecond apart: the second used to be measured over that
// millisecond, where one clock tick out of two is "50% busy". It gets the
// first one's reading, and the counters are not read again for it.
func TestCPUSamplerDoesNotMeasureOverABurst(t *testing.T) {
	at := time.Unix(1000, 0)
	reads := 0
	busy, total := 100.0, 1000.0
	s := &cpuSampler{
		now:  func() time.Time { return at },
		read: func() (float64, float64, error) { reads++; return busy, total, nil },
	}
	if _, err := s.percent(); err != nil { // baseline
		t.Fatal(err)
	}

	at = at.Add(60 * time.Second)
	busy, total = 700, 7000 // 600 busy of 6000 over the minute
	first, _ := s.percent()
	if first != 10 {
		t.Fatalf("a minute at 10%% busy read %v", first)
	}

	at = at.Add(time.Millisecond)
	busy, total = 702, 7002 // the two ticks since are both busy
	second, _ := s.percent()
	if second != 10 {
		t.Fatalf("a reading 1ms after another was measured over that 1ms: %v, want the 10 before it", second)
	}
	if reads != 2 {
		t.Fatalf("the burst read the counters again: %d reads, want 2", reads)
	}

	// The next real window starts where the last real reading was taken, so
	// the ticks of the burst are counted in it, not lost.
	at = at.Add(60 * time.Second)
	busy, total = 1900, 13000 // 1200 of 6000 since the reading at 700/7000
	if third, _ := s.percent(); third != 20 {
		t.Fatalf("the window after a burst read %v, want 20", third)
	}
}

func TestCPUSamplerFirstReadingIsZeroNotLifetime(t *testing.T) {
	s := &cpuSampler{
		now:  func() time.Time { return time.Unix(1000, 0) },
		read: func() (float64, float64, error) { return 900, 1000, nil },
	}
	if v, _ := s.percent(); v != 0 {
		t.Fatalf("the first reading has no window and read %v, want 0", v)
	}
}
