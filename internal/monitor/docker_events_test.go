package monitor

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/docker/docker/api/types/events"
	timetypes "github.com/docker/docker/api/types/time"
	_ "modernc.org/sqlite"
)

func TestParseDockerEvent_Lifecycle(t *testing.T) {
	cases := []struct {
		name string
		in   events.Message
		want *ContainerEvent
	}{
		{
			"start",
			events.Message{
				Type: events.ContainerEventType, Action: "start",
				Time: 1714742400, TimeNano: 1714742400_000_000_000,
				Actor: events.Actor{ID: "abc", Attributes: map[string]string{"name": "nginx-app"}},
			},
			&ContainerEvent{ContainerID: "abc", ContainerName: "nginx-app", TS: 1714742400000, EventType: "start"},
		},
		{
			"die with exit code",
			events.Message{
				Type: events.ContainerEventType, Action: "die",
				Time: 1714742500, TimeNano: 1714742500_000_000_000,
				Actor: events.Actor{ID: "abc", Attributes: map[string]string{"name": "nginx-app", "exitCode": "137"}},
			},
			&ContainerEvent{ContainerID: "abc", ContainerName: "nginx-app", TS: 1714742500000, EventType: "die", ExitCode: ptrInt(137)},
		},
		{
			"oom",
			events.Message{
				Type: events.ContainerEventType, Action: "oom",
				Time: 1714742600, TimeNano: 1714742600_000_000_000,
				Actor: events.Actor{ID: "abc", Attributes: map[string]string{"name": "nginx-app"}},
			},
			&ContainerEvent{ContainerID: "abc", ContainerName: "nginx-app", TS: 1714742600000, EventType: "oom"},
		},
		{
			"healthy from health_status:healthy",
			events.Message{
				Type: events.ContainerEventType, Action: "health_status: healthy",
				Time: 1714742700, TimeNano: 1714742700_000_000_000,
				Actor: events.Actor{ID: "abc", Attributes: map[string]string{"name": "nginx-app"}},
			},
			&ContainerEvent{ContainerID: "abc", ContainerName: "nginx-app", TS: 1714742700000, EventType: "healthy"},
		},
		{
			"unhealthy",
			events.Message{
				Type: events.ContainerEventType, Action: "health_status: unhealthy",
				Time: 1714742800, TimeNano: 1714742800_000_000_000,
				Actor: events.Actor{ID: "abc", Attributes: map[string]string{"name": "nginx-app"}},
			},
			&ContainerEvent{ContainerID: "abc", ContainerName: "nginx-app", TS: 1714742800000, EventType: "unhealthy"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := parseDockerEvent(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestParseDockerEvent_UnknownActionDropped(t *testing.T) {
	got := parseDockerEvent(events.Message{
		Type: events.ContainerEventType, Action: "exec_create: ls",
		Actor: events.Actor{ID: "x"},
	})
	if got != nil {
		t.Errorf("expected nil for unknown action, got %+v", got)
	}
}

func TestParseDockerEvent_NonContainerTypeDropped(t *testing.T) {
	got := parseDockerEvent(events.Message{Type: events.ImageEventType, Action: "pull"})
	if got != nil {
		t.Errorf("expected nil for non-container event, got %+v", got)
	}
}

func ptrInt(n int) *int { return &n }

type fakeEventsClient struct {
	msgs chan events.Message
	errs chan error
}

func (f *fakeEventsClient) Events(ctx context.Context, _ events.ListOptions) (<-chan events.Message, <-chan error) {
	return f.msgs, f.errs
}

type fakeDispatcher struct {
	mu  sync.Mutex
	got []*ContainerEvent
}

func (d *fakeDispatcher) Dispatch(_ context.Context, ev *ContainerEvent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.got = append(d.got, ev)
}

func openTestDBForEvents(t *testing.T) *sql.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, _ := sql.Open("sqlite", dbPath)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	db.Exec(`CREATE TABLE container_events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		container_id TEXT NOT NULL, container_name TEXT NOT NULL,
		ts INTEGER NOT NULL, event_type TEXT NOT NULL,
		exit_code INTEGER, detail TEXT)`)
	return db
}

func TestStreamOnce_PersistsAndDispatches(t *testing.T) {
	db := openTestDBForEvents(t)
	fc := &fakeEventsClient{msgs: make(chan events.Message, 4), errs: make(chan error, 1)}
	disp := &fakeDispatcher{}

	go func() {
		fc.msgs <- events.Message{
			Type: events.ContainerEventType, Action: "start",
			Time: 1714742400, TimeNano: 1714742400_000_000_000,
			Actor: events.Actor{ID: "a", Attributes: map[string]string{"name": "x"}},
		}
		fc.msgs <- events.Message{
			Type: events.ContainerEventType, Action: "die",
			Time: 1714742410, TimeNano: 1714742410_000_000_000,
			Actor: events.Actor{ID: "a", Attributes: map[string]string{"name": "x", "exitCode": "0"}},
		}
		// Both msgs/errs channels are buffered, so without a sync point
		// streamOnce's select can race between picking the next msg vs
		// returning EOF. Wait until the dispatcher records both events
		// before signalling stream end.
		for {
			disp.mu.Lock()
			n := len(disp.got)
			disp.mu.Unlock()
			if n >= 2 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		fc.errs <- io.EOF
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = streamOnce(ctx, db, fc, disp)

	var n int
	db.QueryRow(`SELECT COUNT(*) FROM container_events`).Scan(&n)
	if n != 2 {
		t.Errorf("persisted: got %d, want 2", n)
	}
	disp.mu.Lock()
	dispatched := len(disp.got)
	disp.mu.Unlock()
	if dispatched != 2 {
		t.Errorf("dispatched: got %d, want 2", dispatched)
	}
}

// scriptedEventsClient produces a different (msgs, errs) pair per call to
// Events(), driven by a per-connection callback. This lets a single
// runEventsListener loop see distinct stream lifetimes (e.g. healthy stream,
// then immediate EOF) without sharing channels across reconnects.
type scriptedEventsClient struct {
	scripts []func(msgs chan<- events.Message, errs chan<- error)
	calls   atomic.Int32
}

func (s *scriptedEventsClient) Events(ctx context.Context, _ events.ListOptions) (<-chan events.Message, <-chan error) {
	msgs := make(chan events.Message, 4)
	errs := make(chan error, 1)
	idx := int(s.calls.Add(1) - 1)
	if idx >= len(s.scripts) {
		// No more scripted behavior — block until ctx ends, then EOF.
		go func() {
			<-ctx.Done()
			errs <- io.EOF
		}()
		return msgs, errs
	}
	go s.scripts[idx](msgs, errs)
	return msgs, errs
}

func TestRunEventsListener_BackoffResetsAfterSuccess(t *testing.T) {
	// Override tunables so the test runs in well under a second. The reset
	// threshold is 100ms — far above any scheduling jitter we expect on CI
	// — and the initial backoff is 40ms so a "reset" reconnect completes
	// quickly while a doubled one is later by more than that jitter.
	prevInitial, prevMax, prevThreshold := eventsListenerInitialBackoff, eventsListenerMaxBackoff, eventsListenerSuccessThreshold
	eventsListenerInitialBackoff = 40 * time.Millisecond
	eventsListenerMaxBackoff = 200 * time.Millisecond
	eventsListenerSuccessThreshold = 100 * time.Millisecond
	t.Cleanup(func() {
		eventsListenerInitialBackoff = prevInitial
		eventsListenerMaxBackoff = prevMax
		eventsListenerSuccessThreshold = prevThreshold
	})

	db := openTestDBForEvents(t)

	// Record the wall-clock time at which Events() is called for each
	// reconnect. The gap between call N and call N+1 = (stream N run-time)
	// + (sleep before reconnect). The healthy stream (call 1) resets the
	// backoff to 40ms, so the short one after it is followed by a sleep of
	// 80ms; without the reset it is one of 160ms.
	var callTimesMu sync.Mutex
	var callTimes []time.Time
	recordCall := func() {
		callTimesMu.Lock()
		callTimes = append(callTimes, time.Now())
		callTimesMu.Unlock()
	}

	healthyStream := func(msgs chan<- events.Message, errs chan<- error) {
		recordCall()
		msgs <- events.Message{
			Type: events.ContainerEventType, Action: "start",
			Time: 1714742400, TimeNano: 1714742400_000_000_000,
			Actor: events.Actor{ID: "a", Attributes: map[string]string{"name": "x"}},
		}
		// Stay "up" longer than the success threshold.
		time.Sleep(150 * time.Millisecond)
		errs <- io.EOF
	}
	immediateEOF := func(_ chan<- events.Message, errs chan<- error) {
		recordCall()
		errs <- io.EOF
	}

	sc := &scriptedEventsClient{
		scripts: []func(chan<- events.Message, chan<- error){
			immediateEOF,  // call 0: short stream — backoff doubles to 80ms
			healthyStream, // call 1: long stream (≥ 100ms) — backoff resets after this
			immediateEOF,  // call 2: short stream after healthy one — sleep should be 80ms
			immediateEOF,  // call 3: stop here
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		runEventsListener(ctx, db, sc, nil)
		close(done)
	}()

	// Wait for 4 Events() calls to have written down their time, or for the
	// deadline: the call itself is counted before its script gets to run.
	recorded := func() []time.Time {
		callTimesMu.Lock()
		defer callTimesMu.Unlock()
		return append([]time.Time(nil), callTimes...)
	}
	deadline := time.Now().Add(8 * time.Second)
	for len(recorded()) < 4 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	snapshot := recorded()
	if len(snapshot) < 4 {
		t.Fatalf("expected ≥ 4 Events() calls, got %d", len(snapshot))
	}

	// A sleep is never shorter than asked for, so a gap under 160ms is proof of
	// the reset, and the 80ms above what it takes is slack for the scheduler.
	gapAfterHealthy := snapshot[3].Sub(snapshot[2])
	if gapAfterHealthy >= 160*time.Millisecond {
		t.Errorf("backoff did not reset: gap after healthy stream = %v, want about 80ms", gapAfterHealthy)
	}
}

// panickingDispatcher panics on its first Dispatch call, then records all
// subsequent events. Used to verify safeDispatch isolates the panic.
type panickingDispatcher struct {
	mu    sync.Mutex
	calls int
	got   []*ContainerEvent
}

func (d *panickingDispatcher) Dispatch(_ context.Context, ev *ContainerEvent) {
	d.mu.Lock()
	d.calls++
	calls := d.calls
	d.mu.Unlock()
	if calls == 1 {
		panic("synthetic dispatcher panic")
	}
	d.mu.Lock()
	d.got = append(d.got, ev)
	d.mu.Unlock()
}

func (d *panickingDispatcher) snapshot() (int, []*ContainerEvent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls, append([]*ContainerEvent(nil), d.got...)
}

func TestStreamOnce_DispatcherPanicDoesNotKillListener(t *testing.T) {
	db := openTestDBForEvents(t)
	fc := &fakeEventsClient{msgs: make(chan events.Message, 4), errs: make(chan error, 1)}
	disp := &panickingDispatcher{}

	go func() {
		fc.msgs <- events.Message{
			Type: events.ContainerEventType, Action: "start",
			Time: 1714742400, TimeNano: 1714742400_000_000_000,
			Actor: events.Actor{ID: "a", Attributes: map[string]string{"name": "x"}},
		}
		fc.msgs <- events.Message{
			Type: events.ContainerEventType, Action: "die",
			Time: 1714742410, TimeNano: 1714742410_000_000_000,
			Actor: events.Actor{ID: "a", Attributes: map[string]string{"name": "x", "exitCode": "1"}},
		}
		// Block EOF until streamOnce has actually delivered both messages
		// to the dispatcher; otherwise the select can race between picking
		// the next msg vs returning EOF (both channels are buffered).
		for {
			calls, _ := disp.snapshot()
			if calls >= 2 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		fc.errs <- io.EOF
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// If the panic propagates, this call would panic and fail the test.
	err := streamOnce(ctx, db, fc, disp)
	if err != io.EOF {
		t.Errorf("expected io.EOF after stream end, got %v", err)
	}

	calls, got := disp.snapshot()
	if calls != 2 {
		t.Errorf("dispatcher called %d times, want 2", calls)
	}
	// First call panicked → not recorded. Second call should be recorded.
	if len(got) != 1 {
		t.Fatalf("expected 1 recorded event after panic recovery, got %d", len(got))
	}
	if got[0].EventType != "die" {
		t.Errorf("recorded event type = %q, want %q", got[0].EventType, "die")
	}

	// Both events should still have been persisted (persistence runs before
	// dispatch, so the panic doesn't affect the DB row).
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM container_events`).Scan(&n)
	if n != 2 {
		t.Errorf("persisted: got %d, want 2", n)
	}
}

// keepingDaemon is the daemon's side of an events stream: given Since, it
// first sends what it has kept from that moment on, the moment included. Its
// streams end there.
type keepingDaemon struct {
	kept  []events.Message
	since []time.Time // what each connection asked for
}

func (d *keepingDaemon) Events(ctx context.Context, opts events.ListOptions) (<-chan events.Message, <-chan error) {
	msgs, errs := make(chan events.Message), make(chan error, 1)
	var send []events.Message
	if opts.Since != "" {
		// As the SDK and the daemon read it between them.
		ts, err := timetypes.GetTimestamp(opts.Since, time.Now())
		sec, nsec, perr := timetypes.ParseTimestamps(ts, 0)
		if err != nil || perr != nil {
			errs <- errors.Join(err, perr)
			return msgs, errs
		}
		since := time.Unix(sec, nsec)
		d.since = append(d.since, since)
		for _, m := range d.kept {
			if m.TimeNano >= since.UnixNano() {
				send = append(send, m)
			}
		}
	}
	go func() {
		for _, m := range send {
			select {
			case msgs <- m:
			case <-ctx.Done():
				return
			}
		}
		errs <- io.EOF
	}()
	return msgs, errs
}

func containerEvent(action events.Action, at time.Time) events.Message {
	return events.Message{
		Type: events.ContainerEventType, Action: action, Time: at.Unix(), TimeNano: at.UnixNano(),
		Actor: events.Actor{ID: "a", Attributes: map[string]string{"name": "web"}},
	}
}

func storedEvents(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT event_type FROM container_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var typ string
		if err := rows.Scan(&typ); err != nil {
			t.Fatal(err)
		}
		out = append(out, typ)
	}
	return out
}

func (d *fakeDispatcher) types() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, ev := range d.got {
		out = append(out, ev.EventType)
	}
	return out
}

// Whatever happened between two connections, the panel's own restart
// included, was never recorded: a container somebody stopped in that time had
// no kill beside its exit, and one that crashed in it raised no alert.
func TestEventsLostWhileAwayAreReadBack(t *testing.T) {
	db := openTestDBForEvents(t)
	disp := &fakeDispatcher{}
	at := time.Now().Add(-10 * time.Minute)
	daemon := &keepingDaemon{kept: []events.Message{containerEvent("start", at)}}
	if err := streamOnce(context.Background(), db, daemon, disp); err != io.EOF {
		t.Fatalf("first connection: %v", err)
	}
	daemon.kept = append(daemon.kept, containerEvent("kill", at.Add(time.Minute)), containerEvent("die", at.Add(time.Minute+80*time.Millisecond)))
	if err := streamOnce(context.Background(), db, daemon, disp); err != io.EOF {
		t.Fatalf("second connection: %v", err)
	}

	want := []string{"start", "kill", "die"}
	if got := storedEvents(t, db); !reflect.DeepEqual(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
	if got := disp.types(); !reflect.DeepEqual(got, want) {
		t.Errorf("dispatched %v, want %v", got, want)
	}
}

// The daemon sends the moment asked for as well, and the panel knows events to
// the millisecond: what it has already is no news to the operator's rules.
func TestReplayedEventsAreNotStoredOrDispatchedTwice(t *testing.T) {
	db := openTestDBForEvents(t)
	disp := &fakeDispatcher{}
	at := time.Now().Add(-10 * time.Minute).Truncate(time.Millisecond)
	daemon := &keepingDaemon{kept: []events.Message{containerEvent("kill", at.Add(-time.Second)), containerEvent("stop", at.Add(200*time.Microsecond))}}
	for range 2 {
		if err := streamOnce(context.Background(), db, daemon, disp); err != io.EOF {
			t.Fatal(err)
		}
	}
	// The end came in the same millisecond, just after the connection broke.
	daemon.kept = append(daemon.kept, containerEvent("die", at.Add(700*time.Microsecond)))
	for range 2 {
		if err := streamOnce(context.Background(), db, daemon, disp); err != io.EOF {
			t.Fatal(err)
		}
	}

	want := []string{"kill", "stop", "die"}
	if got := storedEvents(t, db); !reflect.DeepEqual(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
	if got := disp.types(); !reflect.DeepEqual(got, want) {
		t.Errorf("dispatched %v, want %v", got, want)
	}
}

// A disk that is full refuses the record. What happened is news all the same,
// and that is when the operator's rules are wanted.
func TestAnEventThatCannotBeWrittenIsStillDispatched(t *testing.T) {
	db := openTestDBForEvents(t)
	if _, err := db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON container_events BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`); err != nil {
		t.Fatal(err)
	}
	disp := &fakeDispatcher{}
	daemon := &keepingDaemon{kept: []events.Message{containerEvent("die", time.Now().Add(-time.Minute))}}
	if err := streamOnce(context.Background(), db, daemon, disp); err != io.EOF {
		t.Fatal(err)
	}
	if got := storedEvents(t, db); len(got) != 0 {
		t.Fatalf("stored %v in a table that refuses it", got)
	}
	if got, want := disp.types(), []string{"die"}; !reflect.DeepEqual(got, want) {
		t.Errorf("dispatched %v, want %v", got, want)
	}
}

// Events of hours ago would raise the operator's own alerts for what is long
// over, so a panel that was off for longer reads back a quarter of an hour.
func TestTheListenerReadsBackFifteenMinutesAtMost(t *testing.T) {
	for name, newest := range map[string]time.Duration{"recorded two minutes ago": 2 * time.Minute, "recorded three hours ago": 3 * time.Hour, "nothing recorded": 0} {
		db := openTestDBForEvents(t)
		now := time.Now()
		want := now.Add(-15 * time.Minute)
		if newest > 0 {
			persistEvent(db, &ContainerEvent{ContainerID: "a", ContainerName: "web", TS: now.Add(-newest).UnixMilli(), EventType: "start"})
			if newest < 15*time.Minute {
				want = now.Add(-newest)
			}
		}
		daemon := &keepingDaemon{}
		if err := streamOnce(context.Background(), db, daemon, nil); err != io.EOF {
			t.Fatal(err)
		}
		if len(daemon.since) != 1 || daemon.since[0].Sub(want).Abs() > 5*time.Second {
			t.Errorf("%s: asked for events since %v, want %v", name, daemon.since, want)
		}
	}
}
