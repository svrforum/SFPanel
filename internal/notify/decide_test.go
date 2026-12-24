package notify

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var start = time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)

const round = 30 * time.Second

// rounds plays the one that asks: every half minute it looks at the servers and
// sends what Decide says, over a connection made a month ago.
type rounds struct {
	t       *testing.T
	now     time.Time
	c       Connection
	st      State
	servers func(now time.Time) []Server
	broken  bool // messages do not go out
	sent    []message
}

type message struct {
	at        time.Duration // since start
	add, over []Alert
	hush      bool
}

func (m message) sound() bool {
	return slices.ContainsFunc(m.add, func(a Alert) bool { return !a.Silent })
}

func (m message) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v:", m.at)
	for _, a := range m.add {
		fmt.Fprintf(&b, " +%s/%s", a.Node, a.Kind)
		if a.Silent {
			b.WriteString("(silent)")
		}
		if a.Again {
			b.WriteString("(again)")
		}
	}
	for _, a := range m.over {
		fmt.Fprintf(&b, " -%s/%s", a.Node, a.Kind)
	}
	if m.hush {
		b.WriteString(" hush")
	}
	return b.String()
}

func newRounds(t *testing.T, servers func(now time.Time) []Server) *rounds {
	return &rounds{t: t, now: start, servers: servers, c: Connection{ID: "c1", Kind: ViaTelegram, DoneAfterMin: 10, FirstAt: start.Add(-30 * 24 * time.Hour)}, st: State{Connection: "c1"}}
}

func (r *rounds) step() {
	r.t.Helper()
	got := Decide(r.now, r.c, r.st, r.servers(r.now))
	switch {
	case got.Empty():
		r.st = got.Told
	case r.broken:
		r.st = got.Kept
	default:
		r.sent = append(r.sent, message{at: r.now.Sub(start), add: got.Add, over: got.Over, hush: got.Hush})
		r.st = got.Told
	}
	r.now = r.now.Add(round)
}

func (r *rounds) run(d time.Duration) *rounds {
	r.t.Helper()
	for end := r.now.Add(d); r.now.Before(end); {
		r.step()
	}
	return r
}

func (r *rounds) want(lines ...string) {
	r.t.Helper()
	var got []string
	for _, m := range r.sent {
		got = append(got, m.String())
	}
	if !slices.Equal(got, lines) {
		r.t.Errorf("sent\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(lines, "\n  "))
	}
}

// at is a server that is heard and answers with problems and sessions.
func at(now time.Time, id string, things ...any) Server {
	rep := NewReport(now)
	for _, x := range things {
		switch x := x.(type) {
		case Item:
			if x.Level == "" {
				x.Level = LevelProblem
			}
			rep.Problems = append(rep.Problems, x)
		case SessionItem:
			rep.Sessions = append(rep.Sessions, x)
		case string:
			rep.Unread = append(rep.Unread, x)
		}
	}
	return Server{ID: id, Name: id + "-name", Heard: true, Report: &rep}
}

func item(kind, subject string, since time.Time) Item {
	return Item{Kind: kind, Subject: subject, Since: since}
}

const s1 = "a1b2c3d4e5f6"

func session(reason string, worked time.Duration, since time.Time) SessionItem {
	return SessionItem{ID: s1, Title: "work", Tool: "claude", Reason: reason, Since: since, WorkedS: int(worked / time.Second)}
}

// Every kind waits as long as the spec says, to the second, and by the clock of
// the server it is on: here one that is a minute and a half behind.
func TestDecide_HoldsByTheServersOwnClock(t *testing.T) {
	const behind = 90 * time.Second
	for _, tc := range []struct {
		name string
		what func(since time.Time) any
		hold time.Duration
	}{
		{"a container that failed", func(s time.Time) any { return item(KindContainerFailed, "web", s) }, 2 * time.Minute},
		{"a loop", func(s time.Time) any { return item(KindContainerRestarting, "web", s) }, 0},
		{"a failing health check", func(s time.Time) any { return item(KindContainerUnhealthy, "web", s) }, 4 * time.Minute},
		{"a service", func(s time.Time) any { return item(KindServiceFailed, "backup.service", s) }, 2 * time.Minute},
		{"a full disk", func(s time.Time) any { return item(KindDiskFull, "/data", s) }, 0},
		{"an array", func(s time.Time) any { return item(KindRAIDDegraded, "md0", s) }, 0},
		{"a share", func(s time.Time) any { return item(KindShareDown, "/mnt/nas", s) }, 10 * time.Minute},
		{"a backup", func(s time.Time) any { return item(KindBackupFailed, "", s) }, 0},
		{"a certificate", func(s time.Time) any { return item(KindCertExpiring, "", s) }, 0},
		{"an approval", func(s time.Time) any { return session("permission", 0, s) }, time.Minute},
		{"a question", func(s time.Time) any { return session("question", 0, s) }, time.Minute},
		{"an error", func(s time.Time) any { return session("error", 0, s) }, time.Minute},
		{"a bell after long work", func(s time.Time) any { return session("attention", 11*time.Minute, s) }, time.Minute},
		{"a bell after little", func(s time.Time) any { return session("attention", 40*time.Second, s) }, 5 * time.Minute},
		{"the end of long work", func(s time.Time) any { return session("done", 11*time.Minute, s) }, time.Minute},
	} {
		c := newRounds(t, nil).c
		theirs := start.Add(-behind)
		if tc.hold > 0 {
			early := Decide(start, c, State{Connection: "c1"}, []Server{at(theirs, "n1", tc.what(theirs.Add(-tc.hold+time.Second)))})
			if !early.Empty() {
				t.Errorf("%s is told a second early", tc.name)
			}
		}
		due := Decide(start, c, State{Connection: "c1"}, []Server{at(theirs, "n1", tc.what(theirs.Add(-tc.hold)))})
		if len(due.Add) != 1 || due.Add[0].Silent {
			t.Errorf("%s is not told, with a sound, after %v: %+v", tc.name, tc.hold, due.Add)
		}
	}
}

func TestDecide_AnEndIsToldAfterLongWorkOnly(t *testing.T) {
	for _, tc := range []struct {
		after  int
		worked time.Duration
		told   bool
	}{{10, 9*time.Minute + 59*time.Second, false}, {10, 10*time.Minute + time.Second, true}, {2, 119 * time.Second, false}, {2, 121 * time.Second, true}, {0, 9 * time.Minute, false}, {0, 11 * time.Minute, true}} {
		r := newRounds(t, func(now time.Time) []Server { return []Server{at(now, "n1", session("done", tc.worked, start))} })
		r.c.DoneAfterMin = tc.after
		r.run(time.Hour)
		if got := len(r.sent) == 1; got != tc.told || len(r.sent) > 1 {
			t.Errorf("work of %v with a limit of %d min: %v, want told once: %v", tc.worked, tc.after, r.sent, tc.told)
		}
	}
}

func TestDecide_AnEndWithAShellBehindItMakesNoSound(t *testing.T) {
	s := session("done", time.Hour, start)
	s.Trailing = true
	newRounds(t, func(now time.Time) []Server { return []Server{at(now, "n1", s)} }).run(time.Hour).want("1m0s: +n1/session_done(silent)")
}

// Somebody who looks at the session needs no message; the minute begins when
// they have gone.
func TestDecide_AMinuteCountsFromTheLastLook(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		s := session("question", 0, start)
		looked := min(now.Sub(start), 5*time.Minute)
		v := start.Add(looked - 20*time.Second)
		s.ViewedAt = &v
		return []Server{at(now, "n1", s)}
	})
	r.run(20 * time.Minute).want("6m0s: +n1/session_asks")
}

func TestDecide_TheNextQuestionIsANewOne(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		switch d := now.Sub(start); {
		case d < 10*time.Minute:
			return []Server{at(now, "n1", session("question", 0, start))}
		case d < 11*time.Minute: // answered
			return []Server{at(now, "n1")}
		}
		return []Server{at(now, "n1", session("question", 0, start.Add(11*time.Minute)))}
	})
	r.run(40*time.Minute).want("1m0s: +n1/session_asks", "12m0s: +n1/session_asks")
}

// between is up while the clock is in one of the spans, in minutes.
func between(now time.Time, spans ...float64) bool {
	m := now.Sub(start).Minutes()
	for i := 0; i+1 < len(spans); i += 2 {
		if m >= spans[i] && m < spans[i+1] {
			return true
		}
	}
	return false
}

func TestDecide_OverIsTwoMinutesOfAnswersWithoutIt(t *testing.T) {
	// It is gone from the answer at ten minutes on.
	r := newRounds(t, func(now time.Time) []Server {
		if between(now, 0, 10) {
			return []Server{at(now, "n1", item(KindDiskFull, "/data", start))}
		}
		return []Server{at(now, "n1")}
	})
	r.run(time.Hour).want("0s: +n1/disk_full", "12m0s: -n1/disk_full")

	st := State{Connection: "c1"}
	first := Decide(start, r.c, st, []Server{at(start, "n1", item(KindDiskFull, "/data", start))}).Told
	missing := Decide(start.Add(time.Minute), r.c, first, []Server{at(start, "n1")})
	for after, over := range map[time.Duration]bool{119 * time.Second: false, 120 * time.Second: true} {
		got := Decide(start.Add(time.Minute+after), r.c, missing.Told, []Server{at(start, "n1")})
		if (len(got.Over) == 1) != over || len(got.Over) == 1 && !got.Over[0].Silent {
			t.Errorf("missing for %v: over %+v, want %v without a sound", after, got.Over, over)
		}
	}
}

func TestDecide_AContainerThatComesAndGoesIsOneThing(t *testing.T) {
	// A crash every other minute: it is running again for less than two.
	r := newRounds(t, func(now time.Time) []Server {
		if int(now.Sub(start).Minutes())%2 == 0 {
			return []Server{at(now, "n1", item(KindContainerFailed, "web", now.Add(-3*time.Minute)))}
		}
		return []Server{at(now, "n1")}
	})
	r.run(time.Hour).want("0s: +n1/container_failed")
}

// Silence says nothing: neither that a problem is over nor, when the server is
// back, that it was in the meantime.
func TestDecide_AServerThatDoesNotAnswerKeepsItsProblems(t *testing.T) {
	full := item(KindDiskFull, "/data", start)
	r := newRounds(t, func(now time.Time) []Server {
		s := at(now, "n1", full)
		if between(now, 5, 50) {
			s.Report = nil
		}
		return []Server{s}
	})
	r.run(2 * time.Hour).want("0s: +n1/disk_full")
}

func TestDecide_ASourceThatCouldNotBeReadKeepsItsProblems(t *testing.T) {
	for kind, source := range map[string]string{
		KindContainerFailed: SourceContainers, KindServiceFailed: SourceServices, KindDiskFull: SourceFilesystems,
		KindRAIDDegraded: SourceRAID, KindShareDown: SourceFilesystems, KindBackupFailed: SourceBackup, KindCertExpiring: SourceCertificate,
	} {
		r := newRounds(t, func(now time.Time) []Server {
			if between(now, 0, 5) {
				return []Server{at(now, "n1", item(kind, "x", start.Add(-time.Hour)))}
			}
			return []Server{at(now, "n1", source)}
		})
		r.run(9 * time.Minute) // before it is server_unread's to speak of
		r.want("0s: +n1/" + kind)
	}
	r := newRounds(t, func(now time.Time) []Server {
		if between(now, 0, 5) {
			return []Server{at(now, "n1", session("question", 0, start))}
		}
		return []Server{at(now, "n1", SourceSessions)}
	})
	r.run(9 * time.Minute)
	if len(r.st.Sent) != 1 {
		t.Errorf("a session is forgotten though nobody could look: %+v", r.st.Sent)
	}
}

// What the operator has dealt with is not spoken of again, not even to say that
// it is over.
func TestDecide_WhatWasDealtWithIsForgottenInSilence(t *testing.T) {
	full := item(KindDiskFull, "/data", start)
	for name, after := range map[string]func(r *rounds, now time.Time) []Server{
		"put aside": func(_ *rounds, now time.Time) []Server {
			s := at(now, "n1")
			s.Report.Dismissed = []Item{full}
			return []Server{s}
		},
		"hidden for good": func(_ *rounds, now time.Time) []Server {
			s := at(now, "n1")
			s.Report.Muted = []MutedItem{{Kind: KindDiskFull, Subject: "/data"}}
			return []Server{s}
		},
		"switched off": func(r *rounds, now time.Time) []Server {
			r.c.Off = []string{KindDiskFull}
			return []Server{at(now, "n1", full)}
		},
		"taken out of the cluster": func(_ *rounds, now time.Time) []Server { return []Server{at(now, "n2")} },
	} {
		var r *rounds
		r = newRounds(t, func(now time.Time) []Server {
			if between(now, 0, 5) {
				return []Server{at(now, "n1", full)}
			}
			return after(r, now)
		})
		r.run(time.Hour)
		if len(r.sent) != 1 || len(r.st.Sent) != 0 {
			t.Errorf("%s: sent %v and still tracks %+v", name, r.sent, r.st.Sent)
		}
	}
}

func TestDecide_WhatIsOldIsNotToldAndWhatWasHeldUpIs(t *testing.T) {
	day := 24 * time.Hour
	stale := item(KindContainerFailed, "old", start.Add(-2*day))
	stale.Stale = true
	r := newRounds(t, func(now time.Time) []Server {
		return []Server{at(now, "n1",
			stale, // a month after the connection, and three days before its server first looked
			item(KindDiskFull, "/before", start.Add(-31*day)), // before the first connection
			item(KindBackupFailed, "", start.Add(-30*time.Hour)),
			session("question", 0, start.Add(-25*time.Hour)),
		)}
	})
	r.broken = true
	r.run(time.Hour)
	r.want()
	r.broken = false
	r.run(time.Hour)
	// The backup that failed while nothing went out.
	r.want("1h0m0s: +n1/backup_failed")
	if !r.sent[0].add[0].Late {
		t.Error("nothing says that it has been so for a day")
	}
}

// A check that fails for four and a half minutes in every seven, all day long,
// and is well from the next morning on.
func TestDecide_WhatFlapsAllDayIsThreeMessages(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		d := now.Sub(start)
		if since := d % (7 * time.Minute); d < 24*time.Hour && since < 270*time.Second {
			return []Server{at(now, "n1", item(KindContainerUnhealthy, "web", now.Add(-since)))}
		}
		return []Server{at(now, "n1")}
	})
	r.run(24 * time.Hour)
	r.want("4m0s: +n1/container_unhealthy", "6m30s: -n1/container_unhealthy", "11m0s: +n1/container_unhealthy(silent)(again)")
	// Well since the last end, a little before the day was over: said a day
	// later, so that the last word is true.
	r.sent = nil
	r.run(48 * time.Hour)
	if len(r.sent) != 1 || len(r.sent[0].over) != 1 || r.sent[0].sound() {
		t.Fatalf("after it settled: %v, want one that says it is over", r.sent)
	}
	if h := r.sent[0].at.Hours(); h < 47 || h > 48.1 {
		t.Errorf("said after %.1f hours, want a day after the last end", h)
	}
	if len(r.st.Sent)+len(r.st.Over) != 0 {
		t.Errorf("still tracks %+v", r.st)
	}
}

func TestDecide_BackAfterADayMakesASoundAgain(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		if between(now, 0, 10, 26*60, 27*60) {
			return []Server{at(now, "n1", item(KindBackupFailed, "", now))}
		}
		return []Server{at(now, "n1")}
	})
	r.run(28 * time.Hour)
	r.want("0s: +n1/backup_failed", "12m0s: -n1/backup_failed", "26h0m0s: +n1/backup_failed", "27h2m0s: -n1/backup_failed")
}

func TestDecide_AnHourHasFourSoundsAndAServerTwo(t *testing.T) {
	// Five servers, each with something new every three minutes.
	r := newRounds(t, func(now time.Time) []Server {
		var out []Server
		m := int(now.Sub(start).Minutes())
		for n := range 5 {
			var things []any
			for k := 0; k*3+n <= m && k < 4; k++ {
				things = append(things, item(KindDiskFull, fmt.Sprintf("/d%d", k), start.Add(time.Duration(k*3+n)*time.Minute)))
			}
			out = append(out, at(now, fmt.Sprintf("n%d", n), things...))
		}
		return out
	})
	r.run(time.Hour)
	sounds, hushes, told := 0, 0, 0
	perServer := map[string]int{}
	for _, m := range r.sent {
		told += len(m.add)
		if m.hush {
			hushes++
			if sounds < 2 {
				t.Errorf("says that the rest is silent after %d sounds: %v", sounds, m)
			}
		}
		if m.sound() {
			sounds++
			seen := map[string]bool{}
			for _, a := range m.add {
				if !a.Silent && !seen[a.Node] {
					seen[a.Node] = true
					perServer[a.Node]++
				}
			}
		}
	}
	if sounds > 4 || hushes != 1 || told != 20 {
		t.Errorf("%d sounds, said %d times that the rest is silent, %d things told, want at most 4, 1 and all 20", sounds, hushes, told)
	}
	for node, n := range perServer {
		if n > 2 {
			t.Errorf("%d sounds about %s", n, node)
		}
	}
	// The next hour has its own.
	r.sent = nil
	r.servers = func(now time.Time) []Server { return []Server{at(now, "n9", item(KindDiskFull, "/x", now))} }
	r.now = start.Add(90 * time.Minute)
	r.step()
	if len(r.sent) != 1 || !r.sent[0].sound() {
		t.Errorf("an hour later: %v, want a sound", r.sent)
	}
}

// The server with the most to say does not use up the sounds of the others, and
// it is said once that the rest is silent, not with every message.
func TestDecide_OneServersNoiseLeavesTheOthersTheirSounds(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		m := int(now.Sub(start).Minutes())
		var noisy []any
		for k := 0; k <= min(m, 12); k += 3 {
			noisy = append(noisy, item(KindDiskFull, fmt.Sprintf("/d%d", k), start.Add(time.Duration(k)*time.Minute)))
		}
		out := []Server{at(now, "n1", noisy...)}
		for i, id := range []string{"n2", "n3", "n4"} {
			if from := 30 + 3*i; m >= from {
				out = append(out, at(now, id, item(KindDiskFull, "/data", start.Add(time.Duration(from)*time.Minute))))
			}
		}
		return out
	})
	r.run(50*time.Minute).want(
		"0s: +n1/disk_full", "3m0s: +n1/disk_full",
		"6m0s: +n1/disk_full(silent) hush", "9m0s: +n1/disk_full(silent)", "12m0s: +n1/disk_full(silent)",
		"30m0s: +n2/disk_full", "33m0s: +n3/disk_full", "36m0s: +n4/disk_full(silent)",
	)
}

func TestDecide_TheWorstComesFirst(t *testing.T) {
	long := start.Add(-time.Hour)
	off := start.Add(-3 * time.Minute)
	got := Decide(start, newRounds(t, nil).c, State{Connection: "c1"}, []Server{
		at(start, "n1", session("done", time.Hour, long), session("question", 0, long.Add(time.Minute)),
			item(KindCertExpiring, "", long), item(KindBackupFailed, "", long), item(KindServiceFailed, "a.service", long),
			item(KindContainerFailed, "older", long), item(KindContainerFailed, "newer", long.Add(time.Minute)),
			item(KindContainerUnhealthy, "u", long), item(KindContainerRestarting, "r", long), item(KindShareDown, "/mnt/nas", long),
			item(KindDiskFull, "/data", long), item(KindRAIDDegraded, "md0", long)),
		{ID: "n2", Name: "n2-name", Silent: &off},
	})
	var kinds []string
	for _, a := range got.Add {
		kinds = append(kinds, a.Kind+" "+a.Subject)
	}
	want := []string{
		"server_offline n2-name", "raid_degraded md0", "disk_full /data", "share_down /mnt/nas", "container_restarting r", "container_unhealthy u",
		"container_failed newer", "container_failed older", "service_failed a.service", "backup_failed ", "cert_expiring ", "session_asks work", "session_done work",
	}
	if !slices.Equal(kinds, want) {
		t.Errorf("told in this order:\n%q\nwant\n%q", kinds, want)
	}
}

// A session is somebody waiting. It is not counted among the sounds, and not
// silenced by them.
func TestDecide_SessionsAreHeardWhateverTheHourHasHad(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server { return []Server{at(now, "n1", session("question", 0, start))} })
	for i := range 4 {
		r.st.Loud = append(r.st.Loud, Loud{At: start.Add(-time.Duration(i) * time.Minute), Nodes: []string{"n1"}})
	}
	r.run(5 * time.Minute).want("1m0s: +n1/session_asks")
	if len(r.st.Loud) != 4 {
		t.Errorf("a session counts among the sounds: %+v", r.st.Loud)
	}
}

func TestDecide_AServerThatIsHeardAndDoesNotAnswer(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		s := at(now, "n1")
		if between(now, 0, 40) {
			s.Report, s.Unread = nil, &start
		}
		// Too old to have an answer: heard, asked, and nothing to be said of it.
		old := Server{ID: "n2", Name: "n2-name", Heard: true}
		return []Server{s, old}
	})
	r.run(2*time.Hour).want("10m0s: +n1/server_unread(silent)", "42m0s: -n1/server_unread")
}

func TestDecide_AServerThatIsOff(t *testing.T) {
	off := start.Add(-3 * time.Minute)
	r := newRounds(t, func(now time.Time) []Server {
		s := at(now, "n1", item(KindDiskFull, "/data", start.Add(-time.Hour)))
		if between(now, 0, 30) {
			s.Heard, s.Silent, s.Report = false, &off, nil
		}
		return []Server{s}
	})
	r.run(time.Hour).want("0s: +n1/server_offline", "30m0s: +n1/disk_full", "32m0s: -n1/server_offline")
}

// A new leader has heard nobody for its first minutes. That is not the server
// being back.
func TestDecide_WhoeverHasOnlyBegunToListenClosesNothing(t *testing.T) {
	off := start.Add(-3 * time.Minute)
	r := newRounds(t, func(now time.Time) []Server {
		s := Server{ID: "n1", Name: "n1-name"}
		if !between(now, 10, 13) { // the new leader's first three minutes
			s.Silent = &off
		}
		return []Server{s}
	})
	r.run(time.Hour).want("0s: +n1/server_offline")
}

func TestDecide_AServerThatIsOffOnPurpose(t *testing.T) {
	off := start.Add(-3 * time.Minute)
	r := newRounds(t, func(now time.Time) []Server {
		s := Server{ID: "n1", Name: "n1-name", Silent: &off, Aside: !between(now, 0, 5)}
		if between(now, 30, 60) {
			s = at(now, "n1")
		}
		if between(now, 60, 90) {
			again := start.Add(57 * time.Minute)
			s = Server{ID: "n1", Name: "n1-name", Silent: &again}
		}
		return []Server{s}
	})
	// Heard again and lost again is a new one.
	r.run(90*time.Minute).want("0s: +n1/server_offline", "1h0m0s: +n1/server_offline")
}

// A disk that is emptied to 84 % stays in the answer as a notice.
func TestDecide_WhatIsOnlyANoticeNowIsOver(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		i := item(KindDiskFull, "/data", start)
		if !between(now, 0, 10) {
			i.Level = LevelNotice
		}
		return []Server{at(now, "n1", i)}
	})
	r.run(time.Hour).want("0s: +n1/disk_full", "12m0s: -n1/disk_full")
}

// While messages do not go out nothing is taken for told, and time goes on.
func TestDecide_WhatCouldNotBeSentIsSentLater(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		var things []any
		if between(now, 0, 20) {
			things = append(things, item(KindDiskFull, "/data", start))
		}
		if between(now, 15, 600) {
			things = append(things, item(KindBackupFailed, "", start.Add(15*time.Minute)))
		}
		return []Server{at(now, "n1", things...)}
	})
	r.run(10 * time.Minute)
	r.want("0s: +n1/disk_full")
	r.broken = true
	r.run(30 * time.Minute)
	if len(r.st.Sent) != 1 || r.st.Sent[0].MissingSince == nil {
		t.Fatalf("meanwhile it keeps %+v, want the disk, missing since", r.st.Sent)
	}
	r.broken = false
	r.run(10 * time.Minute)
	r.want("0s: +n1/disk_full", "40m0s: +n1/backup_failed -n1/disk_full")
}

// A round is two messages at the most. When the first has gone out and the
// second has not, only the second is still to be sent.
func TestDecide_WhatHasRungDoesNotRingAgain(t *testing.T) {
	c := newRounds(t, nil).c
	long := start.Add(-time.Hour)
	st := State{Connection: "c1", Sent: []Sent{{Key: problemKey(KindBackupFailed, ""), Node: "n1", Kind: KindBackupFailed, At: long, MissingSince: &long}},
		Loud: []Loud{{At: start.Add(-time.Minute), Nodes: []string{"n1"}}}}
	trailing := session("done", time.Hour, long)
	trailing.Trailing = true
	servers := []Server{at(start, "n1", item(KindDiskFull, "/data", long), trailing)}
	r := Decide(start, c, st, servers)
	if len(r.Add) != 2 || len(r.Over) != 1 || r.Add[0].Silent || !r.Add[1].Silent {
		t.Fatalf("the round is %+v, %+v", r.Add, r.Over)
	}
	next := Decide(start.Add(round), c, r.Rung, servers)
	if len(next.Add) != 1 || next.Add[0].Kind != KindSessionDone || len(next.Over) != 1 {
		t.Errorf("after the first message the next round is %+v, %+v, want what the second was to say", next.Add, next.Over)
	}
	if len(r.Rung.Loud) != 2 || !SameRecord(next.Told, State{Connection: "c1", Sent: next.Told.Sent, Over: next.Told.Over, Loud: r.Rung.Loud}) {
		t.Errorf("its sound counts %d times: %+v", len(next.Told.Loud), next.Told.Loud)
	}
	if again := Decide(start.Add(2*round), c, next.Told, servers); !again.Empty() {
		t.Errorf("and after both: %+v, %+v", again.Add, again.Over)
	}
}

// An agent's answer is somebody else's word.
func TestDecide_AnAgentCannotClaimOrFloodWhatItLikes(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		things := []any{
			item(KindServerOffline, "the leader", start.Add(-time.Hour)),
			item(KindServerUnread, "x", start.Add(-time.Hour)),
			item(KindAlertsFailing, "", start.Add(-time.Hour)),
			item("made_up", "x", start.Add(-time.Hour)),
			SessionItem{ID: "../../etc", Title: "x", Reason: "question", Since: start.Add(-time.Hour)},
			SessionItem{ID: s1, Title: "x", Reason: "made_up", Since: start.Add(-time.Hour)},
			item(KindDiskFull, "from tomorrow", start.Add(24*time.Hour)),
			Item{Kind: KindDiskFull, Subject: "from no time"},
		}
		return []Server{at(now, "n1", things...)}
	})
	r.run(10 * time.Minute).want()

	flood := newRounds(t, func(now time.Time) []Server {
		var things []any
		for i := range 4000 {
			things = append(things, item(KindContainerFailed, fmt.Sprintf("c%d-%d", now.Unix(), i), start.Add(-time.Hour)))
		}
		return []Server{at(now, "n1", things...), at(now, "n2", item(KindDiskFull, "/data", start))}
	})
	flood.run(5 * time.Minute)
	if n := len(flood.st.Sent); n > maxTracked+1 {
		t.Errorf("%d things tracked, want at most %d of one server", n, maxTracked)
	}
	if !slices.ContainsFunc(flood.st.Sent, func(s Sent) bool { return s.Node == "n2" }) {
		t.Error("the other server's is lost in it")
	}
}

// Nothing is written unless something was told, is over or is forgotten.
func TestSameRecord(t *testing.T) {
	r := newRounds(t, func(now time.Time) []Server {
		if between(now, 0, 10) {
			return []Server{at(now, "n1", item(KindDiskFull, "/data", start))}
		}
		return []Server{at(now, "n1")}
	})
	writes := 0
	for range 60 {
		before := r.st
		r.step()
		if !SameRecord(before, r.st) {
			writes++
		}
	}
	if writes != 2 {
		t.Errorf("%d writes in half an hour, want one when it was told and one when it was over", writes)
	}
}
