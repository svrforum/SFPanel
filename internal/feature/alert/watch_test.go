package alert

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/cluster"
	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/feature/alert/channels"
	"github.com/svrforum/SFPanel/internal/notify"
)

var watchStart = time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)

// memStore is a connectionStore that counts what is written to it.
type memStore struct {
	conn   *notify.Connection
	state  notify.State
	writes int
	broken bool
}

func (s *memStore) AlertConnection() (*notify.Connection, error) {
	if s.conn == nil {
		return nil, nil
	}
	c := *s.conn
	return &c, nil
}
func (s *memStore) PutAlertConnection(c notify.Connection) error { s.conn = &c; return nil }
func (s *memStore) DeleteAlertConnection() error                 { s.conn = nil; return nil }
func (s *memStore) AlertState() (notify.State, error) {
	if s.state.Connection != s.conn.ID {
		return notify.State{Connection: s.conn.ID}, nil
	}
	return s.state, nil
}
func (s *memStore) PutAlertState(st notify.State) error {
	if s.broken {
		return errors.New("no leader")
	}
	s.writes++
	s.state = st
	return nil
}
func (s *memStore) UpdateAlertState(change func(*notify.State)) error {
	st, _ := s.AlertState()
	change(&st)
	return s.PutAlertState(st)
}
func (s *memStore) AlertSender() (string, string, int) { return "m1", "m1", 3 }

// world is a cluster of servers as the test says, with one watch on it.
type world struct {
	t     *testing.T
	now   time.Time
	store *memStore
	at    place
	id    string
	cut   bool // it leads, and the others do not know it any more
	alone bool // nobody leads
	said  bool
	// servers and answer say what is there at a moment.
	servers func(now time.Time) []watched
	answer  func(now time.Time, id string) (*notify.Report, bool, error)
	refuse  func(m channels.Message) error

	w        *Watch
	sent     []channels.Message
	attempts []time.Duration
}

func (w *world) Stand() (connectionStore, place) { return w.store, w.at }
func (w *world) Leads() bool                     { return !w.cut }
func (w *world) Servers(now time.Time) []watched { return w.servers(now) }
func (w *world) Leaderless() bool                { return w.alone }
func (w *world) ID() string                      { return w.id }
func (w *world) Name() string                    { return "m1" }
func (w *world) SaidAlone() bool                 { return w.said }
func (w *world) SetSaidAlone(said bool) error    { w.said = said; return nil }
func (w *world) Ask(_ context.Context, id string) (*notify.Report, bool, error) {
	return w.answer(w.now, id)
}

func watchedServer(id string, heard bool) watched {
	return watched{Server: notify.Server{ID: id, Name: id, Heard: heard}}
}

// newWorld is a leader with a server n1 that has a full disk.
func newWorld(t *testing.T) *world {
	w := &world{t: t, now: watchStart, id: "m1", at: place{leader: true, caughtUp: true}}
	w.store = &memStore{conn: &notify.Connection{ID: "c1", Kind: notify.ViaTelegram, ChatID: "1", Lang: langEnglish, FirstAt: watchStart.Add(-24 * time.Hour), UpdatedAt: watchStart.Add(-time.Hour)}}
	w.servers = func(time.Time) []watched { return []watched{watchedServer("m1", true), watchedServer("n1", true)} }
	w.answer = func(now time.Time, id string) (*notify.Report, bool, error) {
		rep := notify.NewReport(now)
		if id == "n1" {
			rep.Problems = []notify.Item{{Kind: notify.KindDiskFull, Subject: "/data", Level: notify.LevelProblem, Since: watchStart}}
		}
		return &rep, false, nil
	}
	w.watch()
	return w
}

// watch puts a new watch in the place of the one there was: another leader, or
// the panel started again.
func (w *world) watch() {
	w.w = &Watch{env: w, now: func() time.Time { return w.now }, send: func(_ context.Context, conn *notify.Connection, m channels.Message) error {
		w.attempts = append(w.attempts, w.now.Sub(watchStart))
		if w.refuse != nil {
			if err := w.refuse(m); err != nil {
				return err
			}
		}
		w.sent = append(w.sent, m)
		return nil
	}}
}

func (w *world) run(d time.Duration) *world {
	w.t.Helper()
	for end := w.now.Add(d); w.now.Before(end); w.now = w.now.Add(watchEvery) {
		w.w.round(context.Background())
	}
	return w
}

func (w *world) want(lines ...string) {
	w.t.Helper()
	var got []string
	for _, m := range w.sent {
		sound := ""
		if m.Silent {
			sound = " (silent)"
		}
		got = append(got, strings.Join(m.Lines, " | ")+sound)
	}
	if !slices.Equal(got, lines) {
		w.t.Errorf("sent\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(lines, "\n  "))
	}
}

const diskLine = "`n1` · `/data` · The disk is full"

func TestWatch_TellsOnceAndWritesItDownOnce(t *testing.T) {
	w := newWorld(t)
	w.run(time.Hour)
	w.want(diskLine)
	if w.store.writes != 1 || len(w.store.state.Sent) != 1 || !w.store.state.LastSentAt.Equal(watchStart) {
		t.Errorf("%d writes of %+v, want one, of what was sent", w.store.writes, w.store.state)
	}
}

func TestANewLeaderDoesNotSendAgain(t *testing.T) {
	w := newWorld(t)
	w.run(time.Hour)
	w.watch()
	w.run(time.Hour).want(diskLine)
}

// Until it has, the settings page says that nobody sends: a leader of an older
// version never would, and its silence looked like that of a quiet night.
func TestALeaderSaysOnceThatItSends(t *testing.T) {
	w := newWorld(t)
	quiet := func(now time.Time, id string) (*notify.Report, bool, error) {
		rep := notify.NewReport(now)
		return &rep, false, nil
	}
	w.answer = quiet
	w.run(time.Hour).want()
	if w.store.writes != 1 || w.store.state.Keeper != "m1" {
		t.Errorf("%d writes, kept by %q; want one, by m1", w.store.writes, w.store.state.Keeper)
	}
	w.id = "m2" // another one is elected
	w.watch()
	w.run(time.Hour).want()
	if w.store.writes != 2 || w.store.state.Keeper != "m2" {
		t.Errorf("%d writes, kept by %q; want one more, by m2", w.store.writes, w.store.state.Keeper)
	}
}

func TestAFollowerSendsNothing(t *testing.T) {
	w := newWorld(t)
	w.at = place{}
	w.run(time.Hour).want()
	w.at = place{leader: true} // its state may lack what the last leader told
	w.run(time.Hour).want()
	w.at = place{down: true}
	w.run(time.Hour).want()
}

// A leader that was cut off from the others goes on thinking that it leads,
// while another one has taken over and tells the same.
func TestALeaderThatIsCutOffSendsNothing(t *testing.T) {
	w := newWorld(t)
	w.cut = true
	w.run(time.Hour).want()
	if len(w.store.state.Sent) != 0 {
		t.Errorf("and takes for told %+v", w.store.state.Sent)
	}
	w.cut = false
	w.run(time.Minute).want(diskLine + " (for 1 hour)")
}

func TestAStateOfAnOldConnectionIsIgnored(t *testing.T) {
	w := newWorld(t)
	w.run(time.Hour)
	w.store.conn.ID = "c2" // another chat, which has been told nothing
	w.run(time.Hour).want(diskLine, diskLine+" (for 1 hour)")
	w.store.conn = nil
	w.run(time.Hour)
	if len(w.sent) != 2 || w.w.state.Connection != "" {
		t.Errorf("cut, it still has %+v", w.w.state)
	}
}

func TestWatch_WhatCouldNotBeWrittenIsNotSentAgain(t *testing.T) {
	w := newWorld(t)
	w.store.broken = true
	w.run(10 * time.Minute).want(diskLine)
	w.store.broken = false
	w.run(time.Minute).want(diskLine)
	if len(w.store.state.Sent) != 1 {
		t.Errorf("it was never written: %+v", w.store.state)
	}
}

func TestWatch_TellsWhenItIsOver(t *testing.T) {
	w := newWorld(t)
	full := w.answer
	w.answer = func(now time.Time, id string) (*notify.Report, bool, error) {
		if now.Sub(watchStart) >= 10*time.Minute {
			id = "m1" // as empty as the leader's
		}
		return full(now, id)
	}
	w.run(time.Hour).want(diskLine, "`n1` · `/data` · The disk has room again (silent)")
	if at := w.attempts[1]; at != 12*time.Minute {
		t.Errorf("said after %v, want two minutes of answers without it", at)
	}
}

// While another manager led, it wrote what it told. A leader that comes back
// goes by that, and not by what it could not write when it lost the others.
func TestWatch_ALeaderThatComesBackGoesByWhatIsWritten(t *testing.T) {
	w := newWorld(t)
	w.store.broken = true
	w.run(time.Minute).want(diskLine)
	w.at = place{}
	w.run(time.Minute)
	w.store.broken = false
	theirs := notify.Sent{Key: "theirs", Node: "n1", Kind: notify.KindServerOffline, At: w.now}
	w.store.state = notify.State{Connection: "c1", Sent: []notify.Sent{theirs}}
	w.at = place{leader: true, caughtUp: true}
	w.run(time.Minute)
	if !slices.ContainsFunc(w.store.state.Sent, func(s notify.Sent) bool { return s.Key == "theirs" }) {
		t.Errorf("what the other leader told is gone: %+v", w.store.state.Sent)
	}
}

func TestWatch_TriesAgainLessAndLessOften(t *testing.T) {
	w := newWorld(t)
	w.refuse = func(channels.Message) error { return &channels.SendError{Reason: channels.ReasonNetwork} }
	w.run(time.Hour).want()
	want := []time.Duration{0, 30 * time.Second, 90 * time.Second, 210 * time.Second, 510 * time.Second, 1410 * time.Second, 2310 * time.Second, 3210 * time.Second}
	if !slices.Equal(w.attempts, want) {
		t.Errorf("tried at %v, want %v", w.attempts, want)
	}
	f := w.store.state.Failure
	if f == nil || f.Reason != channels.ReasonNetwork || !f.Since.Equal(watchStart) || w.store.writes != 1 {
		t.Errorf("%d writes, the last says %+v, want one that says since when", w.store.writes, f)
	}
	// Another reason is worth another.
	w.refuse = func(channels.Message) error { return &channels.SendError{Reason: channels.ReasonToken} }
	w.run(30 * time.Minute)
	if f := w.store.state.Failure; f.Reason != channels.ReasonToken || w.store.writes != 2 {
		t.Errorf("%d writes, %+v", w.store.writes, f)
	}
	// The operator puts it right: at once.
	w.refuse, w.attempts = nil, nil
	w.store.conn.UpdatedAt = w.now
	at := w.now.Sub(watchStart)
	w.run(time.Minute).want(diskLine + " (for 1 hour)")
	if w.attempts[0] != at || w.store.state.Failure != nil {
		t.Errorf("tried at %v, want %v at once; still failing: %+v", w.attempts, at, w.store.state.Failure)
	}
}

func TestWatch_WaitsAsLongAsItIsToldTo(t *testing.T) {
	w := newWorld(t)
	w.refuse = func(channels.Message) error {
		if w.now.Sub(watchStart) < 10*time.Minute {
			return &channels.SendError{Reason: channels.ReasonRate, RetryAfter: 11 * time.Minute}
		}
		return nil
	}
	w.run(time.Hour).want(diskLine + " (for 11 minutes)")
	if !slices.Equal(w.attempts, []time.Duration{0, 11 * time.Minute}) {
		t.Errorf("tried at %v", w.attempts)
	}
}

// The message with a sound goes out and the other does not: only the other is
// tried again.
func TestWatch_DoesNotRingAgainForTheOtherMessage(t *testing.T) {
	w := newWorld(t)
	w.answer = func(now time.Time, id string) (*notify.Report, bool, error) {
		rep := notify.NewReport(now)
		if id == "n1" {
			rep.Problems = []notify.Item{{Kind: notify.KindDiskFull, Subject: "/data", Level: notify.LevelProblem, Since: watchStart}}
			rep.Sessions = []notify.SessionItem{{ID: "a1b2c3d4e5f6", Title: "api", Reason: "done", Trailing: true, WorkedS: 3600, Since: watchStart.Add(-time.Minute)}}
		}
		return &rep, false, nil
	}
	w.refuse = func(m channels.Message) error {
		if m.Silent && w.now.Sub(watchStart) < 5*time.Minute {
			return &channels.SendError{Reason: channels.ReasonNetwork}
		}
		return nil
	}
	w.run(time.Hour).want(diskLine, "`n1` · `api` · Finished, with a job still running behind it (silent)")
}

func TestWatch_AChatThatMovedIsSaved(t *testing.T) {
	w := newWorld(t)
	send := w.w.send
	w.w.send = func(ctx context.Context, conn *notify.Connection, m channels.Message) error {
		conn.ChatID = "-1009876"
		return send(ctx, conn, m)
	}
	w.run(time.Minute)
	if w.store.conn.ChatID != "-1009876" || w.store.conn.ID != "c1" || len(w.store.state.Sent) != 1 {
		t.Errorf("saved %+v and %+v", w.store.conn, w.store.state)
	}
}

// The operator is on the settings page while a round goes on: what they do
// there is not undone by what the round began with.
func TestWatch_DoesNotUndoWhatTheOperatorDoesMeanwhile(t *testing.T) {
	w := newWorld(t)
	at := watchStart.Add(time.Second)
	send := w.w.send
	w.w.send = func(ctx context.Context, conn *notify.Connection, m channels.Message) error {
		// They switch a kind off and send themselves a test message, which goes
		// out; the round's own does not, under the chat's new ID.
		w.store.conn.Off = []string{notify.KindBackupFailed}
		w.store.state.Connection, w.store.state.LastSentAt, w.store.state.Failure = "c1", at, nil
		conn.ChatID = "-1009876"
		_ = send(ctx, conn, m)
		return &channels.SendError{Reason: channels.ReasonNetwork}
	}
	w.run(watchEvery)
	if c := w.store.conn; c.ChatID != "-1009876" || len(c.Off) != 1 {
		t.Errorf("the connection is %+v, want the new chat and the kind switched off", c)
	}
	if st := w.store.state; !st.LastSentAt.Equal(at) || st.Failure != nil {
		t.Errorf("the state says %v and %+v, want the test message, which was the last to go out", st.LastSentAt, st.Failure)
	}

	// They connect another chat: what the old one was told is not the new one's.
	w = newWorld(t)
	send = w.w.send
	w.w.send = func(ctx context.Context, conn *notify.Connection, m channels.Message) error {
		w.store.conn.ID, w.store.state = "c2", notify.State{Connection: "c2", LastSentAt: at}
		return send(ctx, conn, m)
	}
	w.run(watchEvery)
	if st := w.store.state; st.Connection != "c2" || len(st.Sent) != 0 {
		t.Errorf("the new chat's state is %+v", st)
	}
}

func TestWatch_AServerThatAnswersIsNotOff(t *testing.T) {
	w := newWorld(t)
	off := watchStart.Add(-time.Hour)
	// Its signals reach nobody; the leader reaches it.
	w.servers = func(time.Time) []watched {
		s := watchedServer("n1", false)
		s.Silent = &off
		return []watched{watchedServer("m1", true), s}
	}
	w.run(10 * time.Minute).want(diskLine)

	// And one of an old version, which answers that it has no answer.
	w = newWorld(t)
	w.servers = func(time.Time) []watched {
		s := watchedServer("n1", false)
		s.Silent = &off
		return []watched{watchedServer("m1", true), s}
	}
	w.answer = func(now time.Time, id string) (*notify.Report, bool, error) {
		rep := notify.NewReport(now)
		return &rep, id == "n1", nil
	}
	w.run(time.Hour).want()
}

func TestWatch_AServerThatIsOff(t *testing.T) {
	w := newWorld(t)
	w.store.conn.BaseURL = "https://192.0.2.7:3628"
	off := watchStart.Add(-3 * time.Minute)
	w.servers = func(now time.Time) []watched {
		s := watchedServer("n1", false)
		s.Silent, s.Hosts = &off, []string{"192.0.2.7"}
		return []watched{watchedServer("m1", true), s}
	}
	w.answer = func(now time.Time, id string) (*notify.Report, bool, error) {
		if id == "n1" {
			return nil, false, errors.New("no route")
		}
		rep := notify.NewReport(now)
		return &rep, false, nil
	}
	w.run(time.Hour).want("`n1` · The server is offline")
	if w.sent[0].Link != "" {
		t.Errorf("the button leads to the server that is off: %s", w.sent[0].Link)
	}
}

func TestWatch_WhatCannotBeReadIsSaidAfterTenMinutes(t *testing.T) {
	for name, answer := range map[string]func(now time.Time, id string) (*notify.Report, bool, error){
		"no answer": func(now time.Time, id string) (*notify.Report, bool, error) {
			return nil, false, errors.New("timed out")
		},
		"a source": func(now time.Time, id string) (*notify.Report, bool, error) {
			rep := notify.NewReport(now)
			rep.Unread = []string{notify.SourceContainers}
			return &rep, false, nil
		},
	} {
		w := newWorld(t)
		w.answer = func(now time.Time, id string) (*notify.Report, bool, error) {
			// It works for a moment after nine minutes, and then no longer.
			if id == "n1" && now.Sub(watchStart) != 9*time.Minute {
				return answer(now, id)
			}
			rep := notify.NewReport(now)
			return &rep, false, nil
		}
		w.run(time.Hour).want("`n1` · The server's state cannot be read (silent)")
		if at := w.attempts[0]; at != 19*time.Minute+30*time.Second {
			t.Errorf("%s: said after %v, want ten minutes from when it began for good", name, at)
		}
	}
}

func TestTheManagerLeftAloneSaysSo(t *testing.T) {
	const lost, back = "`m1` · Cut off from most of the managers. No other alerts come while it lasts.", "`m1` · Back with the other managers. Alerts come again. (silent)"
	w := newWorld(t)
	w.at, w.alone = place{}, true
	w.run(5 * time.Minute).want() // an election, or an update of every manager
	w.run(time.Minute).want(lost)
	w.watch() // the panel is started again
	w.run(time.Hour).want(lost)
	w.alone = false // another one leads now
	w.run(time.Hour).want(lost, back)

	// Lost again, and this one is elected.
	w.alone = true
	w.run(6 * time.Minute)
	w.alone, w.at = false, place{leader: true, caughtUp: true}
	w.run(time.Minute).want(lost, back, lost, back, diskLine+" (for 2 hours)")

	// One that has no connection says nothing, and one that cannot send goes on
	// trying.
	w = newWorld(t)
	w.at, w.alone, w.store.conn = place{}, true, nil
	w.run(time.Hour).want()
	w = newWorld(t)
	w.at, w.alone = place{}, true
	w.refuse = func(channels.Message) error {
		if w.now.Sub(watchStart) < 20*time.Minute {
			return &channels.SendError{Reason: channels.ReasonNetwork}
		}
		return nil
	}
	w.run(2 * time.Hour).want(lost)
}

func TestWatch_CountsForTheOperator(t *testing.T) {
	w := newWorld(t)
	if n, known := w.w.Problems(context.Background()); n != 1 || !known {
		t.Errorf("%d, %v, want the one full disk", n, known)
	}
	off := watchStart.Add(-time.Hour)
	silent := false
	w.servers = func(time.Time) []watched {
		s := watchedServer("n2", !silent)
		if silent {
			s.Silent = &off
		}
		return []watched{watchedServer("n1", true), s}
	}
	answer := w.answer
	w.answer = func(now time.Time, id string) (*notify.Report, bool, error) {
		if id == "n2" {
			return nil, false, errors.New("no answer")
		}
		return answer(now, id)
	}
	if n, known := w.w.Problems(context.Background()); known {
		t.Errorf("%d though a server did not say", n)
	}
	silent = true
	if n, known := w.w.Problems(context.Background()); n != 2 || !known {
		t.Errorf("%d, %v, want the disk and the server that is off", n, known)
	}
}

func TestWatch_GoesOnAfterAPanic(t *testing.T) {
	w := newWorld(t)
	servers, n := w.servers, 0
	w.servers = func(now time.Time) []watched {
		if n++; n == 1 {
			panic("a nil somewhere")
		}
		return servers(now)
	}
	w.w.guarded(context.Background())
	w.w.guarded(context.Background())
	w.want(diskLine)
}

// A panel in no cluster asks itself, in process, and keeps nothing it said of
// other managers.
func TestAPanelOnItsOwnWatchesItself(t *testing.T) {
	db, err := sfdb.Open(filepath.Join(t.TempDir(), "sfpanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h := NewConnectionHandler(db, noManager, func() bool { return false })
	asked := 0
	w := NewWatch(db, noManager, h, func(context.Context) notify.Report {
		asked++
		rep := notify.NewReport(time.Now())
		rep.Problems = []notify.Item{{Kind: notify.KindBackupFailed, Level: notify.LevelProblem, Since: rep.Now}}
		return rep
	})
	var sent []string
	w.send = func(_ context.Context, _ *notify.Connection, m channels.Message) error {
		sent = append(sent, m.Lines...)
		return nil
	}
	w.round(context.Background())
	if asked != 0 || sent != nil {
		t.Fatalf("without a connection it asks %d times and sends %q", asked, sent)
	}
	if n, known := h.Problems(context.Background()); n != 1 || !known {
		t.Errorf("the message a connection is made with counts %d, %v", n, known)
	}
	if err := notify.SaveLocal(db, notify.Connection{ID: "c1", Kind: notify.ViaTelegram, Lang: langEnglish, FirstAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	w.round(context.Background())
	w.round(context.Background())
	if !slices.Equal(sent, []string{"The scheduled backup failed"}) {
		t.Errorf("sent %q, want the one line, without the name of the only server", sent)
	}
	if _, st, err := notify.LoadLocal(db); err != nil || len(st.Sent) != 1 {
		t.Errorf("its database has %+v (%v)", st, err)
	}
	for _, said := range []bool{true, false} {
		if err := w.env.SetSaidAlone(said); err != nil || w.env.SaidAlone() != said {
			t.Errorf("SetSaidAlone(%v): %v, %v", said, err, w.env.SaidAlone())
		}
	}
	var left int
	if err := db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = ?`, saidAloneKey).Scan(&left); err != nil && !errors.Is(err, sql.ErrNoRows) || left != 0 {
		t.Errorf("%d rows are left of it (%v)", left, err)
	}
}

func noManager() *cluster.Manager { return nil }

// The cluster's leader asks itself in process and the others over the cluster,
// and knows an older version by its 404.
func TestAClustersWatchAsksItsServers(t *testing.T) {
	m := oneNodeCluster(t, "m1")
	env := &panelEnv{getMgr: func() *cluster.Manager { return m }, report: func(context.Context) notify.Report {
		rep := notify.NewReport(time.Now())
		rep.Working = 7
		return rep
	}}
	servers := env.Servers(time.Now())
	if len(servers) != 1 || servers[0].Name != "m1" || !servers[0].Heard || !slices.Contains(servers[0].Hosts, "127.0.0.1") {
		t.Fatalf("the servers are %+v", servers)
	}
	rep, old, err := env.Ask(context.Background(), servers[0].ID)
	if err != nil || old || rep.Working != 7 {
		t.Errorf("itself: %+v, %v, %v", rep, old, err)
	}
	if _, _, err := env.Ask(context.Background(), "nobody"); err == nil {
		t.Error("a server that is not in the cluster answered")
	}
	if !env.Leads() || env.Leaderless() || env.Name() != "m1" {
		t.Errorf("leads %v, leaderless %v, is called %q", env.Leads(), env.Leaderless(), env.Name())
	}
}
