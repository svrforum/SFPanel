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
	// loopWindow is how long the six may take.
	loopWindow = 24 * time.Hour
	// loopPause is the longest a loop can be quiet and go on: six in a day are
	// 4 h 48 min apart at most when they come evenly, and this is twice that.
	loopPause = 2 * loopWindow / (slowLoopTimes - 1)

	fastLoopEnds  = 3
	slowLoopTimes = 6
)

// LoopMemory is how far back an end counts: LoopSince is to be given the ends of
// that long. It is more than the day the six may take, or a loop would be over
// whenever the first of them is a day old, to be back at the next end.
const LoopMemory = 2 * loopWindow

// LoopSince reports whether a container or a service keeps ending, and since
// when, from the moments at which it ended without being asked to; ends
// ascend. Two things make a loop: three ends or more, each less than ten
// minutes after the one before, that go on for more than two; or six times in
// a day. Once it is one, only quiet ends it: ten minutes, or for the six as
// long as pauseOf says.
//
// fast are the ends with 0 within a minute of the start, which is what comes of
// a wrong command. A job that is run every hour ends like that as well, so they
// make no part of the six.
func LoopSince(ends []time.Time, now time.Time, fast ...time.Time) (since time.Time, ok bool) {
	since, ok = fastLoop(remembered(slices.Concat(ends, fast), now), now)
	if first, slow := slowLoop(remembered(ends, now), now); slow && (!ok || first.Before(since)) {
		return first, true
	}
	return since, ok
}

// remembered is what of ends counts at now, in order. One that is yet to come
// was written by a clock that has been set back since.
func remembered(ends []time.Time, now time.Time) []time.Time {
	var in []time.Time
	for _, at := range ends {
		if !at.After(now) && now.Sub(at) < LoopMemory {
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
	on := false
	for _, at := range ends {
		quiet := at.Sub(last)
		if on && quiet >= pauseOf(times) {
			on = false // or on again below: there may be six in the day up to this one
		}
		if quiet >= loopPause {
			times = nil // that was another trouble
		}
		if len(times) == 0 || quiet > loopSettle {
			times = append(times, at)
		}
		last = at
		for !on && len(times) > 0 && at.Sub(times[0]) >= loopWindow {
			times = times[1:]
		}
		on = on || len(times) >= slowLoopTimes
	}
	if !on || now.Sub(last) >= pauseOf(times) {
		return time.Time{}, false
	}
	return times[0], true
}

// pauseOf is how long what went down at times can be quiet before that is over:
// twice the second longest quiet between two of them, which is twice any where
// they come evenly. The average would call one that dies three times within
// minutes every two hours mended after each of them. The longest would make one
// loop, until the next day, of a crash in the morning and half an hour without
// its database in the evening.
func pauseOf(times []time.Time) time.Duration {
	var longest, second time.Duration
	for i := 1; i < len(times); i++ {
		gap := times[i].Sub(times[i-1])
		longest, second = max(longest, gap), max(second, min(longest, gap))
	}
	return max(loopQuiet, min(2*second, loopPause))
}
