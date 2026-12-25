package monitor

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

// Trouble is what is wrong with a container; "" is nothing.
type Trouble string

const (
	TroubleFailed     Trouble = "failed"     // it ended with a code other than 0, could not be started, or is dead
	TroubleRestarting Trouble = "restarting" // it ends and is started again, over and over (LoopSince)
	TroubleUnhealthy  Trouble = "unhealthy"  // its own health check fails
)

// TroubleOf reads what is wrong with a container off the state and status
// Docker lists it with. They do not say that a stop was asked for, which makes
// a non-zero exit no trouble, nor that a start failed, nor whether a container
// between two runs has been there before: that is for JudgeContainers. The
// web's twin is containerNeedsAttention in lib/containerState.ts; both are held
// to testdata/container_trouble.json.
func TroubleOf(state, status string) Trouble {
	switch state {
	case container.StateRestarting:
		return TroubleRestarting
	case container.StateRunning:
		if strings.Contains(status, "(unhealthy)") {
			return TroubleUnhealthy
		}
	case container.StateExited:
		if code, ok := exitCode(status); ok && code != 0 {
			return TroubleFailed
		}
	case container.StateDead:
		return TroubleFailed
	}
	return ""
}

// exitCode is the code in "Exited (137) 6 days ago".
func exitCode(status string) (int, bool) {
	var code int
	_, err := fmt.Sscanf(status, "Exited (%d)", &code)
	return code, err == nil
}

// StopRequestWindow is how long before a container's end the kill event of a
// stop someone asked for can come. Docker records a kill event for every
// signal it sends on request — docker stop, kill and restart, rm -f, compose
// stop and down, the panel's own buttons — and none for a crash, an exit of
// the container's own or an OOM kill. A stop that is not obeyed within its
// timeout, 10 seconds unless set otherwise, ends in a SIGKILL: another kill
// event, just before the end. A minute covers the default and a one-minute
// stop_grace_period. A signal the container lives through, a SIGHUP reload
// say, cannot be told from a stop for a minute after it: a crash inside that
// minute counts as a stop.
const StopRequestWindow = 60 * time.Second

// StopRequested reports whether a container's end at ts was a stop someone
// asked for, given its last kill, stop and start events (unix ms, 0 for none).
// Docker records a stop once the container is down, however long that took, so
// one later than the last start is enough; it is all there is of a container
// stopped between two restarts, which has no process to signal. Otherwise it
// takes a kill after the last start and at most StopRequestWindow before the
// end. A start after them makes the end the next run's, as after a restart.
func StopRequested(kill, stop, start, ts int64) bool {
	return stop > start || kill > start && ts-kill <= StopRequestWindow.Milliseconds()
}

// RecentCrashTimes returns when containerID ended in the last windowSec
// seconds other than by a stop someone asked for, oldest first. Docker sends a
// restart event for docker restart and none when the restart policy brings a
// crashed container back, which is a die and then a start, so a crash loop is
// counted in crashes: counting restart events found the restarts someone asked
// for, and never a loop.
func RecentCrashTimes(db *sql.DB, containerID string, windowSec int) ([]int64, error) {
	// A second more, as the caller measures its window from a later now.
	from := time.Now().Add(-time.Duration(windowSec)*time.Second - time.Second).UnixMilli()
	ended, err := unaskedEnds(context.Background(), db, from, containerID)
	return ended[containerID].all, err
}

// unasked are the ends of a container that were no stop someone asked for,
// oldest first.
type unasked struct {
	all    []int64     // in unix ms, whatever it ended with
	failed []time.Time // with a code other than 0
	fast   []time.Time // with 0, within fastRun of its start
}

// fastRun is how soon after its start a container that ends with 0 may never
// have got to work: its command is wrong. Or it is a short job.
const fastRun = time.Minute

// unaskedEnds returns them from a moment (unix ms) on, by container: of
// containerID, or of every container when it is "".
func unaskedEnds(ctx context.Context, db *sql.DB, from int64, containerID string) (map[string]unasked, error) {
	query := `SELECT container_id, event_type, ts, exit_code FROM container_events WHERE event_type IN ('kill','stop','start','die') AND ts >= ?`
	args := []any{from - StopRequestWindow.Milliseconds()}
	if containerID != "" {
		query += ` AND container_id = ?`
		args = append(args, containerID)
	}
	rows, err := db.QueryContext(ctx, query+` ORDER BY ts, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type run struct{ kill, stop, start int64 }
	runs := map[string]run{}
	ended := map[string]unasked{}
	for rows.Next() {
		var id, typ string
		var ts int64
		var code sql.NullInt64
		if err := rows.Scan(&id, &typ, &ts, &code); err != nil {
			return nil, err
		}
		r := runs[id]
		switch typ {
		case "kill":
			r.kill = ts
		case "stop":
			r.stop = ts
		case "start":
			r.start = ts
		case "die":
			if ts >= from && !StopRequested(r.kill, r.stop, r.start, ts) {
				e, at := ended[id], time.UnixMilli(ts).UTC()
				e.all = append(e.all, ts)
				if !code.Valid || code.Int64 != 0 {
					e.failed = append(e.failed, at)
				} else if ts-r.start < fastRun.Milliseconds() {
					e.fast = append(e.fast, at)
				}
				ended[id] = e
			}
		}
		runs[id] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ended, nil
}

// lastEvents returns when each kind of event of containerID was last recorded,
// in unix ms.
func lastEvents(ctx context.Context, db *sql.DB, containerID string) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT event_type, MAX(ts) FROM container_events WHERE container_id = ? GROUP BY event_type`, containerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	last := map[string]int64{}
	for rows.Next() {
		var typ string
		var ts int64
		if err := rows.Scan(&typ, &ts); err != nil {
			return nil, err
		}
		last[typ] = ts
	}
	return last, rows.Err()
}

// ContainerStateClient is the subset of the Docker client that judging
// containers takes, a named interface for the same reasons as
// DockerStatsClient.
type ContainerStateClient interface {
	ListContainers(ctx context.Context) ([]container.Summary, error)
	GetContainer(ctx context.Context, id string) (container.InspectResponse, error)
}

// ContainerVerdict is what there is to say of one container: a trouble, or
// that a code other than 0 was a stop someone asked for.
type ContainerVerdict struct {
	ID, Name      string
	Trouble       Trouble
	StopRequested bool // only without a trouble
	// Since is when it ended, or the first of the ends that make the loop, or
	// when the health check began to fail. It is zero where nothing says: a
	// container found unhealthy without the events that led there, or one
	// Docker lists and cannot describe. It is zero with StartFailed and Dead
	// too: Docker keeps no time of a start or a removal that failed, only of
	// the end before it, which can be weeks older than the trouble.
	Since time.Time
	// The rest is of a container that is not up. Where one failed without a
	// Since and is neither Dead nor StartFailed, Docker did not describe it, and
	// it can be OOMKilled, StartFailed or a OneOff all the same.
	Code        int
	Dead        bool // Docker could not remove it
	OOMKilled   bool
	StartFailed bool // it could not be started, the first time or after an earlier end
	OneOff      bool // somebody started it by hand, to try something (startedByHand)
}

const (
	// eventDelay is how long an end can be in Docker's list before the events
	// that explain it are recorded here.
	eventDelay = 5 * time.Second

	// inspectsAtOnce is how many containers Docker is asked about side by side.
	inspectsAtOnce = 8

	// oneOffRun is how long what somebody tries by hand is taken to last at most.
	oneOffRun = 10 * time.Minute
)

// inspectTimeout is how long Docker has to describe the containers, all of them
// together. It lists one for minutes that it cannot say more of, one whose
// start waits on a share that is gone, and there can be a dozen on that share.
// So each has its part of the time, and the others are asked about in theirs.
// A var so tests can change it.
var inspectTimeout = 1 * time.Second

// inspectFunc is GetContainer within inspectTimeout and inspectsAtOnce.
type inspectFunc func(id string) (container.InspectResponse, error)

// unanswered reports whether err is of a question Docker did not answer: it took
// too long, or has gone away. That it cannot describe a container is an answer.
func unanswered(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || client.IsErrConnectionFailed(err)
}

// JudgeContainers works out which of the listed containers are in trouble and
// since when, from Docker and from the events the listener recorded. One that
// is well, or ended with 0, gets no verdict. Nor does one that failed less than
// eventDelay ago, as the events that say it was stopped may still be on their
// way, or one between two runs that has not ended often enough to be a loop.
//
// An error means that not all of them could be judged, not that nothing is
// wrong with the rest: one that was only made, or stopped on request, may have
// failed to start since, which Docker did not say in time. The verdicts that
// come with it are true.
func JudgeContainers(ctx context.Context, db *sql.DB, c ContainerStateClient, list []container.Summary, now time.Time) ([]ContainerVerdict, error) {
	ended, err := unaskedEnds(ctx, db, now.Add(-LoopMemory).UnixMilli(), "")
	if err != nil {
		return nil, err
	}

	toAsk := 0
	for _, row := range list {
		if mayHaveFailed(row) {
			toAsk++
		}
	}
	share := inspectTimeout / time.Duration(1+toAsk/inspectsAtOnce)
	inspectCtx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	sem := make(chan struct{}, inspectsAtOnce)
	inspect := func(id string) (container.InspectResponse, error) {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
			inShare, cancel := context.WithTimeout(inspectCtx, share)
			defer cancel()
			return c.GetContainer(inShare, id)
		case <-inspectCtx.Done():
			return container.InspectResponse{}, inspectCtx.Err()
		}
	}

	// Side by side, so that one that takes its time leaves the others theirs.
	verdicts, errs := make([]*ContainerVerdict, len(list)), make([]error, len(list))
	var wg sync.WaitGroup
	for i, row := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := judge(ctx, db, inspect, row, ended[row.ID], now)
			if err != nil {
				err = fmt.Errorf("container %s: %w", cmp.Or(containerDisplayName(row.Names), row.ID), err)
			}
			verdicts[i], errs[i] = v, err
		}()
	}
	wg.Wait()

	var out []ContainerVerdict
	for _, v := range verdicts {
		if v != nil {
			out = append(out, *v)
		}
	}
	return out, cmp.Or(errs...)
}

// mayHaveFailed reports whether Docker lists a container in words that leave
// open what became of it: it ended with a code other than 0, or was made and
// never up.
func mayHaveFailed(row container.Summary) bool {
	return row.State == container.StateCreated || TroubleOf(row.State, row.Status) == TroubleFailed
}

// judge is what there is to say of one container, or nil.
func judge(ctx context.Context, db *sql.DB, inspect inspectFunc, row container.Summary, ended unasked, now time.Time) (*ContainerVerdict, error) {
	v := &ContainerVerdict{ID: row.ID, Name: containerDisplayName(row.Names), Trouble: TroubleOf(row.State, row.Status)}
	if row.State == container.StateRunning || row.State == container.StateRestarting {
		// A container that is up for a while before each crash is running at
		// nearly every look, and one that dies once is between two runs at
		// some. So a loop is counted in ends, not seen in the state.
		since, ok, err := loopOf(inspect, row.ID, ended, now)
		if err != nil {
			return nil, err
		}
		if ok {
			v.Trouble, v.Since = TroubleRestarting, since
			return v, nil
		}
	}
	switch {
	case v.Trouble == TroubleUnhealthy:
		last, err := lastEvents(ctx, db, row.ID)
		if err != nil {
			return nil, err
		}
		if at := last["unhealthy"]; at > max(last["start"], last["healthy"]) {
			v.Since = time.UnixMilli(at).UTC()
		}
		return v, nil
	case mayHaveFailed(row):
		if known, err := judgeEnd(ctx, db, inspect, row, now, v); !known {
			return nil, err
		}
		return v, nil
	}
	return nil, nil
}

// loopOf is LoopSince of a container that is up, or about to be again.
func loopOf(inspect inspectFunc, id string, ended unasked, now time.Time) (time.Time, bool, error) {
	failedSince, failing := LoopSince(ended.failed, now)
	since, ok := LoopSince(ended.failed, now, ended.fast...)
	if !ok || len(ended.fast) == 0 {
		return since, ok, nil
	}
	// Ends with 0 are a trouble where a restart policy keeps bringing the
	// container back. Without one somebody starts it each time, as a timer
	// does with its job.
	res, err := inspect(id)
	if unanswered(err) && !failing {
		return time.Time{}, false, err
	}
	if err == nil && res.ContainerJSONBase != nil && res.HostConfig != nil {
		if policy := res.HostConfig.RestartPolicy; !policy.IsAlways() && !policy.IsUnlessStopped() {
			return failedSince, failing, nil
		}
	}
	return since, true, nil
}

// startedByHand reports whether a container that lasted ran was made to try
// something: nothing would start it again, and no compose project has it.
func startedByHand(res container.InspectResponse, ran time.Duration) bool {
	return res.ContainerJSONBase != nil && res.HostConfig != nil && res.Config != nil &&
		res.HostConfig.RestartPolicy.IsNone() && res.Config.Labels["com.docker.compose.project"] == "" && ran < oneOffRun
}

// judgeEnd completes v, the verdict on a container that is dead, ended with a
// code other than 0 or was never up. It is false while there is nothing to say
// of it.
func judgeEnd(ctx context.Context, db *sql.DB, inspect inspectFunc, row container.Summary, now time.Time, v *ContainerVerdict) (bool, error) {
	// One that cannot be inspected must not hide the others: it is judged by
	// what the list says of it, as far as that goes.
	code, _ := exitCode(row.Status)
	state := &container.State{ExitCode: code}
	res, err := inspect(row.ID)
	var open error // why it is not known whether its last start failed
	switch {
	case unanswered(err):
		open = err
	case err != nil:
		slog.Debug("container could not be inspected", "component", "docker", "container", v.Name, "error", err)
	case res.ContainerJSONBase != nil && res.State != nil:
		state = res.State
	}
	dead := row.State == container.StateDead
	if state.Running || state.ExitCode == 0 && !dead {
		return false, open // started again since the list was read, or not started yet
	}

	// Docker writes year 1 for a time there is none of.
	started, _ := time.Parse(time.RFC3339Nano, state.StartedAt)
	finished, _ := time.Parse(time.RFC3339Nano, state.FinishedAt)
	v.Trouble, v.Code, v.OOMKilled = TroubleFailed, state.ExitCode, state.OOMKilled
	v.OneOff = startedByHand(res, finished.Sub(started))
	if dead {
		v.Dead = true
		return true, nil
	}
	if state.Error != "" {
		// The events, if it was ever up, are of the run before, which may well
		// have been stopped on request: a start that fails leaves none.
		v.StartFailed = true
		return true, nil
	}
	v.Since = finished

	last, err := lastEvents(ctx, db, row.ID)
	if err != nil {
		return false, err
	}

	// The start may be missing from the record, and the end too: the panel was
	// down, or events are not recorded, or the rows are thirty days old.
	start := max(last["start"], started.UnixMilli())
	recorded := last["die"] > start
	end := finished.UnixMilli()
	if recorded {
		end = last["die"]
	}
	requested := StopRequested(last["kill"], last["stop"], start, end)
	if !requested && !recorded && !state.OOMKilled {
		// SIGINT, SIGKILL and SIGTERM: how a container ends that is told to.
		requested = state.ExitCode == 130 || state.ExitCode == 137 || state.ExitCode == 143
	}
	if requested && open != nil {
		return false, open // it may have been started since, and have failed to
	}
	if requested {
		v.Trouble, v.StopRequested = "", true
		return true, nil
	}
	return now.Sub(finished).Abs() >= eventDelay, nil
}

// requestedStopsTimeout is how long a page that lists containers waits to learn
// which of them were stopped on request.
const requestedStopsTimeout = 3 * time.Second

// RequestedStops tells a page that lists containers what Docker's words for
// them do not: which of the ones that ended with a code other than 0 were
// stopped by someone, and which could not be started, by id. The list is worth
// showing without it: what cannot be told in time is shown as it is on a server
// too old to tell.
func RequestedStops(ctx context.Context, db *sql.DB, c ContainerStateClient, list []container.Summary) (stopped, startFailed map[string]bool) {
	if db == nil {
		return nil, nil
	}
	judging, cancel := context.WithTimeout(ctx, requestedStopsTimeout)
	defer cancel()
	verdicts, err := JudgeContainers(judging, db, c, list, time.Now())
	if err != nil && ctx.Err() == nil { // the page may just have been closed
		level := slog.LevelWarn
		if unanswered(err) {
			level = slog.LevelDebug // Docker may be silent for hours, and a page asks every few seconds
		}
		slog.Log(ctx, level, "could not tell of every container how it ended", "component", "docker", "error", err)
	}
	stopped, startFailed = map[string]bool{}, map[string]bool{}
	for _, v := range verdicts {
		stopped[v.ID], startFailed[v.ID] = v.StopRequested, v.StartFailed
	}
	return stopped, startFailed
}
