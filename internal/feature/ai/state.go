package ai

import (
	"strconv"
	"strings"
	"time"
)

// What a live session is doing: what the tool itself said where it says
// anything (reporting.go), and a guess from its silence where it does not.

// The marks a session carries in tmux, read back by listWindowsFormat in the
// one call the list makes anyway: they need no row, outlive a panel restart and
// die with the session. The tool's own are pane options, since an operator can
// open more panes beside the one it runs in; when the session was last looked
// at belongs to the session.
const (
	// MarkState is "<word> <epoch>", from Claude Code's hooks (ClaudeEvents).
	MarkState = "@sfpanel_state"
	// MarkTurn is when the work the state belongs to began.
	MarkTurn = "@sfpanel_turn"
	// MarkBell is when the pane last rang the bell, written by tmux itself
	// (recordBells). 0 is a pane whose bells are written down and that has rung
	// none yet, which is how 다시 실행 leaves it.
	MarkBell = "@sfpanel_bell"
	// MarkSeen is when a page last had the session in front of somebody (look).
	MarkSeen = "@sfpanel_seen"
)

// Why a session waits, or what a working one works at: GET /ai/sessions
// `reason`. The first four of them, and done, are also words in MarkState.
const (
	ReasonPermission = "permission" // asks for an approval
	ReasonQuestion   = "question"   // asked something
	ReasonError      = "error"      // the turn ended in an API error
	ReasonBackground = "background" // the turn is over, something it started still runs
	ReasonDone       = "done"       // the turn is over
	ReasonAttention  = "attention"  // rang the bell, which says no more than that
	ReasonStalled    = "stalled"    // background, and no new turn for stalledAfter
	ReasonQuiet      = "quiet"      // silent, and nobody said why
)

// The two words of MarkState that are no reason.
const (
	SaidReady   = "ready"
	SaidWorking = "working"
)

const (
	// workingDecay: a tool at work animates, so this much silence means that it
	// is not, and that the word saying so was lost — or never sent, as at an
	// Esc before Claude Code 2.1.335.
	workingDecay = 30 * time.Second
	stalledAfter = 30 * time.Minute
)

// sessionState is a live session's state: one of the four words the list has
// always had, why, since when, and how long the tool had worked by then.
type sessionState struct {
	State  string
	Reason string
	Since  time.Time
	Worked time.Duration
}

// seen is whether somebody has looked at the session since it got into its
// state. tmux's clock is in seconds, and a look in the same second counts as
// before: a needless reminder costs less than one that never comes.
func (s sessionState) seen(viewed time.Time) bool {
	return !s.Since.IsZero() && viewed.After(s.Since)
}

// deriveState reads the rules in this order: the shell, then what the tool
// said, then the bell, then the guess.
func deriveState(w liveWindow, now time.Time) sessionState {
	// First, whatever else is on the pane: the marks outlive a tool that was
	// killed, and 다시 실행 is offered for this state only.
	if shellNames[w.Command] {
		return sessionState{State: StateShell}
	}
	drawn, touched := notAfter(w.Activity, now), notAfter(w.Touched, now)
	if word, at, ok := readState(w.Mark, now); ok {
		return saidState(word, at, notAfter(w.Turn, now), drawn, touched, now)
	}
	bell := notAfter(w.BellAt, now)
	if w.Bell && !w.BellKept {
		// A server from before recordBells has only tmux's flag for it: raised
		// while nobody was attached, lowered by the next attach. The bell was
		// the last thing drawn, or the tool is still drawing.
		bell = drawn
	}
	if !bell.IsZero() && !touched.After(bell) {
		return sessionState{State: StateWaiting, Reason: ReasonAttention, Since: bell, Worked: between(touched, bell)}
	}
	if now.Sub(drawn) < waitingAfter {
		return sessionState{State: StateWorking}
	}
	return sessionState{State: StateWaiting, Reason: ReasonQuiet, Since: drawn}
}

// saidState is the state for a word the tool wrote, corrected where time or
// the operator has overtaken it.
func saidState(word string, at, turn, drawn, touched, now time.Time) sessionState {
	st := sessionState{State: StateWaiting, Reason: word, Since: at, Worked: between(turn, at)}
	switch word {
	case SaidReady:
		return sessionState{State: StateWaiting, Reason: ReasonQuiet, Since: at}
	case SaidWorking:
		if last := latest(at, drawn); now.Sub(last) >= workingDecay {
			return sessionState{State: StateWaiting, Reason: ReasonQuiet, Since: last}
		}
		return sessionState{State: StateWorking, Since: at}
	case ReasonBackground:
		if stalled := at.Add(stalledAfter); !now.Before(stalled) {
			st.Reason, st.Since = ReasonStalled, stalled
			return st
		}
		st.State = StateWorking
	case ReasonPermission, ReasonQuestion:
		// No event says that it was answered. Output alone does not either: a
		// subagent's approval is asked while other work goes on drawing in the
		// same pane. Somebody touched the session since, and it is drawing now.
		if touched.After(at) && now.Sub(drawn) < waitingAfter {
			return sessionState{State: StateWorking, Since: touched}
		}
	}
	return st
}

// readState reads MarkState. The account owns the tmux server it is on and can
// write anything there: only a word ClaudeEvents has, with a time and nothing
// after it, is a state.
func readState(mark string, now time.Time) (word string, at time.Time, ok bool) {
	word, stamp, _ := strings.Cut(mark, " ")
	switch word {
	case SaidReady, SaidWorking, ReasonBackground, ReasonPermission, ReasonQuestion, ReasonError, ReasonDone:
		at = notAfter(epoch(stamp), now)
		return word, at, !at.IsZero()
	}
	return "", time.Time{}, false
}

// maxEpoch is the last second of the year 9999: past it a time has no RFC 3339
// form, and one in an answer would fail the whole of it.
const maxEpoch = 253402300799

// epoch is a time from tmux's whole seconds, zero for anything that is none.
func epoch(s string) time.Time {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(min(n, maxEpoch), 0)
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
// panel guessing it: Claude Code once a hook has written one, Codex when it was
// started with codexBells, or run again with them.
func (w liveWindow) reports(tool string, now time.Time) bool {
	if _, _, ok := readState(w.Mark, now); ok {
		return true
	}
	return w.Rings || tool == ToolCodex && w.BellKept
}

// showLive puts what tmux says of a live session on its entry in the list.
func (h *Handler) showLive(s *Session, w liveWindow, now time.Time) {
	st := deriveState(w, now)
	s.State, s.Reason, s.Attached = st.State, st.Reason, w.Attached
	if !st.Since.IsZero() {
		s.Since = st.Since.UTC().Format(time.RFC3339)
	}
	s.Seen = st.seen(h.viewedAt(s.ID, w.Seen, now))
	// A tool that has gone back to its shell has nothing left to tell.
	s.Reports = st.State != StateShell && w.reports(s.Tool, now)
}
