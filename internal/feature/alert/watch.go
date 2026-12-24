package alert

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/svrforum/SFPanel/internal/feature/alert/channels"
	"github.com/svrforum/SFPanel/internal/notify"
)

// The panel's own alerts, sent. Every half minute the leader, or a panel on its
// own, asks every server what needs the operator (GET /system/attention, which
// Home asks too), has notify.Decide say what of it is to be told, and sends
// that over the alert connection.

const (
	watchEvery = 30 * time.Second
	// askLimit is how long one server may take to answer, and askAtOnce how
	// many are asked side by side.
	askLimit  = 10 * time.Second
	askAtOnce = 16
	// countLimit is how long the operator waits for the number in the message a
	// connection is made with (Problems).
	countLimit = 3 * time.Second
	// deliverLimit is for one message, the second try under a new chat ID or
	// without the button included.
	deliverLimit = 25 * time.Second
	// aloneAfter is how long a manager is without a leader before it says so
	// itself. An election takes twenty seconds, and an update of every manager
	// never leaves them without one for longer.
	aloneAfter = 5 * time.Minute
)

// retries are the waits after a message that did not go out; the last one is
// kept to.
var retries = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 15 * time.Minute}

// watched is a server as it is before it has been asked.
type watched struct {
	notify.Server
	Hosts []string // the addresses it is at
}

// watchEnv is what the watch needs of the panel around it.
type watchEnv interface {
	// Stand is who keeps the connection and where this server stands, and ID
	// what the cluster knows it by, "" on a panel on its own.
	Stand() (connectionStore, place)
	ID() string
	// Leads asks the other managers whether this one still leads: a leader that
	// has been cut off does not know yet.
	Leads() bool
	// Servers are the servers there are and what their signals say of them.
	Servers(now time.Time) []watched
	// Ask is what one of them says needs the operator. old is one whose version
	// has no answer to give.
	Ask(ctx context.Context, id string) (rep *notify.Report, old bool, err error)
	// Leaderless is that nobody leads, as far as this manager can see; Name is
	// what it is called.
	Leaderless() bool
	Name() string
	// SaidAlone keeps, on this server alone and over a restart, whether it has
	// told the operator that it is cut off.
	SaidAlone() bool
	SetSaidAlone(said bool) error
}

// Watch is the one that asks and sends. A round begins when the one before it
// has ended.
type Watch struct {
	env  watchEnv
	send func(ctx context.Context, conn *notify.Connection, m channels.Message) error
	now  func() time.Time

	// state is what has been told, as the last round left it: what the store
	// has, and since when something is missing, which is not worth a write. A
	// state that could not be written is ahead of the store.
	state notify.State
	ahead bool
	// silent and unread are since when a server that is heard does not answer,
	// and cannot read a source of its own.
	silent map[string]time.Time
	unread map[string]map[string]time.Time

	failures int
	retryAt  time.Time
	tried    time.Time // UpdatedAt of the connection those are of

	lost time.Time // since when this manager sees no leader

	said map[string]string // what was logged last, so that it is logged once
}

// Run asks and sends until ctx ends.
func (w *Watch) Run(ctx context.Context) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.guarded(ctx)
		}
	}
}

// guarded is a round that may panic: the alerts must not end with it, unseen,
// until the panel is started again.
func (w *Watch) guarded(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			logger().Error("a round of the alerts panicked", "panic", r, "stack", string(debug.Stack()))
		}
	}()
	w.round(ctx)
}

func (w *Watch) round(ctx context.Context) {
	now := w.now()
	store, p := w.env.Stand()
	switch {
	case p.down:
		return
	case !p.leader:
		// Whoever leads now goes by what was written, and so will this server
		// when it leads again.
		w.state, w.ahead, w.silent, w.unread = notify.State{}, false, nil, nil
		w.withoutLeader(ctx, store, now)
		return
	}
	w.lost = time.Time{}
	w.sayBack(ctx, store)
	if !p.caughtUp {
		return
	}
	conn, stored, ok := w.load(store)
	if !ok {
		return
	}
	if conn == nil {
		w.state, w.ahead = notify.State{}, false
		return
	}
	w.takeUp(stored)
	// Written once for each time it leads, whether or not there is anything to
	// tell: until then nobody can see that this leader sends.
	w.state.Keeper = w.env.ID()

	servers := w.look(ctx, now)
	if ctx.Err() != nil {
		return
	}
	plain := make([]notify.Server, len(servers))
	for i, s := range servers {
		plain[i] = s.Server
	}
	r := notify.Decide(now, *conn, w.state, plain)
	if r.Empty() {
		w.keep(store, stored, r.Told)
		return
	}
	if !conn.UpdatedAt.Equal(w.tried) {
		w.failures, w.retryAt, w.tried = 0, time.Time{}, conn.UpdatedAt
	}
	if now.Before(w.retryAt) {
		w.keep(store, stored, r.Kept)
		return
	}
	if !w.env.Leads() {
		return
	}
	next, err := w.tell(ctx, store, conn, r, notify.Place{Cluster: len(servers) > 1, Unlinked: unlinked(conn.BaseURL, servers)})
	if ctx.Err() != nil && err != nil {
		return // the panel is stopping: nobody refused anything
	}
	w.settle(&next, err, now)
	w.keep(store, stored, next)
}

// tell sends what a round comes to and returns the state it leaves behind: a
// message that went out stays told, whatever becomes of the other.
func (w *Watch) tell(ctx context.Context, store connectionStore, conn *notify.Connection, r notify.Round, p notify.Place) (notify.State, error) {
	at := r.Kept
	for _, m := range notify.Compose(*conn, r, p) {
		if err := w.deliver(ctx, store, conn, m); err != nil {
			return at, err
		}
		if !m.Silent {
			at = r.Rung
		}
	}
	return r.Told, nil
}

// deliver sends one message, and saves the ID a chat has moved to.
func (w *Watch) deliver(ctx context.Context, store connectionStore, conn *notify.Connection, m notify.Message) error {
	ctx, cancel := context.WithTimeout(ctx, deliverLimit)
	defer cancel()
	chat := conn.ChatID
	err := w.send(ctx, conn, channels.Message(m))
	if conn.ChatID != chat {
		if err := saveMove(store, conn.ID, chat, conn.ChatID); err != nil {
			logger().Warn("the new ID of the alerts' chat was not saved", "error", err)
		}
	}
	return err
}

// saveMove writes the new ID of a chat into the connection as it now is, which
// the operator may have changed since the round began.
func saveMove(store connectionStore, id, from, to string) error {
	c, err := store.AlertConnection()
	if err != nil || c == nil || c.ID != id || c.ChatID != from {
		return err
	}
	c.ChatID = to
	return store.PutAlertConnection(*c)
}

// settle notes in st how the sending went, and when to try again.
func (w *Watch) settle(st *notify.State, err error, now time.Time) {
	if err == nil {
		st.LastSentAt, st.Failure = now.UTC(), nil
		w.failures, w.retryAt = 0, time.Time{}
		return
	}
	reason, wait := channels.ReasonOther, retries[min(w.failures, len(retries)-1)]
	var se *channels.SendError
	if errors.As(err, &se) {
		reason, wait = se.Reason, max(wait, se.RetryAfter)
	}
	w.failures++
	w.retryAt = now.Add(wait)
	if st.Failure == nil || st.Failure.Reason != reason {
		st.Failure = &notify.Failure{Reason: reason, Since: now.UTC()}
		logger().Warn("an alert message did not go out", "reason", reason)
	}
}

func (w *Watch) load(store connectionStore) (*notify.Connection, notify.State, bool) {
	conn, err := store.AlertConnection()
	var st notify.State
	if err == nil && conn != nil {
		st, err = store.AlertState()
	}
	if err != nil {
		w.logOnce("store", "the alert connection could not be read", err.Error())
		return nil, st, false
	}
	w.logOnce("store", "", "")
	return conn, st, true
}

// takeUp goes on from what is stored, with since when each thing is missing,
// which is not stored; or from what could not be stored the last time.
func (w *Watch) takeUp(stored notify.State) {
	if w.ahead && w.state.Connection == stored.Connection {
		return
	}
	missing := map[string]*time.Time{}
	if w.state.Connection == stored.Connection {
		for _, s := range w.state.Sent {
			missing[s.Node+"/"+s.Key] = s.MissingSince
		}
	}
	w.state, w.ahead = stored, false
	w.state.Sent = slices.Clone(stored.Sent)
	for i := range w.state.Sent {
		s := &w.state.Sent[i]
		s.MissingSince = missing[s.Node+"/"+s.Key]
	}
}

// keep makes next the state, and writes it if it says anything new. A round
// takes some seconds, and the operator may be at the settings page for them:
// what was sent from there meanwhile stays written.
func (w *Watch) keep(store connectionStore, stored, next notify.State) {
	w.state = next
	if !w.ahead && notify.SameRecord(stored, next) {
		return
	}
	err := store.UpdateAlertState(func(st *notify.State) {
		if st.Connection != next.Connection {
			return // that of another chat by now, which was told none of it
		}
		if st.LastSentAt.After(next.LastSentAt) {
			next.LastSentAt, next.Failure = st.LastSentAt, st.Failure
		}
		*st, w.state = next, next
	})
	w.ahead = err != nil
	if err != nil {
		logger().Warn("what the alerts have told could not be saved: it is tried again", "error", err)
	}
}

// look asks every server, and works out which of them cannot be read.
func (w *Watch) look(ctx context.Context, now time.Time) []watched {
	servers := w.env.Servers(now)
	answers := askAll(ctx, w.env, servers)
	silent, unread := map[string]time.Time{}, map[string]map[string]time.Time{}
	since := func(m map[string]time.Time, key string) time.Time {
		if at, ok := m[key]; ok {
			return at
		}
		return now
	}
	for i := range servers {
		s, a := &servers[i], answers[i]
		switch {
		case a.err == nil:
			// It answers, so it is there, whatever its signals say.
			s.Heard, s.Silent = true, nil
			if a.old {
				break
			}
			s.Report = a.rep
			if len(a.rep.Unread) == 0 {
				break
			}
			unread[s.ID] = map[string]time.Time{}
			for _, source := range a.rep.Unread {
				at := since(w.unread[s.ID], source)
				unread[s.ID][source] = at
				if s.Unread == nil || at.Before(*s.Unread) {
					s.Unread = &at
				}
			}
		case s.Silent == nil && s.Heard:
			at := since(w.silent, s.ID)
			silent[s.ID] = at
			s.Unread = &at
			unread[s.ID] = w.unread[s.ID] // it may be the same still
		}
	}
	w.silent, w.unread = silent, unread
	return servers
}

type answer struct {
	rep *notify.Report
	old bool
	err error
}

func askAll(ctx context.Context, env watchEnv, servers []watched) []answer {
	out := make([]answer, len(servers))
	slots := make(chan struct{}, askAtOnce)
	var wg sync.WaitGroup
	for i := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, askLimit)
			defer cancel()
			out[i].rep, out[i].old, out[i].err = env.Ask(ctx, servers[i].ID)
			if out[i].err == nil && !out[i].old && out[i].rep == nil {
				out[i].err = errors.New("no report")
			}
		}()
	}
	wg.Wait()
	return out
}

// Problems is how many things need the operator on all servers together, for
// the message a connection is made with; known is false when a server that is
// not off did not say.
func (w *Watch) Problems(ctx context.Context) (n int, known bool) {
	ctx, cancel := context.WithTimeout(ctx, countLimit)
	defer cancel()
	servers := w.env.Servers(w.now())
	for i, a := range askAll(ctx, w.env, servers) {
		switch {
		case a.err == nil && !a.old:
			n += len(a.rep.Problems)
		case a.err != nil && servers[i].Silent != nil:
			if !servers[i].Aside {
				n++
			}
		default:
			return 0, false
		}
	}
	return n, true
}

// unlinked reports whether base, the panel's address in the links, is that of a
// server that is off.
func unlinked(base string, servers []watched) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(servers, func(s watched) bool { return s.Silent != nil && slices.Contains(s.Hosts, u.Hostname()) })
}

// ---- A manager that is left alone ----
//
// Most of the managers can be gone together, two of them being on one machine.
// Then nobody leads, nobody sends, and the worst of all failures would be the
// quietest. So the one that is left says that much itself, by its own copy of
// the connection, and says when it is over.

func (w *Watch) withoutLeader(ctx context.Context, store connectionStore, now time.Time) {
	if !w.env.Leaderless() {
		w.lost = time.Time{}
		w.sayBack(ctx, store)
		return
	}
	if w.lost.IsZero() {
		w.lost = now
	}
	if now.Sub(w.lost) < aloneAfter || w.env.SaidAlone() || now.Before(w.retryAt) {
		return
	}
	conn, _, ok := w.load(store)
	if !ok || conn == nil {
		return
	}
	if err := w.alone(ctx, conn, notify.LeaderLost(*conn, w.env.Name())); err != nil {
		wait := retries[min(w.failures, len(retries)-1)]
		w.failures++
		w.retryAt = now.Add(wait)
		return
	}
	w.failures, w.retryAt = 0, time.Time{}
	if err := w.env.SetSaidAlone(true); err != nil {
		logger().Warn("that the operator was told of the lost leader could not be saved", "error", err)
	}
}

// sayBack ends what withoutLeader began.
func (w *Watch) sayBack(ctx context.Context, store connectionStore) {
	if !w.env.SaidAlone() {
		return
	}
	conn, _, ok := w.load(store)
	if !ok {
		return
	}
	if conn != nil {
		if err := w.alone(ctx, conn, notify.LeaderBack(*conn, w.env.Name())); err != nil {
			return // the next round tries again
		}
	}
	if err := w.env.SetSaidAlone(false); err != nil {
		logger().Warn("that the operator was told of the leader's return could not be saved", "error", err)
	}
}

// alone sends without a leader, which is why it saves nothing in the cluster.
func (w *Watch) alone(ctx context.Context, conn *notify.Connection, m notify.Message) error {
	ctx, cancel := context.WithTimeout(ctx, deliverLimit)
	defer cancel()
	err := w.send(ctx, conn, channels.Message(m))
	if err != nil {
		w.logOnce("alone", "a manager without a leader could not say so", err.Error())
	}
	return err
}

// logOnce logs msg for what, unless it is what was logged last; an empty msg
// is that all is well again.
func (w *Watch) logOnce(what, msg, why string) {
	if w.said[what] == msg+why {
		return
	}
	if w.said == nil {
		w.said = map[string]string{}
	}
	w.said[what] = msg + why
	if msg != "" {
		logger().Warn(msg, slog.String("error", why))
	}
}
