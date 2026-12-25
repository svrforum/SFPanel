package ai

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/svrforum/SFPanel/internal/common/safe"
	"github.com/svrforum/SFPanel/internal/notify"
)

// What a live session is doing: what the tool itself said where it says
// anything (reporting.go), and a guess from its silence where it does not.

// The marks a session carries in tmux, read back by listWindowsFormat in the
// one call the list makes anyway: they need no row, outlive a panel restart and
// die with the session. The tool's own are pane options, since an operator can
// open more panes beside the one it runs in; when the session was last looked
// at belongs to the session.
const (
	// MarkState is "<word> <epoch>", from Claude Code's hooks (ClaudeEvents). The
	// panel writes it in two cases: markKilled, and saidStarted.
	MarkState = "@sfpanel_state"
	// MarkTurn is when the work the state belongs to began.
	MarkTurn = "@sfpanel_turn"
	// MarkPID is whose word MarkState and MarkTurn are: the tool's process, as
	// ToolPID names it.
	MarkPID = "@sfpanel_pid"
	// MarkAsker is who asked, where MarkState says that the session waits for an
	// answer: AskerMain, AskerAgent, or nothing where nobody said. Only the hooks
	// go by it.
	MarkAsker = "@sfpanel_asker"
	// MarkBell is when the pane last rang the bell, written by tmux itself
	// (recordBells). 0 is a pane whose bells are written down and that has rung
	// none yet, which is how 다시 실행 leaves it.
	MarkBell = "@sfpanel_bell"
	// MarkSeen is when a page last had the session in front of somebody (look).
	MarkSeen = "@sfpanel_seen"
	// MarkKey is when somebody last typed into the session, as far as that says
	// anything new (keyCommand).
	MarkKey = "@sfpanel_key"
)

// tidy is a mark as tmux prints it for the panel. The account can set one to
// anything, and lines of a list-windows are sessions: what no mark has in it is
// left out, a line break above all, and so is what is longer than any of them.
func tidy(mark string) string { return "#{s/[^a-z0-9. ]//;=48:" + mark + "}" }

// Why a session waits, or what a working one works at: GET /ai/sessions
// `reason`. The first four of them, and done, are also words in MarkState.
const (
	ReasonPermission = "permission" // asks for an approval
	ReasonQuestion   = "question"   // asked something
	ReasonError      = "error"      // the turn ended in an API error, or the tool was killed at work
	ReasonBackground = "background" // the turn is over, something it started still runs
	ReasonDone       = "done"       // the turn is over
	ReasonAttention  = "attention"  // rang the bell, which says no more than that
	ReasonQuiet      = "quiet"      // silent, and nobody said why
)

// The words of MarkState that are no reason.
const (
	SaidReady   = "ready"
	SaidWorking = "working"
	// SaidShells is the turn being over with nothing left running but shells: a
	// build that somebody waits for, or a dev server that runs all day.
	SaidShells = "shells"
	// saidStarted is no state either: 다시 실행 has typed a Claude Code there that
	// has the hooks, and it has not said anything yet.
	saidStarted = "started"
)

const (
	// workingDecay: a tool at work animates, so this much silence means that it
	// is not, and that the word saying so was lost.
	workingDecay = 30 * time.Second
	// trailingAfter: a shell that has been behind a finished turn for this long
	// is one that is left running, and the turn counts as over.
	trailingAfter = 30 * time.Minute
	// attentionLimit bounds what AttentionSessions waits for tmux, and
	// secondLook is how long after a server hung up it asks once more.
	attentionLimit = 3 * time.Second
	secondLook     = 200 * time.Millisecond
)

// sessionState is a live session's state: one of the four words the list has
// always had, why, since when, and how long the tool had worked by then.
type sessionState struct {
	State  string
	Reason string
	Since  time.Time
	Worked time.Duration
	// Trailing is a turn that is over with a shell still running behind it.
	Trailing bool
}

// seen is whether somebody has looked at the session since it got into its
// state. A look is written down in seconds, and one in the same second counts as
// before: a needless reminder costs less than one that never comes.
func (s sessionState) seen(viewed time.Time) bool {
	return !s.Since.IsZero() && viewed.After(s.Since)
}

// deriveState reads the rules in this order: the shell, then what the tool
// said, then the bell, then the guess.
func deriveState(w liveWindow, now time.Time) sessionState {
	drawn, typed := notAfter(w.Activity, now), notAfter(w.Typed, now)
	if w.atShell() {
		return shellState(w, drawn, now)
	}
	if word, at, ok := w.said(now); ok {
		return saidState(word, at, notAfter(w.Turn, now), drawn, typed, now)
	}
	bell := notAfter(w.BellAt, now)
	if w.Bell && !w.BellKept {
		// A server from before recordBells has only tmux's flag for it: raised
		// while nobody was attached, lowered by the next attach. The bell was
		// the last thing drawn, or the tool is still drawing.
		bell = drawn
	}
	// tmux has the bell in whole seconds: a key in the same one counts as before.
	if !bell.IsZero() && !typed.Truncate(time.Second).After(bell) {
		return sessionState{State: StateWaiting, Reason: ReasonAttention, Since: bell, Worked: between(typed, bell)}
	}
	if now.Sub(drawn) < waitingAfter {
		return sessionState{State: StateWorking}
	}
	return sessionState{State: StateWaiting, Reason: ReasonQuiet, Since: drawn}
}

// shellState is the state of a pane that is at a shell: its tool has ended, or
// is suspended, and there is nothing to wait for. Unless the tool was killed at
// work. One that ends takes its marks away, so marks whose tool is no more are
// of one that could not. When it was killed is not known better than from the
// shell, which has drawn its prompt since; markKilled keeps that time.
func shellState(w liveWindow, drawn, now time.Time) sessionState {
	if word, at, ok := readState(w.Mark, now); ok && w.Writer == writerGone {
		switch word {
		case SaidWorking, SaidShells, ReasonBackground, ReasonPermission, ReasonQuestion:
			at = latest(at, drawn)
			fallthrough
		case ReasonError:
			return sessionState{State: StateWaiting, Reason: ReasonError, Since: at, Worked: between(notAfter(w.Turn, now), at)}
		}
	}
	return sessionState{State: StateShell}
}

// saidState is the state for a word the tool wrote, corrected where time or
// the operator has overtaken it.
func saidState(word string, at, turn, drawn, typed, now time.Time) sessionState {
	st := sessionState{State: StateWaiting, Reason: word, Since: at, Worked: between(turn, at)}
	switch word {
	case SaidReady:
		return sessionState{State: StateWaiting, Reason: ReasonQuiet, Since: at}
	case SaidWorking:
		if last := latest(at, drawn); now.Sub(last) >= workingDecay {
			return sessionState{State: StateWaiting, Reason: ReasonQuiet, Since: last}
		}
		return sessionState{State: StateWorking, Since: at}
	case SaidShells:
		if now.Sub(at) >= trailingAfter {
			// Since the turn ended, not since now: somebody who has looked at the
			// session in between has seen that.
			st.Reason, st.Trailing = ReasonDone, true
			return st
		}
		st.State, st.Reason = StateWorking, ReasonBackground
	case ReasonBackground:
		st.State = StateWorking
	case ReasonPermission, ReasonQuestion:
		// No event says that it was answered. Output alone does not either: a
		// subagent's approval is asked while other work goes on drawing in the
		// same pane. So somebody has typed since, and it has gone on drawing from
		// then until now: longer than the one redraw that an arrow key in the
		// dialog brings.
		if typed.After(at) && drawn.Sub(typed) >= waitingAfter && now.Sub(drawn) < waitingAfter {
			return sessionState{State: StateWorking, Since: typed}
		}
	}
	return st
}

// said is what the tool in the window last wrote of itself; ok=false is that it
// wrote nothing. The word of one that was killed or suspended is not that of
// what runs there now: started by hand, that one would never take it back.
func (w liveWindow) said(now time.Time) (word string, at time.Time, ok bool) {
	if w.Writer != writerThere {
		return "", time.Time{}, false
	}
	return readState(w.Mark, now)
}

// readState reads MarkState. The account owns the tmux server it is on and can
// write anything there: only a word ClaudeEvents has, with a time and nothing
// after it, is a state.
func readState(mark string, now time.Time) (word string, at time.Time, ok bool) {
	word, stamp, _ := strings.Cut(mark, " ")
	switch word {
	case SaidReady, SaidWorking, SaidShells, ReasonBackground, ReasonPermission, ReasonQuestion, ReasonError, ReasonDone:
		at = notAfter(epoch(stamp), now)
		return word, at, !at.IsZero()
	}
	return "", time.Time{}, false
}

// asks is whether the word is that the tool waits for an answer.
func asks(word string) bool { return word == ReasonPermission || word == ReasonQuestion }

// maxEpoch is the last second of the year 9999: past it a time has no RFC 3339
// form, and one in an answer would fail the whole of it.
const maxEpoch = 253402300799

// epoch is a time from tmux's whole seconds or from a Stamp, zero for anything
// that is neither.
func epoch(s string) time.Time {
	whole, part, split := strings.Cut(s, ".")
	n, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	var ms uint64
	if split {
		if ms, err = strconv.ParseUint(part, 10, 64); err != nil || len(part) != 3 {
			return time.Time{}
		}
	}
	return time.Unix(min(n, maxEpoch), int64(ms)*int64(time.Millisecond))
}

// Stamp is the way back: a time as the marks have it, 0 for none. It has the
// milliseconds, where there are any, because a question and its answer can be
// less than a second apart.
func Stamp(t time.Time) string {
	if t.IsZero() {
		return "0"
	}
	s := strconv.FormatInt(t.Unix(), 10)
	if ms := t.Nanosecond() / int(time.Millisecond); ms > 0 {
		s += fmt.Sprintf(".%03d", ms)
	}
	return s
}

// notAfter keeps a time out of the future, where a clock that was set back —
// or an option somebody wrote — would hold a state for as long as it takes.
func notAfter(t, now time.Time) time.Time {
	if t.After(now) {
		return now
	}
	return t
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// between is how long it was from one moment to the other, 0 when either is
// unknown or they come the wrong way round.
func between(from, to time.Time) time.Duration {
	if from.IsZero() || !to.After(from) {
		return 0
	}
	return to.Sub(from)
}

// reports is whether the tool in the window tells its state, rather than the
// panel guessing it: it has told one, or it was started with what it takes and
// has had nothing to tell yet. What somebody starts by hand once that tool has
// ended was not.
func (w liveWindow) reports(tool string, launch LaunchOptions, now time.Time) bool {
	if w.atShell() {
		return false
	}
	if _, _, ok := w.said(now); ok {
		return true
	}
	if w.Writer == writerThere && (w.Hooked || strings.HasPrefix(w.Mark, saidStarted+" ")) {
		return true
	}
	return (w.Rings || tool == ToolCodex && w.BellKept) && !silencesBells(launch)
}

// stateOf is what a live session is doing, by what tmux says and by what this
// panel knows of who types there.
func (h *Handler) stateOf(id string, w liveWindow, now time.Time) sessionState {
	w.Typed = h.typedAt(id, w.Typed, now)
	return deriveState(w, now)
}

// showLive puts what tmux says of a live session on its entry in the list.
func (h *Handler) showLive(s *Session, acct Account, w liveWindow, now time.Time) {
	st := h.stateOf(s.ID, w, now)
	h.keepLook(acct, s.ID, st, now)
	h.keepKey(acct, s.ID, w, now)
	h.putRight(acct, s.ID, s.Tool, w, st)
	s.State, s.Reason, s.Trailing, s.Attached = st.State, st.Reason, st.Trailing, w.Attached
	if !st.Since.IsZero() {
		s.Since = st.Since.UTC().Format(time.RFC3339)
	}
	s.Seen = st.seen(h.viewedAt(s.ID, w.Seen, now))
	var launch LaunchOptions
	if s.Launch != nil {
		launch = *s.Launch
	}
	s.Reports = w.reports(s.Tool, launch, now)
	s.WouldReport = !w.atShell() && h.wouldReport(acct, s.Tool, launch, !s.Reports)
}

// AttentionSessions is what this server's sessions have to say to an operator
// who is elsewhere: the waiting ones nobody has looked at since, longest
// waiting first, how many are at work, and how many are only guessed at.
//
// It is asked for ever and by nobody in particular — Home, and the leader's
// round — so it differs from the list in three things: tmux has attentionLimit
// to answer; an account whose server did not is an error, not an account
// without sessions, with what the other accounts said still returned beside it;
// and no row is stamped as ended on the strength of it.
func (h *Handler) AttentionSessions(ctx context.Context) (notify.SessionsSeen, error) {
	saw := notify.SessionsSeen{Items: []notify.SessionItem{}}
	if !h.Cmd.Exists("tmux") {
		return saw, nil // no tmux, no sessions: nothing went unread
	}
	list, err := listSessionRows(h.DB)
	if err != nil {
		return saw, fmt.Errorf("ai: read the sessions: %w", err)
	}
	rows := make(map[string]sessionRow, len(list))
	for _, r := range list {
		rows[r.ID] = r
	}

	ctx, cancel := context.WithTimeout(ctx, attentionLimit)
	defer cancel()
	// A server has a socket in a directory of its account's, so these accounts
	// are all there is to ask.
	accts := h.socketAccounts()
	live, errs := make([]map[string]liveWindow, len(accts)), make([]error, len(accts))
	var wg sync.WaitGroup
	for i, acct := range accts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			live[i], errs[i] = h.askWindows(ctx, acct)
		}()
	}
	wg.Wait()

	now := h.now()
	for i, acct := range accts {
		for id, w := range live[i] {
			row, known := rows[id]
			// The row says whose session it is: an account can give a session on
			// its own server any name it likes.
			if !validSessionID(id) || known && row.RunAs != acct.Name {
				continue
			}
			if !known { // as the list shows it (sessionsSnapshot)
				row = sessionRow{Tool: ToolShell, Title: id}
			}
			st := h.stateOf(id, w, now)
			h.keepLook(acct, id, st, now)
			h.keepKey(acct, id, w, now)
			h.putRight(acct, id, row.Tool, w, st)
			launch, err := decodeLaunch(row.Launch)
			if err != nil {
				slog.Debug("ai stored launch options unreadable", "component", "ai", "id", id, "err", err)
			}
			reports := w.reports(row.Tool, launch, now)
			if !w.atShell() && !reports && h.wouldReport(acct, row.Tool, launch, true) {
				saw.Guessing++
			}
			if st.State == StateWorking {
				// Anything that keeps drawing looks like work to the guess: top
				// in a shell session would be at it for ever.
				if slices.Contains(cliTools, row.Tool) || reports {
					saw.Working++
				}
				continue
			}
			if st.State != StateWaiting || st.Reason == ReasonQuiet {
				continue
			}
			viewed := h.viewedAt(id, w.Seen, now)
			// Looking settles everything but what waits for an answer.
			if st.seen(viewed) && !asks(st.Reason) {
				continue
			}
			item := notify.SessionItem{ID: id, Title: row.Title, Tool: row.Tool, Reason: st.Reason, Trailing: st.Trailing,
				Since: st.Since.UTC().Truncate(time.Second), WorkedS: int(st.Worked / time.Second)}
			if !viewed.IsZero() {
				at := viewed.UTC().Truncate(time.Second)
				item.ViewedAt = &at
			}
			saw.Items = append(saw.Items, item)
		}
	}
	slices.SortFunc(saw.Items, func(a, b notify.SessionItem) int {
		return cmp.Or(a.Since.Compare(b.Since), strings.Compare(a.ID, b.ID))
	})
	return saw, errors.Join(errs...)
}

// windowsQuestion is one list-windows on its way to an account's server.
type windowsQuestion struct {
	done chan struct{} // closed once out and err are there
	out  string
	err  error
}

// askWindows is liveWindows for a caller that goes on without the answer. It
// returns when ctx is done, and it tells a server that is not there, which has
// no sessions, from one that did not answer, whose sessions are unknown.
//
// Home and the leader's round ask the same thing, and a server that answers
// nothing, a stopped one or an old one after tmux was upgraded, takes every
// client's whole limit: whoever asks while a question is on its way waits on
// that one.
func (h *Handler) askWindows(ctx context.Context, acct Account) (map[string]liveWindow, error) {
	if _, err := os.Stat(h.socketPath(acct)); os.IsNotExist(err) {
		return nil, nil // nothing started since the boot: /run is a tmpfs
	}
	h.askMu.Lock()
	q := h.asking[acct.Name]
	if q == nil {
		q = &windowsQuestion{done: make(chan struct{})}
		if h.asking == nil {
			h.asking = map[string]*windowsQuestion{}
		}
		h.asking[acct.Name] = q
		safe.Go("ai-sessions", func() {
			defer func() {
				h.askMu.Lock()
				delete(h.asking, acct.Name)
				h.askMu.Unlock()
				close(q.done)
			}()
			// Not the caller's context: others may be waiting on the answer too.
			limit, cancel := context.WithTimeout(context.Background(), attentionLimit)
			defer cancel()
			name, argv := h.tmuxCmd(acct)
			argv = append(argv, "list-windows", "-a", "-F", listWindowsFormat)
			q.out, q.err = h.Cmd.RunCtx(limit, name, argv...)
			if q.err != nil && limit.Err() == nil && !noServer(q.out) {
				// A server that is just leaving with its last session hangs up on
				// the client for a few milliseconds, and then there is none.
				time.Sleep(secondLook)
				q.out, q.err = h.Cmd.RunCtx(limit, name, argv...)
			}
		})
	}
	h.askMu.Unlock()
	select {
	case <-q.done:
	case <-ctx.Done():
		return nil, fmt.Errorf("ai: tmux of %s did not answer: %w", acct.Name, ctx.Err())
	}
	if q.err != nil {
		if noServer(q.out) {
			return nil, nil
		}
		// Without what tmux printed: this error goes into logs.
		return nil, fmt.Errorf("ai: tmux of %s did not answer: %w", acct.Name, q.err)
	}
	return parseListWindows(q.out), nil
}

// noServer is tmux saying that nothing listens on the socket: the server left
// with its last session, and the socket stays behind (or was gone by the time
// tmux looked). Any other failure is not that answer.
func noServer(out string) bool {
	return strings.Contains(out, "no server running on ") ||
		strings.Contains(out, "error connecting to ") && strings.Contains(out, "(No such file or directory)")
}
