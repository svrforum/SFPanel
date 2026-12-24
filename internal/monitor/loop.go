package monitor

import (
	"slices"
	"time"
)

const (
	// loopQuiet is how long nothing has to end for a loop to be over. Two ends
	// as far apart are not of one fast loop.
	loopQuiet = 10 * time.Minute
	// loopSettle is how long something may keep ending before it is a loop: at
	// a boot a program dies until its database is up, and then stays. Where six
	// in a day are counted, ends no further apart than this are one of them.
	loopSettle = 2 * time.Minute
	// loopWindow is how far back an end counts.
	loopWindow = 24 * time.Hour

	fastLoopEnds  = 3
	slowLoopTimes = 6
)

// LoopSince reports whether a container or a service keeps ending, and since
// when, from the moments at which it ended without being asked to; ends
// ascend. Two things make a loop: three ends or more, each less than ten
// minutes after the one before, that go on for more than two; or six times in
// a day. It is over after ten quiet minutes, or after twice the average time
// between the six where that is longer.
//
// fast are the ends with 0 within a minute of the start, which is what comes of
// a wrong command. A job that is run every hour ends like that as well, so they
// make no part of the six.
func LoopSince(ends []time.Time, now time.Time, fast ...time.Time) (since time.Time, ok bool) {
	since, ok = fastLoop(lastDay(slices.Concat(ends, fast), now), now)
	if first, slow := slowLoop(lastDay(ends, now), now); slow && (!ok || first.Before(since)) {
		return first, true
	}
	return since, ok
}

// lastDay is what of ends counts at now, in order. One that is yet to come was
// written by a clock that has been set back since.
func lastDay(ends []time.Time, now time.Time) []time.Time {
	var in []time.Time
	for _, at := range ends {
		if !at.After(now) && now.Sub(at) < loopWindow {
			in = append(in, at)
		}
	}
	slices.SortFunc(in, time.Time.Compare)
	return in
}

func fastLoop(ends []time.Time, now time.Time) (time.Time, bool) {
	var run []time.Time
	for _, at := range ends {
		if n := len(run); n > 0 && at.Sub(run[n-1]) >= loopQuiet {
			run = nil
		}
		run = append(run, at)
	}
	if len(run) < fastLoopEnds {
		return time.Time{}, false
	}
	first, last := run[0], run[len(run)-1]
	if last.Sub(first) <= loopSettle || now.Sub(last) >= loopQuiet {
		return time.Time{}, false
	}
	return first, true
}

func slowLoop(ends []time.Time, now time.Time) (time.Time, bool) {
	var times []time.Time // it went down
	var last time.Time
	over := func(at time.Time) bool {
		n := len(times)
		return n >= slowLoopTimes && at.Sub(last) >= max(loopQuiet, 2*times[n-1].Sub(times[0])/time.Duration(n-1))
	}
	for _, at := range ends {
		if over(at) {
			times = nil // what was mended is no part of what comes after
		}
		if len(times) == 0 || at.Sub(last) > loopSettle {
			times = append(times, at)
		}
		last = at
	}
	if len(times) < slowLoopTimes || over(now) {
		return time.Time{}, false
	}
	return times[0], true
}
