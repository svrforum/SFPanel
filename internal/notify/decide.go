package notify

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// What is sent, when, and with a sound. The one who asks every server
// (feature/alert) calls Decide after each round and sends what it says.

// Server is one server as a round found it. Its times are by the clock of the
// one that asked, but for those in Report.
type Server struct {
	ID, Name string // no ID outside a cluster
	// Heard: a heartbeat of it came lately. Silent: since when none has, once
	// that is long enough to call it offline. Neither: not known, as to a
	// leader that has only begun to listen.
	Heard  bool
	Silent *time.Time
	Aside  bool // its silence was put aside: it is off on purpose

	Report *Report // nil: it did not answer
	// Unread is since when it has not answered though it is heard, or could not
	// read one and the same source. nil while it can, and for a server whose
	// version has nothing to answer with.
	Unread *time.Time
}

// Alert is one line of a message.
type Alert struct {
	Node, NodeName string
	Kind, Subject  string
	Data           Data
	Session        *SessionItem // of KindSessionAsks and KindSessionDone
	Age            time.Duration
	Late           bool // it could have been told long before
	Again          bool // it was told earlier that day, and told to be over
	Silent         bool

	key   string
	asked time.Time // the server's clock when it said so
	sent  Sent      // what is kept of it once it is told
}

// Round is what a round comes to.
type Round struct {
	Add, Over []Alert
	// Hush: something is told without a sound for no better reason than that
	// the hour has had its sounds, and nobody has said so yet.
	Hush bool
	// Kept is the state as long as nothing has been sent, and Told once it all
	// has. Rung is in between: the message with a sound has gone out, and the
	// one without has not.
	Kept, Rung, Told State
}

// Empty is that there is nothing to send.
func (r Round) Empty() bool { return len(r.Add) == 0 && len(r.Over) == 0 }

const (
	// overAfter is how long something has to be missing from answers to be
	// over. What does not answer, or could not look, says nothing of it.
	overAfter = 2 * time.Minute
	// A thing back within repeatWindow of its end is the same trouble again.
	repeatWindow = 24 * time.Hour

	// The messages about problems that may make a sound in an hour, and those
	// about one server.
	soundWindow     = time.Hour
	soundsAll       = 4
	soundsPerServer = 2

	// A session that has waited for longer than this is no news.
	sessionNews = 24 * time.Hour
	// lateAfter is how much later than it could have been something is told
	// before the message says since when it has been so.
	lateAfter = 10 * time.Minute

	unreadAfter = 10 * time.Minute

	// maxTracked is how many problems, and how many sessions, of one server are
	// kept track of. An agent's answer is somebody else's word: it can name as
	// many as it likes, and everything told is written to every manager's disk.
	maxTracked = 50

	defaultDoneAfter = 10 * time.Minute
)

// holds are the problems a server's answer can hold that are sent, and how long
// each has to last first. One that is not listed is not sent: those the leader
// makes are not the server's to claim, KindAlertsFailing cannot go out, and a
// kind of a newer server has no words here.
var holds = map[string]time.Duration{
	KindContainerFailed:     2 * time.Minute,
	KindContainerRestarting: 0, // which takes minutes to become one
	KindContainerUnhealthy:  4 * time.Minute,
	KindServiceFailed:       2 * time.Minute,
	KindDiskFull:            0,
	KindRAIDDegraded:        0,
	KindShareDown:           10 * time.Minute,
	KindBackupFailed:        0,
	KindCertExpiring:        0,
}

// sources are what a server must have been able to read for a problem of this
// kind to be over because it is not in its answer.
var sources = map[string][]string{
	KindContainerFailed:     {SourceContainers},
	KindContainerRestarting: {SourceContainers},
	KindContainerUnhealthy:  {SourceContainers},
	KindServiceFailed:       {SourceServices},
	KindDiskFull:            {SourceFilesystems, SourceRAID}, // a ZFS pool is read with the arrays
	KindRAIDDegraded:        {SourceFilesystems, SourceRAID},
	KindShareDown:           {SourceFilesystems},
	KindBackupFailed:        {SourceBackup},
	KindCertExpiring:        {SourceCertificate},
}

// order is worst first, as Home lists them; sessions come after the problems.
var order = []string{
	KindServerOffline, KindRAIDDegraded, KindDiskFull, KindShareDown, KindContainerRestarting, KindContainerUnhealthy,
	KindContainerFailed, KindServiceFailed, KindBackupFailed, KindCertExpiring, KindServerUnread, KindSessionAsks, KindSessionDone,
}

var sessionID = regexp.MustCompile(`^[0-9a-f]{12}$`)

// problemKey names a problem among those of its server, whenever it began: a
// container that fails, comes back and fails again is one thing. The subject is
// hashed, as it is as long as the server likes.
func problemKey(kind, subject string) string {
	sum := sha256.Sum256([]byte(subject))
	return kind + ":" + hex.EncodeToString(sum[:8])
}

// sessionKey names one wait of a session: its next question is another.
func sessionKey(s SessionItem) string { return s.ID + ":" + strconv.FormatInt(s.Since.Unix(), 10) }

func isSession(kind string) bool { return kind == KindSessionAsks || kind == KindSessionDone }

func sessionKind(reason string) string {
	if reason == "done" {
		return KindSessionDone
	}
	return KindSessionAsks
}

// sessionHold is how long a session has to wait, from when it began to or was
// last looked at, before it is told of; ok=false is never.
func sessionHold(s SessionItem, long time.Duration) (hold time.Duration, ok bool) {
	worked := time.Duration(s.WorkedS) * time.Second
	switch s.Reason {
	case "permission", "question", "error":
		return time.Minute, true
	case "attention":
		// All that is known is a bell. After little work it is more often an
		// answer the operator is waiting for in front of the screen.
		if worked >= long {
			return time.Minute, true
		}
		return 5 * time.Minute, true
	case "done":
		return time.Minute, worked >= long
	}
	return 0, false
}

type presence int

const (
	unknown presence = iota
	here
	gone
	aside // the operator has dealt with it
)

// Decide works out what is to be told after a round, from what has been told
// (st) and the servers as they are now. It writes and sends nothing.
//
// A problem is told once it has lasted (holds), and told to be over once it is
// missing from two minutes of answers. It is the same one wherever it goes up
// and down: back within a day it is told once more, without a sound, and not
// told to be over until it has been well for a day. So one that flaps all day
// comes to three messages, and the last word the operator has is true again in
// the end. A session is told of once for each wait and is forgotten in silence.
//
// What began before the first connection is not told, nor what was a day old
// when its server first saw it: Home has it, and the day alerts are connected
// would bring all of it at once.
func Decide(now time.Time, c Connection, st State, servers []Server) Round {
	off := func(kind string) bool { return slices.Contains(c.Off, kind) }
	byID := make(map[string]*Server, len(servers))
	for i := range servers {
		byID[servers[i].ID] = &servers[i]
	}
	r := Round{}
	kept, told := st, st
	kept.Sent, kept.Over, kept.Loud = nil, nil, nil
	told.Sent, told.Over, told.Loud = nil, nil, nil

	// What was told: still so, over, or not to be spoken of any more.
	tracked := map[string]bool{}
	count := map[string]int{}
	countKey := func(node, kind string) string {
		return node + map[bool]string{true: "/s", false: "/p"}[isSession(kind)]
	}
	for _, s := range st.Sent {
		srv := byID[s.Node]
		if srv == nil || off(s.Kind) {
			continue // no longer in the cluster, or no longer wanted
		}
		at := where(s, srv)
		if at == aside {
			continue
		}
		s.NodeName = srv.Name
		switch {
		case at == here:
			s.MissingSince = nil
		case at == gone && s.MissingSince == nil:
			first := now
			s.MissingSince = &first
		}
		kept.Sent = append(kept.Sent, s)
		tracked[s.Node+"/"+s.Key] = true
		count[countKey(s.Node, s.Kind)]++
		if at != gone || now.Sub(*s.MissingSince) < overAfter {
			told.Sent = append(told.Sent, s)
			continue
		}
		if isSession(s.Kind) {
			continue
		}
		end := Closed{Key: s.Key, Node: s.Node, At: now}
		if s.Again {
			s.MissingSince = nil
			end.Untold = &s
		} else {
			r.Over = append(r.Over, overAlert(s))
		}
		told.Over = append(told.Over, end)
	}

	// What was over: a day later it may be told in full.
	ended := map[string]Closed{}
	for _, o := range st.Over {
		srv := byID[o.Node]
		if srv == nil || now.Sub(o.At) >= repeatWindow && o.Untold == nil {
			continue
		}
		if now.Sub(o.At) >= repeatWindow {
			// Nobody knows how a server that does not answer is.
			if !off(o.Untold.Kind) && where(*o.Untold, srv) == gone {
				kept.Over = append(kept.Over, o)
				s := *o.Untold
				s.NodeName = srv.Name
				r.Over = append(r.Over, overAlert(s))
				continue
			}
			if where(*o.Untold, srv) != unknown {
				continue
			}
		}
		kept.Over, told.Over = append(kept.Over, o), append(told.Over, o)
		ended[o.Node+"/"+o.Key] = o
	}

	// What is new.
	var fresh []Alert
	for i := range servers {
		for _, a := range due(now, c, &servers[i], off) {
			id := a.Node + "/" + a.key
			n := countKey(a.Node, a.Kind)
			if tracked[id] || count[n] >= maxTracked {
				continue
			}
			tracked[id] = true
			count[n]++
			sent := Sent{Key: a.key, Node: a.Node, NodeName: a.NodeName, Kind: a.Kind, Subject: clean(a.Subject), Since: now.Add(-a.Age), At: now}
			if o, back := ended[id]; back {
				sent.Again = true
				told.Over = dropClosed(told.Over, o)
				if o.Untold != nil {
					// The last word about it was that it is wrong, and it is.
					kept.Over = dropClosed(kept.Over, o)
					sent.At = o.Untold.At
					kept.Sent, told.Sent = append(kept.Sent, sent), append(told.Sent, sent)
					continue
				}
				a.Again, a.Silent = true, true
			}
			told.Sent = append(told.Sent, sent)
			a.sent = sent
			fresh = append(fresh, a)
		}
	}
	slices.SortFunc(fresh, compareAlerts)
	slices.SortFunc(r.Over, compareAlerts)

	// The sounds.
	said := false
	sounds, perServer := 0, map[string]int{}
	for _, l := range st.Loud {
		if now.Sub(l.At) >= soundWindow {
			continue
		}
		kept.Loud, told.Loud = append(kept.Loud, l), append(told.Loud, l)
		if l.Hushed {
			said = true
			continue
		}
		sounds++
		for _, node := range l.Nodes {
			perServer[node]++
		}
	}
	var loud []string
	for i := range fresh {
		a := &fresh[i]
		if a.Silent || isSession(a.Kind) {
			continue
		}
		if sounds >= soundsAll || perServer[a.Node] >= soundsPerServer {
			a.Silent = true
			r.Hush = !said
			continue
		}
		if !slices.Contains(loud, a.Node) {
			loud = append(loud, a.Node)
		}
	}
	rung := kept
	rung.Sent, rung.Loud = slices.Clone(kept.Sent), slices.Clone(kept.Loud)
	for _, a := range fresh {
		if !a.Silent {
			rung.Sent = append(rung.Sent, a.sent)
		}
	}
	if len(loud) > 0 {
		told.Loud = append(told.Loud, Loud{At: now, Nodes: loud})
		rung.Loud = append(rung.Loud, Loud{At: now, Nodes: loud})
	}
	if r.Hush {
		told.Loud = append(told.Loud, Loud{At: now, Hushed: true})
	}

	r.Add, r.Kept, r.Rung, r.Told = fresh, kept, rung, told
	return r
}

// where says how something told of a server stands in this round.
func where(s Sent, srv *Server) presence {
	switch s.Kind {
	case KindServerOffline:
		switch {
		case srv.Aside:
			return aside
		case srv.Silent != nil:
			return here
		case srv.Heard:
			return gone // by its signal: an older server has no answer to give
		}
		return unknown
	case KindServerUnread:
		switch {
		case srv.Unread != nil:
			return here
		case srv.Report != nil:
			return gone
		}
		return unknown
	}
	rep := srv.Report
	if rep == nil {
		return unknown
	}
	if isSession(s.Kind) {
		if slices.ContainsFunc(rep.Sessions, func(i SessionItem) bool { return sessionKey(i) == s.Key }) {
			return here
		}
		if slices.Contains(rep.Unread, SourceSessions) {
			return unknown
		}
		return gone
	}
	is := func(i Item) bool { return problemKey(i.Kind, i.Subject) == s.Key }
	if slices.ContainsFunc(rep.Problems, func(i Item) bool { return i.Level == LevelProblem && is(i) }) {
		return here
	}
	if slices.ContainsFunc(rep.Dismissed, is) || slices.ContainsFunc(rep.Muted, func(m MutedItem) bool { return problemKey(m.Kind, m.Subject) == s.Key }) {
		return aside
	}
	for _, source := range sources[s.Kind] {
		if slices.Contains(rep.Unread, source) {
			return unknown
		}
	}
	return gone
}

// due is what a server has that is to be told if it has not been.
func due(now time.Time, c Connection, srv *Server, off func(string) bool) []Alert {
	var out []Alert
	add := func(a Alert, hold time.Duration) {
		a.Node, a.NodeName = srv.ID, srv.Name
		a.Late = a.Age >= hold+lateAfter
		out = append(out, a)
	}
	// Before the first connection, by this clock: an age is the same by any.
	old := func(age time.Duration) bool { return now.Add(-age).Before(c.FirstAt) }

	if srv.Silent != nil && !srv.Aside && !off(KindServerOffline) {
		if age := now.Sub(*srv.Silent); !old(age) {
			add(Alert{Kind: KindServerOffline, Subject: srv.Name, Age: age, key: problemKey(KindServerOffline, "")}, 0)
		}
	}
	if srv.Unread != nil && srv.Silent == nil && !off(KindServerUnread) {
		if age := now.Sub(*srv.Unread); age >= unreadAfter {
			add(Alert{Kind: KindServerUnread, Subject: srv.Name, Age: age, Silent: true, key: problemKey(KindServerUnread, "")}, unreadAfter)
		}
	}
	if srv.Report == nil {
		return out
	}
	for _, i := range srv.Report.Problems {
		hold, sent := holds[i.Kind]
		if !sent || off(i.Kind) || i.Level != LevelProblem || i.Stale {
			continue
		}
		// By the server's own clock, which may be minutes from this one.
		if age := srv.Report.Now.Sub(i.Since); age >= hold && !old(age) {
			add(Alert{Kind: i.Kind, Subject: i.Subject, Data: i.Data, Age: age, key: problemKey(i.Kind, i.Subject), asked: srv.Report.Now}, hold)
		}
	}
	long := time.Duration(c.DoneAfterMin) * time.Minute
	if long <= 0 {
		long = defaultDoneAfter
	}
	for _, s := range srv.Report.Sessions {
		kind := sessionKind(s.Reason)
		hold, sent := sessionHold(s, long)
		if !sent || off(kind) || !sessionID.MatchString(s.ID) {
			continue
		}
		age, from := srv.Report.Now.Sub(s.Since), s.Since
		if s.ViewedAt != nil && s.ViewedAt.After(from) {
			from = *s.ViewedAt
		}
		if srv.Report.Now.Sub(from) >= hold && age < sessionNews && !old(age) {
			add(Alert{Kind: kind, Subject: s.Title, Session: &s, Age: age, Silent: s.Reason == "done" && s.Trailing, key: sessionKey(s)}, hold)
		}
	}
	return out
}

func overAlert(s Sent) Alert {
	return Alert{Node: s.Node, NodeName: s.NodeName, Kind: s.Kind, Subject: s.Subject, Silent: true, key: s.Key}
}

func dropClosed(list []Closed, o Closed) []Closed {
	return slices.DeleteFunc(slices.Clone(list), func(x Closed) bool { return x.Node == o.Node && x.Key == o.Key })
}

// compareAlerts orders lines: worst first, of one sort the newest first, and
// the same way every time.
func compareAlerts(a, b Alert) int {
	return cmp.Or(
		slices.Index(order, a.Kind)-slices.Index(order, b.Kind),
		cmp.Compare(a.Age, b.Age),
		cmp.Compare(a.NodeName, b.NodeName),
		cmp.Compare(a.key, b.key),
	)
}

// SameRecord is that a and b say the same of what was told, so that nothing
// has to be written: every write of a cluster's state goes to every manager's
// disk. Since when something is missing is only for whoever counts.
func SameRecord(a, b State) bool {
	return a.Connection == b.Connection && a.Keeper == b.Keeper && a.LastSentAt.Equal(b.LastSentAt) && sameFailure(a.Failure, b.Failure) &&
		slices.EqualFunc(a.Sent, b.Sent, func(x, y Sent) bool {
			return x.Node == y.Node && x.Key == y.Key && x.Again == y.Again && x.At.Equal(y.At)
		}) &&
		slices.EqualFunc(a.Over, b.Over, func(x, y Closed) bool {
			return x.Node == y.Node && x.Key == y.Key && x.At.Equal(y.At)
		}) &&
		slices.EqualFunc(a.Loud, b.Loud, func(x, y Loud) bool { return x.At.Equal(y.At) && x.Hushed == y.Hushed })
}

func sameFailure(a, b *Failure) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Reason == b.Reason && a.Since.Equal(b.Since)
}
