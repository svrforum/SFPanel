package monitor

import (
	"slices"
	"testing"
	"time"
)

// Every timeline is looked at once a second, or a minute where it is long, as
// the home and the messages may at any: a loop that is there at one look and
// gone at the next is a message for each.
func TestLoopSince(t *testing.T) {
	const (
		ms = time.Millisecond
		s  = time.Second
		m  = time.Minute
		h  = time.Hour
	)
	// An app at a boot, which dies until its database answers.
	boot := []time.Duration{0, 100 * ms, 300 * ms, 700 * ms, 1500 * ms, 3 * s, 15 * s}
	every := func(gap, last time.Duration) []time.Duration {
		var ends []time.Duration
		for at := time.Duration(0); at <= last; at += gap {
			ends = append(ends, at)
		}
		return ends
	}
	from := func(start time.Duration, ends []time.Duration) []time.Duration {
		out := slices.Clone(ends)
		for i := range out {
			out[i] += start
		}
		return out
	}
	// again is ends, and the same once more after a while.
	again := func(ends []time.Duration, after time.Duration) []time.Duration {
		out := slices.Concat(ends, from(after, ends))
		slices.Sort(out)
		return out
	}

	type loop struct{ from, to, since time.Duration } // to is the first moment it is over
	for _, tc := range []struct {
		name  string
		ends  []time.Duration
		clean []time.Duration // with 0, within a minute of the start
		until time.Duration
		want  []loop
	}{
		{name: "a boot that settled", ends: boot, until: h},
		{
			name: "the same going on for three minutes", ends: slices.Concat(boot, []time.Duration{30 * s, 60 * s, 90 * s, 120 * s, 150 * s, 180 * s}),
			until: h, want: []loop{{from: 150 * s, to: 13 * m}},
		},
		{name: "every 4 minutes for an hour", ends: every(4*m, h), until: 2 * h, want: []loop{{from: 8 * m, to: 70 * m}}},
		{name: "every 10 minutes for two hours", ends: every(10*m, 2*h), until: 3 * h, want: []loop{{from: 50 * m, to: 140 * m}}},
		{name: "every hour", ends: every(h, 6*h), until: 9 * h, want: []loop{{from: 5 * h, to: 8 * h}}},
		{name: "two, an hour apart", ends: every(h, h), until: 2 * h},
		{name: "every hour, and then every minute", ends: slices.Concat(every(h, 5*h), []time.Duration{5*h + m, 5*h + 2*m, 5*h + 3*m, 5*h + 4*m}), until: 8 * h, want: []loop{{from: 5 * h, to: 7*h + 4*m}}},
		{name: "five in ten minutes, and a sixth after eleven more", ends: []time.Duration{0, 150 * s, 5 * m, 450 * s, 10 * m, 21 * m}, until: h, want: []loop{{from: 5 * m, to: 20 * m}, {from: 21 * m, to: 31 * m}}},
		{name: "one crash, and a loop two hours later", ends: []time.Duration{0, 2 * h, 2*h + 4*m, 2*h + 8*m, 2*h + 12*m}, until: 3 * h, want: []loop{{from: 2*h + 8*m, to: 2*h + 22*m, since: 2 * h}}},
		{name: "every 30 seconds, and then quiet", ends: every(30*s, 5*m), until: h, want: []loop{{from: 150 * s, to: 15 * m}}},

		// Six in a day are times it went down: what one boot makes of an app is
		// one of them, so two reboots are no loop.
		{name: "two boots in a day, each settled", ends: again(boot, 5*h), until: 6 * h},
		{name: "every hour, a few times over at each", ends: again(again(again([]time.Duration{0, s, 3 * s}, 4*h), 2*h), h), until: 10 * h, want: []loop{{from: 5 * h, to: 9*h + 3*s}}},
		// What was mended is over, and does not make a loop of the next crash.
		{name: "a loop, and one crash fifteen hours later", ends: append(every(4*m, 40*m), 15*h), until: 16 * h, want: []loop{{from: 8 * m, to: 50 * m}}},
		{name: "every 5 hours", ends: every(5*h, 25*h), until: 26 * h},

		// Only quiet ends a loop: not that the first of the six is a day old,
		// nor that there are five in a day by now. An end counts for two days.
		{
			name: "every 4 h 5 min for two days", ends: every(4*h+5*m, 2*24*h), until: 54 * h,
			want: []loop{{from: 20*h + 25*m, to: 48 * h}, {from: 48 * h, to: 52*h + 5*m, since: 4*h + 5*m}, {from: 52*h + 5*m, to: 53*h + 5*m, since: 8*h + 10*m}},
		},
		{name: "every 4 hours, and then every 5", ends: slices.Concat(every(4*h, 20*h), []time.Duration{25 * h, 30 * h, 35 * h, 40 * h}), until: 50 * h, want: []loop{{from: 20 * h, to: 48 * h}, {from: 48 * h, to: 49*h + 36*m, since: 4 * h}}},
		// Over for the hour it is late, and on again: six in the last day are
		// six, whatever quiet there was between them.
		{name: "every hour, and then every 3", ends: slices.Concat(every(h, 5*h), []time.Duration{8 * h, 11 * h, 14 * h}), until: 21 * h, want: []loop{{from: 5 * h, to: 7 * h}, {from: 8 * h, to: 10 * h}, {from: 11 * h, to: 20 * h}}},
		// Quiet is twice what it has been twice: the 57 minutes between two
		// pairs are of the loop, and the nine hours before one are not.
		{name: "every hour, and again 3 minutes later", ends: again(every(h, 5*h), 3*m), until: 8 * h, want: []loop{{from: 2*h + 3*m, to: 6*h + 57*m}}},
		{
			name: "once, and for half an hour nine hours later", ends: slices.Concat([]time.Duration{0}, from(9*h, every(3*m, 30*m))),
			until: 20 * h, want: []loop{{from: 9*h + 6*m, to: 9*h + 12*m, since: 9 * h}, {from: 9*h + 12*m, to: 9*h + 40*m}},
		},

		// A command that is wrong often ends with 0, and at once.
		{name: "ended with 0 at once, over and over", clean: []time.Duration{0, s, 3 * s, 7 * s, 15 * s, 31 * s, 62 * s, 122 * s, 182 * s}, until: h, want: []loop{{from: 122 * s, to: 182*s + 10*m}}},
		{name: "a job that ends with 0 every hour", clean: every(h, 6*h), until: 7 * h},
		{name: "a job every half hour, five times with an error", ends: every(h, 4*h), clean: again([]time.Duration{30 * m, 150 * m}, h), until: 5 * h},
		{name: "with 0 and with an error in turn", ends: []time.Duration{0, 4 * m}, clean: []time.Duration{2 * m}, until: h, want: []loop{{from: 4 * m, to: 14 * m}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
			// The ends there are by now.
			by := func(ends []time.Duration, now time.Duration) []time.Time {
				var out []time.Time
				for _, at := range ends {
					if at <= now {
						out = append(out, start.Add(at))
					}
				}
				return out
			}
			step := s
			if tc.until > 24*h {
				step = m // what happens in one of these happens on the minute
			}
			for now := time.Duration(0); now <= tc.until; now += step {
				var want *loop
				for i := range tc.want {
					if l := &tc.want[i]; l.from <= now && now < l.to {
						want = l
					}
				}
				since, ok := LoopSince(by(tc.ends, now), start.Add(now), by(tc.clean, now)...)
				switch {
				case ok != (want != nil):
					t.Fatalf("after %v: a loop %v, want %v", now, ok, want != nil)
				case ok && !since.Equal(start.Add(want.since)):
					t.Fatalf("after %v: since %v, want %v", now, since.Sub(start), want.since)
				}
			}
		})
	}
}

// Most loops are of this kind: Docker waits a minute at most before it starts
// the container again, so its ends are one time after another without a pause.
func TestLoopSince_EveryMinuteForMoreThanADay(t *testing.T) {
	start := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	var ends []time.Time
	for at := time.Duration(0); at <= 30*time.Hour; at += time.Minute {
		ends = append(ends, start.Add(at))
	}
	last := ends[len(ends)-1]
	if since, ok := LoopSince(ends, last); !ok || !since.Equal(start) {
		t.Errorf("a loop %v, since %v; want one since %v", ok, since, start)
	}
	if since, ok := LoopSince(ends, last.Add(loopQuiet)); ok {
		t.Errorf("ten quiet minutes later still a loop, since %v", since)
	}
}

// A clock that was wrong at the boot and set right since leaves ends that are
// yet to come. They say nothing of now, nor hide what does.
func TestLoopSince_EndsLaterThanNow(t *testing.T) {
	now := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	ahead := []time.Time{at(9 * time.Hour), at(9*time.Hour + 4*time.Minute), at(9*time.Hour + 8*time.Minute)}
	if since, ok := LoopSince(ahead, now); ok {
		t.Errorf("a loop since %v, which is yet to come", since)
	}
	ends := append([]time.Time{at(-9 * time.Minute), at(-5 * time.Minute), at(-time.Minute)}, ahead...)
	if since, ok := LoopSince(ends, now); !ok || !since.Equal(ends[0]) {
		t.Errorf("a loop %v, since %v; want one since %v", ok, since, ends[0])
	}
}
