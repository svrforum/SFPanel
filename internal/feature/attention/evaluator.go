// Package attention works out what this server has to say needs the operator:
// what is wrong, what would be good to set up, and what somebody has put aside.
// Home asks every server for it, and the leader sends what is new (package
// alert, which may call this one and is never called by it).
package attention

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/svrforum/SFPanel/internal/common/safe"
	"github.com/svrforum/SFPanel/internal/notify"
)

const (
	// goodFor is how long an answer serves whoever asks next.
	goodFor = 10 * time.Second
	// budget is what all sources have together, side by side. One that hangs
	// costs that, and only its own part of the answer.
	budget = 4 * time.Second
	// A look of the panel's own accord: what has no time of its own, a disk or
	// an array, is then dated right to within that, whoever looks and when.
	firstLook = time.Minute
	lookEvery = 5 * time.Minute
)

// ErrItemGone is an item that is over, or that has happened anew since the page
// was drawn.
var ErrItemGone = errors.New("the item is over or has changed")

// kindFullest is no item: how full the fullest filesystem is, whatever that is.
const kindFullest = "fullest"

// found is one thing as its source sees it now.
type found struct {
	kind, subject string
	level         string    // LevelProblem where empty
	at            time.Time // when it began, or last happened; zero where nothing tells
	data          notify.Data
}

// probe is one source: what it reads, and which of the kept items are its own.
type probe struct {
	source string // what Report.Unread calls it, "" for one that is not told of
	owns   func(kind, subject string) bool
	read   func(ctx context.Context) ([]found, error)
}

// Evaluator answers for this server. Its sources are fields so that a test, or
// an agent, can do without.
type Evaluator struct {
	DB       *sql.DB
	Probes   []probe
	Sessions func(context.Context) (notify.SessionsSeen, error)
	Now      func() time.Time

	mu      sync.Mutex
	answer  notify.Report
	at      time.Time
	looking chan struct{} // closed once the look under way is over

	work sync.Mutex // one at a time writes the tables and the answer that goes with them
	seen look
	busy sync.Map // probe index → still reading, from a look that gave up on it
}

// look is what the sources said, kept for an answer that has to be made anew
// after something was put aside, and for a source that cannot be read next time.
type look struct {
	at       time.Time
	found    [][]found
	failed   []bool
	sessions notify.SessionsSeen
	unread   bool // the sessions
}

func (l *look) take(i int, found []found, err error, source string) {
	l.found[i], l.failed[i] = found, err != nil
	if err != nil {
		slog.Debug("a source of what needs attention could not be read", "component", "attention", "source", source, "error", err)
	}
}

func (e *Evaluator) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Report is what needs the operator, no older than goodFor. It is worked out
// apart from whoever asks: one that leaves does not take it from the others.
func (e *Evaluator) Report(ctx context.Context) notify.Report {
	e.mu.Lock()
	if !e.at.IsZero() && e.now().Sub(e.at) < goodFor {
		defer e.mu.Unlock()
		return e.told()
	}
	if e.looking == nil {
		done := make(chan struct{})
		e.looking = done
		safe.Go("attention", func() {
			defer func() {
				e.mu.Lock()
				e.looking = nil
				e.mu.Unlock()
				close(done)
			}()
			e.look()
		})
	}
	looking := e.looking
	e.mu.Unlock()
	select {
	case <-looking:
	case <-ctx.Done():
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.told()
}

// told is the answer there is; one with nothing in it knows of nothing. mu is held.
func (e *Evaluator) told() notify.Report {
	if !e.at.IsZero() {
		r := e.answer
		r.Now = e.now()
		return r
	}
	r := notify.NewReport(e.now())
	for _, p := range e.Probes {
		r.Unread = addOnce(r.Unread, p.source)
	}
	return r
}

func addOnce(list []string, name string) []string {
	if name == "" || slices.Contains(list, name) {
		return list
	}
	return append(list, name)
}

// Run looks now and then whoever asks, until ctx ends.
func (e *Evaluator) Run(ctx context.Context) {
	for wait := firstLook; ; wait = lookEvery {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			e.Report(ctx)
		}
	}
}

// look asks every source at once and makes the answer of what they said.
func (e *Evaluator) look() {
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	now := e.now()
	next := look{at: now, found: make([][]found, len(e.Probes)), failed: make([]bool, len(e.Probes))}

	type said struct {
		i     int
		found []found
		err   error
	}
	answers := make(chan said, len(e.Probes))
	waiting := 0
	for i, p := range e.Probes {
		next.failed[i] = true // until it answers
		if _, stuck := e.busy.LoadOrStore(i, true); stuck {
			continue
		}
		waiting++
		safe.Go("attention-source", func() {
			out := said{i: i, err: errors.New("the source panicked")}
			defer func() {
				e.busy.Delete(i) // before the answer: the next look may follow at once
				answers <- out
			}()
			out.found, out.err = p.read(ctx)
		})
	}
	told := make(chan error, 1)
	var seen notify.SessionsSeen
	if e.Sessions != nil {
		safe.Go("attention-sessions", func() {
			err := errors.New("the source panicked")
			var s notify.SessionsSeen
			defer func() { seen = s; told <- err }()
			s, err = e.Sessions(ctx)
		})
	} else {
		told <- nil
	}

	e.work.Lock()
	before := e.seen
	e.work.Unlock()
	next.unread = true
	sessions := told // nil once they have answered
	for waiting > 0 || sessions != nil {
		// One that is in when the time is up counts: select picks either.
		select {
		case a := <-answers:
			waiting--
			next.take(a.i, a.found, a.err, e.Probes[a.i].source)
			continue
		case err := <-sessions:
			next.sessions, next.unread, sessions = seen, err != nil, nil
			continue
		default:
		}
		select {
		case a := <-answers:
			waiting--
			next.take(a.i, a.found, a.err, e.Probes[a.i].source)
		case err := <-sessions:
			next.sessions, next.unread, sessions = seen, err != nil, nil
		case <-ctx.Done():
			waiting, sessions = 0, nil
		}
	}
	// What a source said last stands until it can be read again.
	for i := range e.Probes {
		if next.failed[i] && len(before.found) == len(e.Probes) {
			for _, f := range before.found[i] {
				if !slices.ContainsFunc(next.found[i], func(n found) bool { return n.kind == f.kind && n.subject == f.subject }) {
					next.found[i] = append(next.found[i], f)
				}
			}
		}
	}

	e.work.Lock()
	defer e.work.Unlock()
	e.seen = next
	e.settle()
}

// settle makes the answer of what was seen and what is kept of it. work is held.
func (e *Evaluator) settle() {
	now := e.now()
	r := notify.NewReport(now)
	err := e.keep(&r, now)
	if err != nil {
		slog.Warn("could not keep what needs attention", "component", "attention", "error", err)
		r = notify.NewReport(now)
		for _, p := range e.Probes {
			r.Unread = addOnce(r.Unread, p.source)
		}
	}
	for i, p := range e.Probes {
		if e.seen.failed[i] {
			r.Unread = addOnce(r.Unread, p.source)
		}
	}
	if e.seen.unread {
		r.Unread = addOnce(r.Unread, notify.SourceSessions)
	}
	r.Working, r.Guessing = e.seen.sessions.Working, e.seen.sessions.Guessing
	r.Sessions = append(r.Sessions, e.seen.sessions.Items...)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answer, e.at = r, e.seen.at
}

func byAge(a, b notify.Item) int {
	return cmp.Or(a.Since.Compare(b.Since), strings.Compare(a.Kind, b.Kind), strings.Compare(a.Subject, b.Subject))
}
