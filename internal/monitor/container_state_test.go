package monitor

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/docker/docker/api/types/container"
	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/docker"
)

// openMigratedDB is a database with the panel's own schema and one connection,
// so a query made while another's rows are still open hangs instead of passing.
func openMigratedDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if err := sfdb.RunMigrations(db); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	return db
}

// recordEvent records an event, and of an end the code it had.
func recordEvent(t *testing.T, db *sql.DB, id, typ string, at time.Time, code ...int) {
	t.Helper()
	var exitCode any
	if len(code) > 0 {
		exitCode = code[0]
	}
	if _, err := db.Exec(`INSERT INTO container_events (container_id, container_name, ts, event_type, exit_code) VALUES (?, ?, ?, ?, ?)`, id, id, at.UnixMilli(), typ, exitCode); err != nil {
		t.Fatal(err)
	}
}

// fakeContainers inspects from a map. One it does not hold cannot be
// inspected, and one whose id starts with stuck never answers.
type fakeContainers struct {
	states map[string]container.State
	policy container.RestartPolicyMode // of every one of them
	labels map[string]string

	mu             sync.Mutex
	asked          []string
	asking, atOnce int // questions open now, and at most
}

func (f *fakeContainers) ListContainers(context.Context) ([]container.Summary, error) {
	return nil, errors.New("the list is the caller's")
}

func (f *fakeContainers) GetContainer(ctx context.Context, id string) (container.InspectResponse, error) {
	f.mu.Lock()
	f.asked = append(f.asked, id)
	f.asking++
	f.atOnce = max(f.atOnce, f.asking)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.asking--
		f.mu.Unlock()
	}()
	if strings.HasPrefix(id, "stuck") {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return container.InspectResponse{}, err
	}
	st, ok := f.states[id]
	if !ok {
		return container.InspectResponse{}, errors.New("RWLayer of container is unexpectedly nil")
	}
	return container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{ID: id, State: &st, HostConfig: &container.HostConfig{RestartPolicy: container.RestartPolicy{Name: f.policy}}},
		Config:            &container.Config{Labels: f.labels},
	}, nil
}

// The case table the web's containerNeedsAttention is held to as well. The two
// words Docker lists a container with do not say that its end was asked for or
// that its start failed; JudgeContainers finds that out, so every row is also
// put before it, with the events such a container leaves.
func TestTroubleOf(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "container_trouble.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		State         string  `json:"state"`
		Status        string  `json:"status"`
		StopRequested bool    `json:"stop_requested"`
		StartFailed   bool    `json:"start_failed"`
		Trouble       Trouble `json:"trouble"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}

	now := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	started, finished := now.Add(-2*time.Hour), now.Add(-time.Hour)
	db := openMigratedDB(t)
	docker := &fakeContainers{states: map[string]container.State{}}
	var list []container.Summary
	for i, c := range cases {
		if got := TroubleOf(c.State, c.Status); !c.StopRequested && !c.StartFailed && got != c.Trouble {
			t.Errorf("%s, %q: %q, want %q", c.State, c.Status, got, c.Trouble)
		}
		id := fmt.Sprintf("c%d", i)
		list = append(list, container.Summary{ID: id, State: c.State, Status: c.Status})
		code, _ := exitCode(c.Status)
		state := container.State{Status: c.State, ExitCode: code}
		if c.StartFailed {
			state.ExitCode, state.Error = 128, portTaken
		}
		switch c.State {
		case container.StateRunning, container.StatePaused, container.StateRemoving:
			recordEvent(t, db, id, "start", started)
			continue
		case container.StateRestarting:
			for ago := 5 * time.Minute; ago > 0; ago -= time.Minute {
				recordEvent(t, db, id, "die", now.Add(-ago), 1)
			}
			continue
		case container.StateExited, container.StateDead:
			recordEvent(t, db, id, "start", started)
			if c.StopRequested {
				recordEvent(t, db, id, "kill", finished.Add(-time.Second))
			}
			recordEvent(t, db, id, "die", finished, code)
			state.StartedAt, state.FinishedAt = started.Format(time.RFC3339Nano), finished.Format(time.RFC3339Nano)
		}
		docker.states[id] = state
	}

	verdicts, err := JudgeContainers(context.Background(), db, docker, list, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ContainerVerdict{}
	for _, v := range verdicts {
		got[v.ID] = v
	}
	for i, c := range cases {
		if v := got[list[i].ID]; v.Trouble != c.Trouble {
			t.Errorf("%s, %q, stop requested %v, start failed %v: judged %q, want %q", c.State, c.Status, c.StopRequested, c.StartFailed, v.Trouble, c.Trouble)
		}
	}
}

const portTaken = "failed to set up container networking: driver failed programming external connectivity: Bind for 0.0.0.0:80 failed: port is already allocated"

func TestJudgeContainers(t *testing.T) {
	now := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	stamp := func(d time.Duration) string { return ago(d).Format(time.RFC3339Nano) }
	// ended is a container that ran for an hour and ended with code.
	ended := func(code int, finished time.Duration) *container.State {
		return &container.State{Status: container.StateExited, ExitCode: code, StartedAt: stamp(finished + time.Hour), FinishedAt: stamp(finished)}
	}
	oomKilled := func(s *container.State) *container.State { s.OOMKilled = true; return s }
	notStarted := func(s *container.State) *container.State { s.Error = portTaken; return s }
	// created is a container that was never up, which Docker writes as year 1.
	created := func(code int) *container.State {
		never := time.Time{}.Format(time.RFC3339Nano)
		return &container.State{Status: container.StateCreated, ExitCode: code, StartedAt: never, FinishedAt: never}
	}

	type event struct {
		typ string // "done" is an end with 0, "die" one with another code, "end" one of which the code is not on record
		ago time.Duration
	}
	const (
		s    = time.Second
		m    = time.Minute
		week = 7 * 24 * time.Hour
	)
	// Docker logs the die a moment after the end it stamps.
	const logged = 40 * time.Millisecond
	crash := func(at time.Duration) []event { return []event{{"die", at}, {"start", at - 100*time.Millisecond}} }
	// done is a run of that length which ended with 0.
	done := func(ran, at time.Duration) []event { return []event{{"start", at + ran}, {"done", at}} }

	type verdict struct {
		trouble                      Trouble
		stopRequested                bool
		since                        time.Duration // before now; -1 for not known
		code                         int
		dead, oomKilled, startFailed bool
	}
	none := verdict{}

	for _, tc := range []struct {
		name          string
		state, status string
		policy        container.RestartPolicyMode
		inspect       *container.State // nil: Docker cannot inspect it
		events        []event
		want          verdict
	}{
		{
			name: "ended by itself", state: "exited", status: "Exited (1) 10 minutes ago",
			inspect: ended(1, 10*m), events: []event{{"die", 10*m - logged}},
			want: verdict{trouble: TroubleFailed, since: 10 * m, code: 1},
		},
		{
			name: "docker stop", state: "exited", status: "Exited (137) 10 minutes ago",
			inspect: ended(137, 10*m), events: []event{{"start", 70 * m}, {"kill", 10*m + 3*s}, {"die", 10*m - logged}},
			want: verdict{stopRequested: true, since: 10 * m, code: 137},
		},
		{
			name: "stopped between two restarts, which has no process to signal", state: "exited", status: "Exited (1) 10 minutes ago",
			inspect: ended(1, 10*m), events: []event{{"start", 10*m + 5*s}, {"die", 10*m - logged}, {"stop", 9*m + 50*s}},
			want: verdict{stopRequested: true, since: 10 * m, code: 1},
		},
		{
			name: "a signal it outlived by ninety seconds", state: "exited", status: "Exited (1) 10 minutes ago",
			inspect: ended(1, 10*m), events: []event{{"start", 70 * m}, {"kill", 10*m + 90*s}, {"die", 10*m - logged}},
			want: verdict{trouble: TroubleFailed, since: 10 * m, code: 1},
		},
		{
			name: "stopped, started and ended by itself", state: "exited", status: "Exited (143) 10 minutes ago",
			inspect: ended(143, 10*m), events: []event{{"kill", 10*m + 30*s}, {"stop", 10*m + 29*s}, {"die", 10*m + 29*s}, {"start", 10*m + 28*s}, {"die", 10*m - logged}},
			want: verdict{trouble: TroubleFailed, since: 10 * m, code: 143},
		},

		{name: "SIGTERM, no record", state: "exited", status: "Exited (143) 2 months ago", inspect: ended(143, 60*24*time.Hour), want: verdict{stopRequested: true, since: 60 * 24 * time.Hour, code: 143}},
		{name: "SIGINT, no record", state: "exited", status: "Exited (130) 2 months ago", inspect: ended(130, 60*24*time.Hour), want: verdict{stopRequested: true, since: 60 * 24 * time.Hour, code: 130}},
		{name: "SIGKILL, no record", state: "exited", status: "Exited (137) 2 months ago", inspect: ended(137, 60*24*time.Hour), want: verdict{stopRequested: true, since: 60 * 24 * time.Hour, code: 137}},
		{name: "out of memory, no record", state: "exited", status: "Exited (137) 2 months ago", inspect: oomKilled(ended(137, 60*24*time.Hour)), want: verdict{trouble: TroubleFailed, since: 60 * 24 * time.Hour, code: 137, oomKilled: true}},
		{name: "another code, no record", state: "exited", status: "Exited (1) 2 months ago", inspect: ended(1, 60*24*time.Hour), want: verdict{trouble: TroubleFailed, since: 60 * 24 * time.Hour, code: 1}},
		{
			// The record ends with the run before: the panel was down since.
			name: "SIGTERM, of which only an earlier run is on record", state: "exited", status: "Exited (143) 10 minutes ago",
			inspect: ended(143, 10*m), events: []event{{"start", 3 * time.Hour}, {"die", 2 * time.Hour}},
			want: verdict{stopRequested: true, since: 10 * m, code: 143},
		},
		{
			name: "stopped, and started while nobody was recording", state: "exited", status: "Exited (1) 10 minutes ago",
			inspect: ended(1, 10*m), events: []event{{"start", 3 * time.Hour}, {"kill", 2*time.Hour + s}, {"stop", 2 * time.Hour}, {"die", 2 * time.Hour}},
			want: verdict{trouble: TroubleFailed, since: 10 * m, code: 1},
		},
		{
			name: "the host went down after the signal: the end is not on record", state: "exited", status: "Exited (1) 10 minutes ago",
			inspect: ended(1, 10*m), events: []event{{"start", 70 * m}, {"kill", 10*m + 2*s}},
			want: verdict{stopRequested: true, since: 10 * m, code: 1},
		},

		{
			// A weekly job. The end is last week's, and dates nothing of today's start.
			name: "stopped, and could not be started again a week later", state: "exited", status: "Exited (128) 7 days ago",
			inspect: notStarted(ended(128, week)), events: []event{{"start", week + time.Hour}, {"kill", week + s}, {"stop", week}, {"die", week}},
			want: verdict{trouble: TroubleFailed, since: -1, code: 128, startFailed: true},
		},

		{name: "ended three seconds ago", state: "exited", status: "Exited (1) 3 seconds ago", inspect: ended(1, 3*s), want: none},
		{name: "ended five seconds ago", state: "exited", status: "Exited (1) 5 seconds ago", inspect: ended(1, 5*s), want: verdict{trouble: TroubleFailed, since: 5 * s, code: 1}},
		{
			// The page that stopped it reads its list at once.
			name: "stopped three seconds ago", state: "exited", status: "Exited (143) 3 seconds ago",
			inspect: ended(143, 3*s), events: []event{{"start", 63 * m}, {"kill", 4 * s}, {"die", 3*s - logged}},
			want: verdict{stopRequested: true, since: 3 * s, code: 143},
		},

		{
			// A taken port after compose up. Docker keeps it as it was made, with the error.
			name: "created, and could not be started", state: "created", status: "Created",
			inspect: notStarted(created(128)),
			want:    verdict{trouble: TroubleFailed, since: -1, code: 128, startFailed: true},
		},
		{name: "created, and not started yet", state: "created", status: "Created", inspect: created(0), want: none},
		{name: "created, not to be inspected", state: "created", status: "Created", want: none},
		{
			name: "started and ended by itself since the list said created", state: "created", status: "Created",
			inspect: ended(1, 10*m), events: []event{{"start", 70 * m}, {"die", 10*m - logged}},
			want: verdict{trouble: TroubleFailed, since: 10 * m, code: 1},
		},

		{
			name: "running between its crashes", state: "running", status: "Up 40 seconds",
			events: slices.Concat(crash(9*m), crash(5*m), crash(40*s)),
			want:   verdict{trouble: TroubleRestarting, since: 9 * m},
		},
		{
			name: "running between ends whose code is not on record", state: "running", status: "Up 40 seconds",
			events: []event{{"end", 9 * m}, {"end", 5 * m}, {"end", 40 * s}},
			want:   verdict{trouble: TroubleRestarting, since: 9 * m},
		},
		{
			name: "out of memory every four hours", state: "running", status: "Up 3 hours",
			events: slices.Concat(crash(23*time.Hour), crash(19*time.Hour), crash(15*time.Hour), crash(11*time.Hour), crash(7*time.Hour), crash(3*time.Hour)),
			want:   verdict{trouble: TroubleRestarting, since: 23 * time.Hour},
		},
		{
			// The first of the six is older than a day, and the seventh is due.
			name: "out of memory every 4 h 5 min", state: "running", status: "Up 4 hours",
			events: slices.Concat(crash(24*time.Hour+25*m), crash(20*time.Hour+20*m), crash(16*time.Hour+15*m), crash(12*time.Hour+10*m), crash(8*time.Hour+5*m), crash(4*time.Hour)),
			want:   verdict{trouble: TroubleRestarting, since: 24*time.Hour + 25*m},
		},
		{
			name: "running since its database came up", state: "running", status: "Up 3 minutes",
			events: slices.Concat(crash(3*m+4*s), crash(3*m+3*s), crash(3*m+2*s), crash(3*m)),
			want:   none,
		},
		{
			name: "crashing and unhealthy", state: "running", status: "Up 40 seconds (unhealthy)",
			events: slices.Concat(crash(9*m), crash(5*m), crash(40*s), []event{{"unhealthy", 10 * s}}),
			want:   verdict{trouble: TroubleRestarting, since: 9 * m},
		},
		{
			name: "ended three times, once on request", state: "running", status: "Up 40 seconds",
			events: slices.Concat(crash(9*m), []event{{"kill", 5*m + s}}, crash(5*m), crash(40*s)),
			want:   none,
		},
		{
			name: "between two runs of a loop", state: "restarting", status: "Restarting (1) 3 seconds ago",
			events: slices.Concat(crash(9*m), crash(5*m), []event{{"die", 3 * s}}),
			want:   verdict{trouble: TroubleRestarting, since: 9 * m},
		},
		{
			name: "between two runs, of which there were few", state: "restarting", status: "Restarting (1) 3 seconds ago",
			events: slices.Concat(crash(40*s), []event{{"die", 3 * s}}),
			want:   none,
		},
		{name: "between two runs, no record", state: "restarting", status: "Restarting (1) 3 seconds ago", want: none},
		{
			// on-failure:3 has given up: nothing restarts it any more.
			name: "ended for good after a loop", state: "exited", status: "Exited (1) 50 seconds ago", policy: container.RestartPolicyOnFailure,
			inspect: ended(1, 50*s), events: slices.Concat(crash(5*m), crash(4*m), crash(2*m), []event{{"die", 50*s - logged}}),
			want: verdict{trouble: TroubleFailed, since: 50 * s, code: 1},
		},
		{
			name: "a wrong command, which ends with 0 at once", state: "running", status: "Up Less than a second", policy: container.RestartPolicyUnlessStopped,
			inspect: &container.State{Status: container.StateRunning, Running: true},
			events:  slices.Concat(done(s, 4*m), done(s, 3*m), done(s, 2*m), done(s, m)),
			want:    verdict{trouble: TroubleRestarting, since: 4 * m},
		},
		{
			name: "the same, between two runs of it", state: "restarting", status: "Restarting (0) 20 seconds ago", policy: container.RestartPolicyAlways,
			inspect: &container.State{Status: container.StateRestarting, Running: true, Restarting: true},
			events:  slices.Concat(done(s, 4*m), done(s, 3*m), done(s, 2*m), done(s, 20*s)),
			want:    verdict{trouble: TroubleRestarting, since: 4 * m},
		},
		{
			name: "the same, not to be inspected", state: "running", status: "Up Less than a second",
			events: slices.Concat(done(s, 4*m), done(s, 3*m), done(s, 2*m), done(s, m)),
			want:   verdict{trouble: TroubleRestarting, since: 4 * m},
		},
		{
			// Nothing brings it back but a timer that starts it.
			name: "a job of a few seconds, started every few minutes", state: "running", status: "Up 2 seconds", policy: container.RestartPolicyDisabled,
			inspect: &container.State{Status: container.StateRunning, Running: true},
			events:  slices.Concat(done(8*s, 20*m), done(8*s, 15*m), done(8*s, 10*m), done(8*s, 5*m)),
			want:    none,
		},
		{
			name: "that job, failing", state: "running", status: "Up 2 seconds", policy: container.RestartPolicyDisabled,
			inspect: &container.State{Status: container.StateRunning, Running: true},
			events:  slices.Concat(done(8*s, 25*m), crash(20*m), crash(15*m), crash(10*m), crash(5*m)),
			want:    verdict{trouble: TroubleRestarting, since: 20 * m},
		},
		{
			name: "works for two minutes, ends with 0 and is started again", state: "running", status: "Up 10 seconds", policy: container.RestartPolicyAlways,
			inspect: &container.State{Status: container.StateRunning, Running: true},
			events:  slices.Concat(done(2*m, 7*m), done(2*m, 5*m), done(2*m, 3*m), done(2*m, m)),
			want:    none,
		},

		{
			name: "unhealthy for the second time", state: "running", status: "Up 2 hours (unhealthy)",
			events: []event{{"start", 2 * time.Hour}, {"unhealthy", 60 * m}, {"healthy", 50 * m}, {"unhealthy", 4 * m}},
			want:   verdict{trouble: TroubleUnhealthy, since: 4 * m},
		},
		{
			name: "unhealthy, of which only the run before is on record", state: "running", status: "Up 1 hour (unhealthy)",
			events: []event{{"start", 5 * time.Hour}, {"unhealthy", 4 * time.Hour}, {"start", time.Hour}},
			want:   verdict{trouble: TroubleUnhealthy, since: -1},
		},
		{
			name: "unhealthy, last recorded healthy", state: "running", status: "Up 1 hour (unhealthy)",
			events: []event{{"start", time.Hour}, {"unhealthy", 30 * m}, {"healthy", 20 * m}},
			want:   verdict{trouble: TroubleUnhealthy, since: -1},
		},

		{
			name: "stopped, and could not be removed a week later", state: "dead", status: "Dead",
			inspect: &container.State{Status: container.StateDead, Dead: true, ExitCode: 137, Error: "device or resource busy", StartedAt: stamp(week + time.Hour), FinishedAt: stamp(week)},
			events:  []event{{"start", week + time.Hour}, {"kill", week + s}, {"stop", week}, {"die", week}},
			want:    verdict{trouble: TroubleFailed, since: -1, code: 137, dead: true},
		},

		{
			name: "started again since the list was read", state: "exited", status: "Exited (1) 10 minutes ago",
			inspect: &container.State{Status: container.StateRunning, Running: true, StartedAt: stamp(s), FinishedAt: stamp(10 * m)},
			want:    none,
		},
		{
			name: "ended by itself, not to be inspected", state: "exited", status: "Exited (1) 10 minutes ago",
			events: []event{{"start", 70 * m}, {"die", 10 * m}},
			want:   verdict{trouble: TroubleFailed, since: -1, code: 1},
		},
		{
			name: "docker stop, not to be inspected", state: "exited", status: "Exited (1) 10 minutes ago",
			events: []event{{"start", 70 * m}, {"kill", 10*m + s}, {"die", 10 * m}},
			want:   verdict{stopRequested: true, since: -1, code: 1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openMigratedDB(t)
			docker := &fakeContainers{states: map[string]container.State{}, policy: tc.policy, labels: map[string]string{"com.docker.compose.project": "shop"}}
			if tc.inspect != nil {
				docker.states["id"] = *tc.inspect
			}
			for _, ev := range tc.events {
				switch ev.typ {
				case "done":
					recordEvent(t, db, "id", "die", ago(ev.ago), 0)
				case "die":
					recordEvent(t, db, "id", "die", ago(ev.ago), 1)
				case "end":
					recordEvent(t, db, "id", "die", ago(ev.ago))
				default:
					recordEvent(t, db, "id", ev.typ, ago(ev.ago))
				}
			}
			got, err := JudgeContainers(context.Background(), db, docker, []container.Summary{{ID: "id", Names: []string{"/web"}, State: tc.state, Status: tc.status}}, now)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == none {
				if len(got) != 0 {
					t.Errorf("%+v, want no verdict", got)
				}
				return
			}
			want := ContainerVerdict{
				ID: "id", Name: "web", Trouble: tc.want.trouble, StopRequested: tc.want.stopRequested, Code: tc.want.code,
				Dead: tc.want.dead, OOMKilled: tc.want.oomKilled, StartFailed: tc.want.startFailed,
			}
			if tc.want.since >= 0 {
				want.Since = ago(tc.want.since)
			}
			if len(got) != 1 || got[0] != want {
				t.Errorf("\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

// docker run, typed to try something out and over in a few minutes, is not an
// app that went down.
func TestAFailureOfSomethingStartedByHand(t *testing.T) {
	now := time.Now()
	const never = -1 * time.Second
	for _, tc := range []struct {
		name   string
		policy container.RestartPolicyMode
		labels map[string]string
		ran    time.Duration
		want   bool
	}{
		{name: "ended after nine minutes", policy: container.RestartPolicyDisabled, ran: 9 * time.Minute, want: true},
		{name: "ended after nine minutes, made without a word on restarting", ran: 9 * time.Minute, want: true},
		{name: "could not be started", policy: container.RestartPolicyDisabled, ran: never, want: true},
		{name: "ended after ten minutes", policy: container.RestartPolicyDisabled, ran: 10 * time.Minute},
		{name: "to be started again after a failure", policy: container.RestartPolicyOnFailure, ran: 9 * time.Minute},
		{name: "of a stack", policy: container.RestartPolicyDisabled, labels: map[string]string{"com.docker.compose.project": "shop"}, ran: 9 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := container.Summary{ID: "id", State: "exited", Status: "Exited (1) 1 hour ago"}
			finished := now.Add(-time.Hour)
			state := container.State{Status: "exited", ExitCode: 1, StartedAt: finished.Add(-tc.ran).Format(time.RFC3339Nano), FinishedAt: finished.Format(time.RFC3339Nano)}
			if tc.ran == never {
				row.State, row.Status = "created", "Created"
				state = container.State{Status: "created", ExitCode: 128, Error: portTaken, StartedAt: time.Time{}.Format(time.RFC3339Nano), FinishedAt: time.Time{}.Format(time.RFC3339Nano)}
			}
			docker := &fakeContainers{states: map[string]container.State{"id": state}, policy: tc.policy, labels: tc.labels}
			got, err := JudgeContainers(context.Background(), openMigratedDB(t), docker, []container.Summary{row}, now)
			if err != nil || len(got) != 1 || got[0].Trouble != TroubleFailed {
				t.Fatalf("%+v, %v", got, err)
			}
			if got[0].OneOff != tc.want {
				t.Errorf("one-off %v, want %v", got[0].OneOff, tc.want)
			}
		})
	}

	// Not known is not harmless.
	list := []container.Summary{{ID: "id", State: "exited", Status: "Exited (1) 1 hour ago"}}
	if got, err := JudgeContainers(context.Background(), openMigratedDB(t), &fakeContainers{}, list, now); err != nil || len(got) != 1 || got[0].OneOff {
		t.Errorf("not to be inspected: %+v, %v", got, err)
	}
}

// What runs, and what ended with 0, is asked nothing more: the list is read
// every few seconds, and most of it is that.
func TestOnlyWhatMayHaveFailedIsInspected(t *testing.T) {
	docker := &fakeContainers{states: map[string]container.State{"bad": {ExitCode: 1}, "new": {}}}
	list := []container.Summary{
		{ID: "up", State: "running", Status: "Up 2 hours"},
		{ID: "ill", State: "running", Status: "Up 2 hours (unhealthy)"},
		{ID: "job", State: "exited", Status: "Exited (0) 2 hours ago"},
		{ID: "new", State: "created", Status: "Created"},
		{ID: "bad", State: "exited", Status: "Exited (1) 2 hours ago"},
	}
	if _, err := JudgeContainers(context.Background(), openMigratedDB(t), docker, list, time.Now()); err != nil {
		t.Fatal(err)
	}
	slices.Sort(docker.asked)
	if want := []string{"bad", "new"}; !reflect.DeepEqual(docker.asked, want) {
		t.Errorf("inspected %v, want %v", docker.asked, want)
	}
}

// Docker lists a container whose start waits on a share that is gone, and
// answers no question about it. The others are still judged, and so is it, by
// what the list and the record say.
func TestAContainerThatDoesNotAnswerHidesNoOther(t *testing.T) {
	prev := inspectTimeout
	inspectTimeout = 50 * time.Millisecond
	t.Cleanup(func() { inspectTimeout = prev })

	now := time.Now()
	db := openMigratedDB(t)
	recordEvent(t, db, "stuck", "die", now.Add(-time.Hour))
	// This one keeps failing, whatever it is that starts it again after an end
	// with 0.
	recordEvent(t, db, "stuck-loop", "start", now.Add(-17*time.Minute-time.Second))
	recordEvent(t, db, "stuck-loop", "die", now.Add(-17*time.Minute), 0)
	for _, ago := range []time.Duration{13 * time.Minute, 9 * time.Minute, 5 * time.Minute} {
		recordEvent(t, db, "stuck-loop", "die", now.Add(-ago), 1)
	}
	docker := &fakeContainers{states: map[string]container.State{
		"other": {Status: "exited", ExitCode: 3, FinishedAt: now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)},
	}}
	list := []container.Summary{
		{ID: "stuck", State: "exited", Status: "Exited (2) 1 hour ago"},
		{ID: "stuck-loop", State: "running", Status: "Up 5 minutes"},
		{ID: "other", State: "exited", Status: "Exited (3) 1 hour ago"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := JudgeContainers(ctx, db, docker, list, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Code != 2 || got[0].Trouble != TroubleFailed || got[1].Trouble != TroubleRestarting || got[2].Code != 3 || got[2].Trouble != TroubleFailed {
		t.Errorf("%+v", got)
	}
	if !slices.Contains(docker.asked, "stuck-loop") {
		t.Error("what starts the one that loops was not asked, so this shows nothing")
	}
}

// A share that is off can hold up the start of every container on it, and
// Docker describes none of them for as long. They cost a page one second
// between them, and Docker is asked about all the others in it: which of them
// somebody stopped, and which could not be started, is not left to who was asked
// about first.
func TestContainersDockerCannotDescribeHideNoOther(t *testing.T) {
	for _, stuck := range []int{4, 12, 20} {
		t.Run(fmt.Sprintf("%d of them", stuck), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				db := openMigratedDB(t)
				docker := &fakeContainers{states: map[string]container.State{"unstarted": {Status: "created", ExitCode: 128, Error: portTaken}}}
				list := []container.Summary{stoppedContainer(t, db, docker, "first")}
				for i := range stuck {
					list = append(list, container.Summary{ID: fmt.Sprintf("stuck%d", i), State: "exited", Status: "Exited (255) 2 hours ago"})
				}
				list = append(list, stoppedContainer(t, db, docker, "last"), container.Summary{ID: "unstarted", State: "created", Status: "Created"})

				began := time.Now()
				stopped, startFailed := RequestedStops(context.Background(), db, docker, list)
				if took := time.Since(began); took > time.Second {
					t.Errorf("took %v", took)
				}
				if !stopped["first"] || !stopped["last"] || stopped["stuck0"] {
					t.Errorf("stopped on request: %v, want the first and the last", stopped)
				}
				if !startFailed["unstarted"] {
					t.Error("one that could not be started is not told")
				}
				if len(docker.asked) != len(list) {
					t.Errorf("Docker was asked about %d of %d", len(docker.asked), len(list))
				}
				if docker.atOnce > 8 {
					t.Errorf("asked Docker %d questions at once", docker.atOnce)
				}
			})
		})
	}
}

// The time a page gives it can run out all the same, and what was judged by
// then is true.
func TestRequestedStopsKeepsWhatWasJudgedInTime(t *testing.T) {
	prev := inspectTimeout
	inspectTimeout = time.Minute
	t.Cleanup(func() { inspectTimeout = prev })

	db := openMigratedDB(t)
	docker := &fakeContainers{states: map[string]container.State{"unstarted": {Status: "created", ExitCode: 128, Error: portTaken}}}
	list := []container.Summary{
		stoppedContainer(t, db, docker, "first"),
		{ID: "stuck", State: "exited", Status: "Exited (1) 2 hours ago"},
		{ID: "unstarted", State: "created", Status: "Created"},
		stoppedContainer(t, db, docker, "last"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	stopped, startFailed := RequestedStops(ctx, db, docker, list)
	if !stopped["first"] || !stopped["last"] || stopped["stuck"] || stopped["unstarted"] {
		t.Errorf("stopped on request: %v, want the first and the last", stopped)
	}
	if !startFailed["unstarted"] || startFailed["stuck"] || startFailed["first"] {
		t.Errorf("start failed: %v, want the one that was made and could not be started", startFailed)
	}
}

// stoppedContainer is one that ended with 137 on docker stop an hour ago.
func stoppedContainer(t *testing.T, db *sql.DB, docker *fakeContainers, id string) container.Summary {
	t.Helper()
	finished := time.Now().Add(-time.Hour)
	started := finished.Add(-time.Hour)
	recordEvent(t, db, id, "start", started)
	recordEvent(t, db, id, "kill", finished.Add(-time.Second))
	recordEvent(t, db, id, "die", finished, 137)
	docker.states[id] = container.State{Status: "exited", ExitCode: 137, StartedAt: started.UTC().Format(time.RFC3339Nano), FinishedAt: finished.UTC().Format(time.RFC3339Nano)}
	return container.Summary{ID: id, State: "exited", Status: "Exited (137) About an hour ago"}
}

// Not read is not "nothing is wrong", nor "somebody stopped it". The limits are
// the pages' own: Docker's second is over long before the caller's time is.
func TestWhatDockerDoesNotDescribeIsNotJudged(t *testing.T) {
	type before = func(time.Duration) time.Time
	for _, tc := range []struct {
		name          string
		state, status string
		record        func(t *testing.T, db *sql.DB, ago before)
	}{
		{name: "made, and perhaps not to be started", state: "created", status: "Created"},
		{
			name: "stopped, and perhaps not to be started again", state: "exited", status: "Exited (137) About an hour ago",
			record: func(t *testing.T, db *sql.DB, ago before) {
				recordEvent(t, db, "stuck", "start", ago(2*time.Hour))
				recordEvent(t, db, "stuck", "kill", ago(time.Hour+time.Second))
				recordEvent(t, db, "stuck", "die", ago(time.Hour), 137)
			},
		},
		{name: "stopped, by its code alone", state: "exited", status: "Exited (143) 2 months ago"},
		{
			name: "ends with 0 over and over, and is started by who knows what", state: "running", status: "Up 2 seconds",
			record: func(t *testing.T, db *sql.DB, ago before) {
				for _, at := range []time.Duration{20 * time.Minute, 15 * time.Minute, 10 * time.Minute, 5 * time.Minute} {
					recordEvent(t, db, "stuck", "start", ago(at+8*time.Second))
					recordEvent(t, db, "stuck", "die", ago(at), 0)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				ago := func(d time.Duration) time.Time { return now.Add(-d) }
				db := openMigratedDB(t)
				if tc.record != nil {
					tc.record(t, db, ago)
				}
				docker := &fakeContainers{states: map[string]container.State{"other": {Status: "exited", ExitCode: 3, FinishedAt: ago(time.Hour).UTC().Format(time.RFC3339Nano)}}}
				ctx, cancel := context.WithTimeout(context.Background(), requestedStopsTimeout)
				defer cancel()
				got, err := JudgeContainers(ctx, db, docker, []container.Summary{
					{ID: "stuck", Names: []string{"/nextcloud"}, State: tc.state, Status: tc.status},
					{ID: "other", State: "exited", Status: "Exited (3) About an hour ago"},
				}, now)
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "nextcloud") || ctx.Err() != nil {
					t.Errorf("error %v, the caller's time %v; want Docker's second to have run out for nextcloud", err, ctx.Err())
				}
				if len(got) != 1 || got[0].ID != "other" || got[0].Trouble != TroubleFailed {
					t.Errorf("%+v, want the verdict on the other one", got)
				}
			})
		})
	}
}

// What Docker says is an answer, that it has no such container or cannot
// describe it as well: one it refuses for good must not keep what is known of
// all the others from being settled. Only silence leaves one open. It is the
// Docker client's own errors that tell them apart.
func TestOnlySilenceLeavesAContainerOpen(t *testing.T) {
	prev := inspectTimeout
	t.Cleanup(func() { inspectTimeout = prev })
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.47")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/gone/json"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"No such container: gone"}`))
		case strings.HasSuffix(r.URL.Path, "/broken/json"):
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"RWLayer of container broken is unexpectedly nil"}`))
		case strings.HasSuffix(r.URL.Path, "/silent/json"):
			<-r.Context().Done()
		}
	}))
	defer engine.Close()
	client, err := docker.NewClient("tcp://" + strings.TrimPrefix(engine.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	db := openMigratedDB(t)
	// made is the error for a container that Docker lists as created.
	made := func(id string, limit time.Duration) error {
		t.Helper()
		inspectTimeout = limit
		got, err := JudgeContainers(context.Background(), db, client, []container.Summary{{ID: id, State: "created", Status: "Created"}}, time.Now())
		if len(got) != 0 {
			t.Errorf("%s: %+v, of which nothing is known", id, got)
		}
		return err
	}
	const plenty = 30 * time.Second // for a busy machine: these are answered at once
	for _, id := range []string{"gone", "broken"} {
		if err := made(id, plenty); err != nil {
			t.Errorf("%s: %v, which Docker has answered", id, err)
		}
	}
	if err := made("silent", 100*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("silent: %v, want that it took too long", err)
	}
	engine.Close()
	if err := made("gone", plenty); err == nil {
		t.Error("Docker has gone away since the list was read, and there is no error")
	}
}

// The caller can run out of time as well, and the record be unreadable: that is
// an error too, and not an answer with nothing in it.
func TestWhatCannotBeReadIsAnError(t *testing.T) {
	db := openMigratedDB(t)
	docker := &fakeContainers{}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	got, err := JudgeContainers(ctx, db, docker, []container.Summary{{ID: "stuck", State: "exited", Status: "Exited (1) 1 hour ago"}}, time.Now())
	if !errors.Is(err, context.DeadlineExceeded) || len(docker.asked) != 1 {
		t.Errorf("out of time after %d inspects: %+v, %v", len(docker.asked), got, err)
	}

	db.Close()
	if got, err := JudgeContainers(context.Background(), db, &fakeContainers{}, nil, time.Now()); err == nil {
		t.Errorf("no database: %+v and no error", got)
	}
}

// A page asks again every few seconds, for as long as Docker is silent. What
// else goes wrong is worth a line each time.
func TestAPageThatCannotTellSaysSoQuietly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := openMigratedDB(t)
		var logs bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil))) // from info up, as the panel logs
		defer slog.SetDefault(prev)

		list := []container.Summary{{ID: "stuck", State: "created", Status: "Created"}}
		if stopped, startFailed := RequestedStops(context.Background(), db, &fakeContainers{}, list); stopped["stuck"] || startFailed["stuck"] || logs.Len() != 0 {
			t.Errorf("stopped %v, start failed %v, logged %q", stopped, startFailed, logs.String())
		}
		db.Close()
		if RequestedStops(context.Background(), db, &fakeContainers{}, list); !strings.Contains(logs.String(), "level=WARN") {
			t.Errorf("no database: logged %q", logs.String())
		}
	})
}

// The operator's own rule counts every end nobody asked for, whatever its code.
func TestRecentCrashTimes(t *testing.T) {
	db := openMigratedDB(t)
	now := time.Now()
	at := func(seconds int) time.Time { return now.Add(-time.Duration(seconds) * time.Second) }
	recordEvent(t, db, "web", "die", at(50), 0)
	for _, ev := range []struct {
		id, typ string
		ago     int
	}{
		{"web", "start", 900}, {"web", "die", 650}, // before the window, in the minute that is read for its kills
		{"web", "start", 649}, {"web", "die", 500},
		{"web", "start", 499}, {"web", "kill", 401}, {"web", "stop", 400}, {"web", "die", 400}, // docker restart
		{"web", "start", 399}, {"db", "die", 350}, {"web", "die", 300},
		// docker stop --timeout 120, obeyed after a hundred seconds.
		{"web", "start", 299}, {"web", "kill", 200}, {"web", "stop", 100}, {"web", "die", 100}, {"web", "start", 60},
	} {
		recordEvent(t, db, ev.id, ev.typ, at(ev.ago))
	}
	got, err := RecentCrashTimes(db, "web", 600)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{at(500).UnixMilli(), at(300).UnixMilli(), at(50).UnixMilli()}; !reflect.DeepEqual(got, want) {
		t.Errorf("crashes %v, want %v", got, want)
	}
}
