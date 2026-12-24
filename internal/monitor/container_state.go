package monitor

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
)

// Trouble is what is wrong with a container; "" is nothing.
type Trouble string

const (
	TroubleFailed     Trouble = "failed"     // it ended with a code other than 0, or is dead
	TroubleRestarting Trouble = "restarting" // it ends and is started again, over and over
	TroubleUnhealthy  Trouble = "unhealthy"  // its own health check fails
)

// TroubleOf reads what is wrong with a container off the state and status
// Docker lists it with. They do not say that a stop was asked for, which makes
// a non-zero exit no trouble: that is for JudgeContainers. The web's twin is
// containerNeedsAttention in lib/containerState.ts; both are held to
// testdata/container_trouble.json.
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
	crashes, err := crashesSince(context.Background(), db, from, containerID)
	return crashes[containerID], err
}

// crashesSince is RecentCrashTimes from a moment (unix ms) on, by container:
// of containerID, or of every container when it is "".
func crashesSince(ctx context.Context, db *sql.DB, from int64, containerID string) (map[string][]int64, error) {
	query := `SELECT container_id, event_type, ts FROM container_events WHERE event_type IN ('kill','stop','start','die') AND ts >= ?`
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
	crashes := map[string][]int64{}
	for rows.Next() {
		var id, typ string
		var ts int64
		if err := rows.Scan(&id, &typ, &ts); err != nil {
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
				crashes[id] = append(crashes[id], ts)
			}
		}
		runs[id] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return crashes, nil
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
	// Since is when it ended, or the first of the crashes, or when the health
	// check began to fail. It is zero where nothing says: a container found
	// restarting or unhealthy without the events that led there, or one Docker
	// lists and cannot describe. It is zero with StartFailed and Dead too:
	// Docker keeps no time of a start or a removal that failed, only of the
	// end before it, which can be weeks older than the trouble.
	Since time.Time
	// The rest is of a container that ended.
	Code        int
	Dead        bool // Docker could not remove it
	OOMKilled   bool
	StartFailed bool // it ended earlier, and could not be started again
}

const (
	// A container that runs for ten seconds or more before each crash waits a
	// tenth of a second to be started again, and is running at nearly every
	// look. So a loop is counted in crashes, as well as seen in the state.
	crashLoopWindow = 10 * time.Minute
	crashLoopCount  = 3

	// eventDelay is how long an end can be in Docker's list before the events
	// that explain it are recorded here.
	eventDelay = 5 * time.Second

	// inspectsAtOnce is how many containers Docker is asked about side by side.
	inspectsAtOnce = 8
)

// inspectTimeout is how long Docker has to describe the containers, all of them
// together. It lists one for minutes that it cannot say more of, one whose
// start waits on a share that is gone, and there can be a dozen on that share.
// A var so tests can change it.
var inspectTimeout = 1 * time.Second

// inspectFunc is GetContainer within inspectTimeout and inspectsAtOnce.
type inspectFunc func(id string) (container.InspectResponse, error)

// JudgeContainers works out which of the listed containers are in trouble and
// since when, from Docker and from the events the listener recorded. One that
// is well, or ended with 0, gets no verdict, and neither does one that failed
// less than eventDelay ago: the events that say it was stopped may still be on
// their way.
//
// An error means that not all of them could be judged, not that nothing is
// wrong with the rest. The verdicts that come with it are true.
func JudgeContainers(ctx context.Context, db *sql.DB, c ContainerStateClient, list []container.Summary, now time.Time) ([]ContainerVerdict, error) {
	crashes, err := crashesSince(ctx, db, now.Add(-crashLoopWindow).UnixMilli(), "")
	if err != nil {
		return nil, err
	}

	inspectCtx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	sem := make(chan struct{}, inspectsAtOnce)
	inspect := func(id string) (container.InspectResponse, error) {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
			return c.GetContainer(inspectCtx, id)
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
			verdicts[i], errs[i] = judge(ctx, db, inspect, row, crashes[row.ID], now)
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

// judge is what there is to say of one container, or nil.
func judge(ctx context.Context, db *sql.DB, inspect inspectFunc, row container.Summary, crashed []int64, now time.Time) (*ContainerVerdict, error) {
	v := &ContainerVerdict{ID: row.ID, Name: containerDisplayName(row.Names), Trouble: TroubleOf(row.State, row.Status)}
	if row.State == container.StateRunning && len(crashed) >= crashLoopCount {
		v.Trouble = TroubleRestarting
	}
	switch v.Trouble {
	case TroubleRestarting:
		if len(crashed) > 0 {
			v.Since = time.UnixMilli(crashed[0]).UTC()
		}
		return v, nil
	case TroubleUnhealthy:
		last, err := lastEvents(ctx, db, row.ID)
		if err != nil {
			return nil, err
		}
		if at := last["unhealthy"]; at > max(last["start"], last["healthy"]) {
			v.Since = time.UnixMilli(at).UTC()
		}
		return v, nil
	case TroubleFailed:
		if known, err := judgeEnd(ctx, db, inspect, row, now, v); !known {
			return nil, err
		}
		return v, nil
	}
	return nil, nil
}

// judgeEnd completes v, the verdict on a container that is dead or ended with
// a code other than 0. It is false while there is nothing to say of it.
func judgeEnd(ctx context.Context, db *sql.DB, inspect inspectFunc, row container.Summary, now time.Time, v *ContainerVerdict) (bool, error) {
	// One that cannot be inspected must not hide the others: it is judged by
	// what the list says of it.
	code, _ := exitCode(row.Status)
	state := &container.State{ExitCode: code}
	if res, err := inspect(row.ID); err != nil {
		slog.Debug("container could not be inspected", "component", "docker", "container", v.Name, "error", err)
	} else if res.ContainerJSONBase != nil && res.State != nil {
		state = res.State
	}
	dead := row.State == container.StateDead
	if state.Running || state.ExitCode == 0 && !dead {
		return false, nil // started again since the list was read
	}

	last, err := lastEvents(ctx, db, row.ID)
	if err != nil {
		return false, err
	}
	// Docker writes year 1 for a time there is none of.
	started, _ := time.Parse(time.RFC3339Nano, state.StartedAt)
	finished, _ := time.Parse(time.RFC3339Nano, state.FinishedAt)
	v.Code, v.OOMKilled = state.ExitCode, state.OOMKilled
	if dead {
		v.Dead = true
		return true, nil
	}
	if state.Error != "" {
		// The events are of the run before, which may well have been stopped
		// on request: a start that fails leaves none.
		v.StartFailed = true
		return true, nil
	}
	v.Since = finished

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
	if requested {
		v.Trouble, v.StopRequested = "", true
		return true, nil
	}
	return now.Sub(finished).Abs() >= eventDelay, nil
}

// requestedStopsTimeout is how long a page that lists containers waits to learn
// which of them were stopped on request.
const requestedStopsTimeout = 3 * time.Second

// RequestedStops tells a page that lists containers which of the ones that
// ended with a code other than 0 were stopped by someone, by id. The list is
// worth showing without it: what cannot be told in time is logged, and counts
// as a failure there, as it does on a server too old to tell.
func RequestedStops(ctx context.Context, db *sql.DB, c ContainerStateClient, list []container.Summary) map[string]bool {
	if db == nil {
		return nil
	}
	judging, cancel := context.WithTimeout(ctx, requestedStopsTimeout)
	defer cancel()
	verdicts, err := JudgeContainers(judging, db, c, list, time.Now())
	if err != nil && ctx.Err() == nil { // the page may just have been closed
		slog.Warn("could not tell of every container how it ended", "component", "docker", "error", err)
	}
	stopped := make(map[string]bool, len(verdicts))
	for _, v := range verdicts {
		stopped[v.ID] = v.StopRequested
	}
	return stopped
}
