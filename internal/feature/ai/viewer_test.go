package ai

import (
	"context"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

// browserPage is the terminal page on one session: a real attach, over its
// WebSocket.
type browserPage struct {
	t   *testing.T
	ws  *websocket.Conn
	got atomic.Int64 // how many bytes it was sent to draw
}

// browser opens pages on the handler's sessions.
func browser(t *testing.T, h *Handler) (open func(id string) *browserPage) {
	t.Helper()
	e := echo.New()
	e.GET("/ws/ai/attach", h.AttachWS(func() string { return "test-secret" }, nil, nil))
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	tok, err := auth.GenerateToken("admin", "test-secret", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return func(id string) *browserPage {
		t.Helper()
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/ai/attach?session_id="+id+"&token="+tok, nil)
		if err != nil {
			t.Fatal(err)
		}
		p := &browserPage{t: t, ws: ws}
		t.Cleanup(func() { ws.Close() })
		go func() {
			for {
				_, b, err := ws.ReadMessage()
				if err != nil {
					return
				}
				p.got.Add(int64(len(b)))
			}
		}()
		waitFor(t, func() bool {
			out, _ := h.tmux(h.panel, "display-message", "-p", "-t", id, "#{session_attached}")
			return strings.TrimSpace(out) != "0"
		}, "the attach never reached tmux")
		p.says(`{"type":"resize","cols":120,"rows":40}`)
		// tmux asks every terminal what it is, and draws it anew after five
		// seconds when it does not say.
		p.sends(attachAnswers)
		return p
	}
}

// attachAnswers is what xterm.js answers to what tmux asks at an attach.
const attachAnswers = "\x1b[?1;2c\x1b[>0;276;0c\x1bP>|xterm.js(6.0.0)\x1b\\\x1b]10;rgb:d4d4/d4d4/d4d4\x1b\\\x1b]11;rgb:1e1e/1e1e/1e1e\x1b\\"

func (p *browserPage) says(frame string) {
	p.t.Helper()
	if err := p.ws.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
		p.t.Fatal(err)
	}
}

func (p *browserPage) sends(keys string) {
	p.t.Helper()
	if err := p.ws.WriteMessage(websocket.BinaryMessage, []byte(keys)); err != nil {
		p.t.Fatal(err)
	}
}

// settle waits until nothing more is drawn on two pages for a while, and is what
// each was sent by then.
func settle(t *testing.T, a, b *browserPage) (int64, int64) {
	t.Helper()
	lastA, lastB := int64(-1), int64(-1)
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(700 * time.Millisecond) {
		gotA, gotB := a.got.Load(), b.got.Load()
		if gotA == lastA && gotB == lastB {
			return gotA, gotB
		}
		lastA, lastB = gotA, gotB
	}
	t.Fatal("the pages are drawn without end")
	return 0, 0
}

// restarted is the panel after a restart: another one on the same sessions, that
// remembers nothing of who was there.
func restarted(t *testing.T, h *Handler) *Handler {
	t.Helper()
	next := newTestHandler(t, nil)
	next.Cmd, next.DB, next.socketRoot, next.now = exec.NewCommander(), h.DB, h.socketRoot, h.now
	return next
}

// Not all a terminal sends was typed. It reports the mouse and the focus, and
// it answers what tmux asks of every terminal that attaches: a session that
// somebody has only opened has had all of that.
func TestTyping_IsNotAllATerminalSends(t *testing.T) {
	for _, unasked := range []string{
		wheelUp, touchUp, strings.Repeat(touchDown, 3), "\x1b[<35;10;10M", "\x1b[<0;10;10M", "\x1b[<0;10;10m",
		"\x1b[I", "\x1b[O",
		"\x1b[?1;2c", "\x1b[>0;276;0c", "\x1b[0n", "\x1b[24;80R", "\x1b[?24;80R", "\x1b[?2026;2$y", "\x1b[4;2$y", "\x1b[8;24;80t", "\x1b[?997;1n",
		"\x1bP>|xterm.js(6.0.0)\x1b\\", "\x1bP1$r0m\x1b\\", "\x1b]10;rgb:ffff/ffff/ffff\x1b\\", "\x1b]11;rgb:0000/0000/0000\x07",
		"\x1bP>|cut off",
		attachAnswers + "\x1b[I",
	} {
		if got := typing([]byte(unasked)); len(got) != 0 {
			t.Errorf("%q was taken for typed: %q", unasked, got)
		}
	}
	for input, want := range map[string]string{
		"a": "a", "\r": "\r", "분석": "분석", "\x03": "\x03",
		"\x1b": "\x1b", "\x1b\x1b": "\x1b\x1b",
		"\x1b[A": "\x1b[A", "\x1bOA": "\x1bOA", "\x1b[1;5C": "\x1b[1;5C", "\x1b[Z": "\x1b[Z", "\x1b[3~": "\x1b[3~",
		"\x1b[13;2u": "\x1b[13;2u", "\x1b[27;5;13~": "\x1b[27;5;13~",
		"\x1bP": "\x1bP", "\x1b]": "\x1b]", // Alt+Shift+P, Alt+]
		"\x1b[200~" + wheelUp + "\x1b[201~": "\x1b[200~" + wheelUp + "\x1b[201~", // pasted
		"\x1b[I" + "y":                      "y",
		wheelUp + "\x1b[I\x1b[B":            "\x1b[B",
	} {
		if got := typing([]byte(input)); string(got) != want {
			t.Errorf("%q: %q was typed, want %q", input, got, want)
		}
	}
}

// asksWhileWorking is a session whose tool has asked for an approval a minute
// ago, with other work still drawing in its pane. tenOn is what a panel makes of
// it ten seconds from now, if the drawing goes on until then.
func asksWhileWorking(t *testing.T, h *Handler, window func(string) liveWindow, id string) (tenOn func(h *Handler) sessionState) {
	t.Helper()
	h.now, h.DB = time.Now, openTestDB(t)
	if err := insertSession(h.DB, sessionRow{ID: id, Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	mustTmux(t, h, "set", "-g", "mouse", "on", ";", "new-session", "-d", "-s", id, "-x", "120", "-y", "40", "--",
		"sh", "-c", "stty -echo; while :; do printf .; sleep 0.2; done & exec sed -u d")
	mustTmux(t, h, "set-option", "-p", "-t", id, MarkState, "permission "+strconv.FormatInt(time.Now().Unix()-60, 10))
	return func(h *Handler) sessionState {
		t.Helper()
		w, now := window(id), time.Now().Add(10*time.Second)
		if time.Since(w.Activity) > 5*time.Second {
			t.Fatal("fixture: the pane does not go on drawing")
		}
		w.Activity = now
		w.Typed = h.typedAt(id, w.Typed, now)
		return deriveState(w, now)
	}
}

// An approval is opened to be looked at, on a phone, to be answered later. All
// that the terminal says for itself meanwhile, and what the mouse does, is no
// answer: with a subagent's work drawing on in the same pane the session would
// be taken for one at work, and nobody would be told of it again.
func TestLookingIsNotAnswering(t *testing.T) {
	h, window := realTmux(t)
	const id = "aaaaaaaaaaaa"
	tenOn := asksWhileWorking(t, h, window, id)
	page := browser(t, h)(id)
	page.says(`{"type":"visible","on":true}`)
	page.sends("\x1b[I")
	for i := 0; i < 5; i++ {
		page.sends("\x1b[<35;" + strconv.Itoa(10+i) + ";10M")
	}
	page.sends(wheelUp)
	page.sends(wheelDown)
	time.Sleep(1200 * time.Millisecond) // whatever was going to be written is, in a second of its own
	page.says(`{"type":"visible","on":false}`)
	page.ws.Close()
	waitFor(t, func() bool { return !window(id).Attached }, "the page is still attached")
	for what, panel := range map[string]*Handler{"the panel": h, "a panel started since": restarted(t, h)} {
		if st := tenOn(panel); st.State != StateWaiting || st.Reason != ReasonPermission {
			t.Errorf("%s: %s/%q after somebody only looked, want it to wait for the approval", what, st.State, st.Reason)
		}
	}
}

// The same session, answered. The key counts at once, for a panel that has been
// restarted since and for the hooks, which know only what tmux was told — also
// when the last one was a moment ago: subagents ask one after the other.
func TestAnAnswerCounts(t *testing.T) {
	h, window := realTmux(t)
	const id = "aaaaaaaaaaaa"
	tenOn := asksWhileWorking(t, h, window, id)
	page := browser(t, h)(id)
	for _, answer := range []string{"\r", "1", "\x1b"} {
		asked := time.Now().Truncate(time.Millisecond)
		mustTmux(t, h, "set-option", "-p", "-t", id, MarkState, "permission "+Stamp(asked))
		time.Sleep(300 * time.Millisecond) // whoever is at the page is quick
		page.sends(answer)
		waitFor(t, func() bool { return window(id).Typed.After(asked) }, "the answer "+strconv.Quote(answer)+" was not written down")
		for what, panel := range map[string]*Handler{"the panel": h, "a panel started since": restarted(t, h)} {
			if st := tenOn(panel); st.State != StateWorking {
				t.Errorf("%s: %s/%q after %q, want it at work again", what, st.State, st.Reason, answer)
			}
		}
	}
}

// Somebody moves up and down in the dialog for a while, to read what is asked,
// and every arrow key has it drawn again. tmux was told of the first of them
// only; the panel remembers the last, and that this one has brought no more than
// its own redraw.
func TestMovingAboutInADialogIsNotAnswering(t *testing.T) {
	const id, s = "aaaaaaaaaaaa", time.Second
	h, _ := attentionHost(t, map[string]string{"root": markedLine(id, "claude", s, 30*s, "0", "", "", "", "permission "+epochAgo(time.Minute))})
	if err := insertSession(h.DB, sessionRow{ID: id, Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	if got := listSessions(t, h)[id]; got.State != StateWorking {
		t.Fatalf("fixture: a key half a minute ago and drawing until now: %+v, want it at work", got)
	}
	h.now = func() time.Time { return testNow.Add(-s) }
	h.typedInto(h.panel, id, []byte("\x1b[B"))
	h.now = func() time.Time { return testNow }
	if got := listSessions(t, h)[id]; got.State != StateWaiting || got.Reason != ReasonPermission {
		t.Errorf("with an arrow key a second ago: %+v, want it to wait for the approval", got)
	}
}

// tmux draws every page of the account anew for every option that is set, so a
// key is written down only where it says something new: the first one after the
// session asked, or rang, and an Enter once in ten seconds, which is when the
// next turn began. A pane whose tool says what it does needs no Enter for that.
func TestKeys_WhatTmuxIsTold(t *testing.T) {
	h, window := realTmux(t)
	const id = "aaaaaaaaaaaa"
	mustTmux(t, h, "new-session", "-d", "-s", id, "--", "cat")
	const letter, enter = false, true
	for _, step := range []struct {
		state, bell string // "-" leaves it as it is
		at          int64
		enter       bool
		want        int64 // what the mark says then, 0 for nothing
	}{
		// Nobody says anything on this pane: a shell, a Gemini, a Codex.
		{"", "", 1000, letter, 0},
		{"-", "-", 1000, enter, 1000},
		{"-", "-", 1009, enter, 1000},
		{"-", "-", 1009, letter, 1000},
		{"-", "-", 1010, enter, 1010},
		// It rings, a moment after.
		{"-", "1012", 1012, letter, 1012}, // in the same second: that may have been before
		{"-", "-", 1014, letter, 1014},
		{"-", "-", 1016, letter, 1014},
		{"-", "1015", 1017, letter, 1017},
		// 다시 실행 has made a bell field with nothing in it.
		{"-", "0", 1018, letter, 1017},

		// Claude Code, with a bell of its own that counts for nothing.
		{"working 1100", "1100", 1105, letter, 1017},
		{"-", "-", 1200, enter, 1017},
		{"done 1200", "-", 1300, enter, 1017},
		{"permission 1300", "-", 1300, letter, 1300},
		{"-", "-", 1301, letter, 1301},
		{"-", "-", 1305, enter, 1301},
		{"question 1302", "-", 1306, letter, 1306},
		{"-", "-", 1400, enter, 1306},
	} {
		if step.state != "-" {
			mustTmux(t, h, "set-option", "-p", "-t", id, MarkState, step.state)
		}
		if step.bell != "-" {
			mustTmux(t, h, "set-option", "-p", "-t", id, MarkBell, step.bell)
		}
		mustTmux(t, h, keyCommand(id, time.Unix(step.at, 0), step.enter)...)
		got := int64(0)
		if typed := window(id).Typed; !typed.IsZero() {
			got = typed.Unix()
		}
		if got != step.want {
			t.Errorf("%+v: the mark says %d", step, got)
		}
	}
}

// Each question to tmux about a key is a few processes, and for an account that
// is not the panel's two lines in the login log. Whoever writes a prompt types
// ten keys a second for minutes, and none of them answers anything: tmux is asked
// about the first at once and then not for a while. A key that a dialog takes for
// an answer is asked about at once, but not more than once a second either: an
// arrow that is held down. A letter or a digit is one of those where it stands
// alone, and part of a text where it follows on another.
func TestKeys_ArriveInRuns(t *testing.T) {
	const up, pause = "\x1b[A", "nothing for a second"
	for _, tc := range []struct {
		what        string
		keys        []string // ten a second
		last        string   // the key tmux has to be told of within a second of it
		least, most int
	}{
		{"text", strings.Split("a prompt of some length", ""), "", 1, 1},
		{"text and its Enter", strings.Split("a prompt of some length\r", ""), "\r", 2, 2},
		{"text in Korean", []string{"분", "석", "해", "줘"}, "", 1, 1},
		{"a number in a text", strings.Split("v2.1", ""), "", 1, 1},
		{"words, as a phone's keyboard sends them", []string{"some ", pause, "words ", pause, "more "}, "", 1, 1},
		{"one approval after the other", []string{"y", pause, "1", pause, "y"}, "y", 3, 3},
		{"an arrow that is held", slices.Repeat([]string{up}, 12), up, 2, 3},
		{"Esc after text", []string{"a", "b", "\x1b"}, "\x1b", 2, 2},
	} {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			h, _, calls := viewerHost(t)
			h.now = time.Now
			const id = "aaaaaaaaaaaa"
			for _, k := range tc.keys {
				if k == pause {
					time.Sleep(keyPause)
					continue
				}
				h.typedInto(h.panel, id, []byte(k))
				time.Sleep(100 * time.Millisecond)
			}
			h.typedInto(h.panel, id, []byte(wheelUp)) // no key
			last := h.typedAt(id, time.Time{}, time.Now())
			time.Sleep(keyPause)
			asked := [][]string{}
			for _, c := range calls() {
				if i := slices.Index(c.Args, "if-shell"); i >= 0 {
					asked = append(asked, c.Args[i:])
				}
			}
			if len(asked) < tc.least || len(asked) > tc.most {
				t.Errorf("tmux was asked %d times, want between %d and %d", len(asked), tc.least, tc.most)
			}
			if want := chain(keyCommand(id, last, tc.last == "\r"), standsCommand(id)); tc.last != "" && (len(asked) == 0 || !slices.Equal(asked[len(asked)-1], want)) {
				t.Errorf("tmux was last asked %q, want of the last key: %q", asked, want)
			}
		})
	}
	// What only passed the mouse over the page is no key.
	h, _, _ := viewerHost(t)
	h.typedInto(h.panel, "bbbbbbbbbbbb", []byte(wheelUp))
	if got := h.typedAt("bbbbbbbbbbbb", time.Time{}, time.Now()); !got.IsZero() {
		t.Errorf("a wheel report was a key at %v", got)
	}
}

// tmux draws every page of an account anew when an option is set on any of its
// sessions: a few KB each time, over a phone's connection, and a screen reader
// reads the whole of it out again. So a page that is only being looked at costs
// nothing for as long as nothing happens, and neither does a page on another
// session while somebody types here.
func TestAnIdlePageIsSentNothing(t *testing.T) {
	h, window := realTmux(t)
	h.DB = openTestDB(t)
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	h.now = func() time.Time { return time.Unix(0, clock.Load()) }
	const here, there = "aaaaaaaaaaaa", "bbbbbbbbbbbb"
	fill := "seq 1 100 | sed 's/.*/line & of some output that fills the row a little more than nothing at all/'; exec cat"
	pages := map[string]*browserPage{}
	open := browser(t, h)
	for _, id := range []string{here, there} {
		if err := insertSession(h.DB, sessionRow{ID: id, Tool: ToolClaude, Title: id, RunAs: "root", CWD: "/"}); err != nil {
			t.Fatal(err)
		}
		mustTmux(t, h, "set", "-g", "status", "off", ";", "new-session", "-d", "-s", id, "-x", "120", "-y", "40", "--", "sh", "-c", fill)
		mustTmux(t, h, "set-option", "-p", "-t", id, MarkState, "working "+strconv.FormatInt(clock.Load()/1e9, 10))
		pages[id] = open(id)
		pages[id].says(`{"type":"visible","on":true}`)
	}
	poll := func() {
		t.Helper()
		listSessions(t, h)
		if _, err := h.AttentionSessions(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool { return !window(here).Seen.IsZero() && !window(there).Seen.IsZero() }, "the first look was not written down")
	settled := func() (int64, int64) { t.Helper(); return settle(t, pages[here], pages[there]) }

	// Looked at for a while, a word every twenty seconds and the list asked for in
	// between.
	a, b := settled()
	for i := 0; i < 4; i++ {
		clock.Add(int64(20 * time.Second))
		for id, p := range pages {
			p.says(`{"type":"visible","on":true}`)
			waitFor(t, func() bool {
				h.viewMu.Lock()
				defer h.viewMu.Unlock()
				return h.views[id].last.Equal(h.now().Truncate(time.Second))
			}, "the page's word was not taken")
		}
		poll()
	}
	const nothing = 100 // some versions put the cursor right; a page that is drawn is thousands
	if a2, b2 := settled(); a2-a > nothing || b2-b > nothing {
		t.Errorf("being looked at sent the pages %d and %d bytes, want none", a2-a, b2-b)
	}

	// Somebody types here, and a page is there.
	a, b = settled()
	for i := 0; i < 40; i++ {
		clock.Add(int64(300 * time.Millisecond))
		pages[here].sends("x")
		time.Sleep(30 * time.Millisecond)
	}
	if a2, b2 := settled(); b2-b > nothing || a2-a > 2000 {
		t.Errorf("forty letters sent the page they were typed on %d bytes and the other %d, want little more than the letters, and none", a2-a, b2-b)
	}

	// A turn ends while it is watched: tmux is told once that it was seen.
	clock.Add(int64(time.Second))
	mustTmux(t, h, "set-option", "-p", "-t", here, MarkState, "done "+strconv.FormatInt(clock.Load()/1e9, 10))
	_, b = settled()
	mustTmux(t, h, "set-option", "-t", here, "@x", "1")
	_, b2 := settled()
	redraw := b2 - b
	if redraw < 1000 {
		t.Fatalf("fixture: an option that is set sends a page %d bytes, want it drawn anew", redraw)
	}
	for i := 0; i < 5; i++ {
		clock.Add(int64(5 * time.Second))
		poll()
	}
	waitFor(t, func() bool { return window(here).Seen.After(window(here).stateTime()) }, "tmux was not told that the end of the turn was seen")
	if _, b3 := settled(); b3-b2 > redraw+nothing {
		t.Errorf("the end of a turn that was watched sent the other page %d bytes, want the %d of one option", b3-b2, redraw)
	}
}

// stateTime is when the state on the pane was written.
func (w liveWindow) stateTime() time.Time {
	_, at, _ := readState(w.Mark, time.Now().Add(24*time.Hour))
	return at
}

// The moment a page stops being looked at is written, by the last of them, and
// so is one that stopped without a word: a phone that froze the page says
// nothing, and its socket lives on for a while.
func TestViewer_TheEndOfALookIsWritten(t *testing.T) {
	h, now, calls := viewerHost(t)
	const id = "aaaaaaaaaaaa"
	start := *now
	at := func(d time.Duration) string { return strconv.FormatInt(start.Add(d).Unix(), 10) }
	want := func(when string, times ...string) {
		t.Helper()
		if got := looked(calls(), id); !slices.Equal(got, times) {
			t.Errorf("%s: written at %v, want %v", when, got, times)
		}
	}
	phone, desk := new(int), new(int)
	h.look(h.panel, id, phone, true)
	want("a look begins", at(0))
	*now = start.Add(5 * time.Second) // … a turn ends at 4 s …
	h.look(h.panel, id, phone, false)
	want("it ends, seconds later", at(0), at(5*time.Second))
	h.look(h.panel, id, phone, false) // off twice, or a close after off, is one end
	want("it ends again", at(0), at(5*time.Second))

	// The desk still looks when the phone has gone: that is no end.
	*now = start.Add(20 * time.Second)
	h.look(h.panel, id, desk, true)
	want("another begins", at(0), at(5*time.Second), at(20*time.Second))
	h.look(h.panel, id, phone, true)
	*now = start.Add(30 * time.Second)
	h.look(h.panel, id, phone, false)
	want("one of two ends", at(0), at(5*time.Second), at(20*time.Second))
	*now = start.Add(40 * time.Second)
	if got := h.viewedAt(id, time.Time{}, *now); !got.Equal(*now) {
		t.Errorf("looked at %v, want now: the desk is still there", got)
	}
	h.look(h.panel, id, desk, true)
	h.keepLook(h.panel, id, sessionState{State: StateWorking}, *now)
	want("the other goes on", at(0), at(5*time.Second), at(20*time.Second))
	// And then it says nothing any more. Whoever reads the session next finds
	// that out, and what is written is the time of its last word, not that.
	*now = start.Add(5 * time.Minute)
	h.keepLook(h.panel, id, sessionState{State: StateWorking}, *now)
	want("the desk froze", at(0), at(5*time.Second), at(20*time.Second), at(40*time.Second))
	h.keepLook(h.panel, id, sessionState{State: StateWorking}, *now)
	*now = start.Add(9 * time.Minute)
	h.look(h.panel, id, desk, false)
	want("and closed long after", at(0), at(5*time.Second), at(20*time.Second), at(40*time.Second))
	if got := h.viewedAt(id, time.Time{}, *now); !got.Equal(start.Add(40 * time.Second)) {
		t.Errorf("looked at %v, want the desk's last word", got)
	}
}

// What a page sees while it is open is in the panel's memory, and tmux has the
// moment it began to look. A turn that has ended since then is seen, so that is
// written while it lasts: the panel may be gone before the page is.
func TestViewer_AStateThatIsWatchedIsWrittenAsSeen(t *testing.T) {
	h, now, calls := viewerHost(t)
	const id = "aaaaaaaaaaaa"
	start := *now
	at := func(d time.Duration) string { return strconv.FormatInt(start.Add(d).Unix(), 10) }
	page := new(int)
	h.look(h.panel, id, page, true)
	calls()
	for _, step := range []struct {
		d      time.Duration
		state  string
		reason string
		since  time.Duration
		writes []string
	}{
		{5 * time.Second, StateWorking, "", 2 * time.Second, []string{at(0)}},                                                       // at work: nothing to have seen
		{6 * time.Second, StateWaiting, ReasonQuiet, 3 * time.Second, []string{at(0)}},                                              // a guess, and nobody is told of one
		{10 * time.Second, StateWaiting, ReasonDone, 8 * time.Second, []string{at(0), at(10 * time.Second)}},                        // ended after the look began
		{15 * time.Second, StateWaiting, ReasonDone, 8 * time.Second, []string{at(0), at(10 * time.Second)}},                        // and tmux knows
		{16 * time.Second, StateWaiting, ReasonDone, 10 * time.Second, []string{at(0), at(10 * time.Second), at(16 * time.Second)}}, // the next, in the second of the last write
	} {
		*now = start.Add(step.d)
		h.look(h.panel, id, page, true)
		h.keepLook(h.panel, id, sessionState{State: step.state, Reason: step.reason, Since: start.Add(step.since)}, *now)
		if got := looked(calls(), id); !slices.Equal(got, step.writes) {
			t.Errorf("%s/%q since %v, at %v: written at %v, want %v", step.state, step.reason, step.since, step.d, got, step.writes)
		}
	}
	// A session nobody has a page on is nobody's to have seen.
	h.keepLook(h.panel, "bbbbbbbbbbbb", sessionState{State: StateWaiting, Reason: ReasonDone, Since: *now}, *now)
	if got := looked(calls(), "bbbbbbbbbbbb"); len(got) != 0 {
		t.Errorf("a session nobody looks at was written as seen at %v", got)
	}
}

// Claude Code's fullscreen rendering takes the mouse: "1. Yes" is answered with a
// tap on a phone. One that marks text answers nothing, and neither does one in a
// program that leaves the mouse to tmux.
func TestATapThatTheToolTakesIsAnAnswer(t *testing.T) {
	const id, press, release = "aaaaaaaaaaaa", "\x1b[<0;5;2M", "\x1b[<0;5;2m"
	for _, tc := range []struct {
		what   string
		takes  bool
		sent   []string
		answer bool
	}{
		{"a tap", true, []string{press, release}, true},
		{"text marked with the mouse", true, []string{press, "\x1b[<32;9;2M", "\x1b[<0;9;2m"}, false},
		{"a tap the program does not take", false, []string{press, release}, false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			h, window := realTmux(t)
			h.now, h.DB = time.Now, openTestDB(t)
			if err := insertSession(h.DB, sessionRow{ID: id, Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"}); err != nil {
				t.Fatal(err)
			}
			mouse := ""
			if tc.takes {
				mouse = `printf '\033[?1000h\033[?1006h'; `
			}
			mustTmux(t, h, "set", "-g", "mouse", "on", ";", "new-session", "-d", "-s", id, "-x", "120", "-y", "40", "--", "sh", "-c", mouse+"stty -echo raw; exec cat >/dev/null")
			asked := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
			mustTmux(t, h, "set-option", "-p", "-t", id, MarkState, "permission "+Stamp(asked))
			time.Sleep(300 * time.Millisecond) // the program has set its terminal
			page := browser(t, h)(id)
			for _, s := range tc.sent {
				page.sends(s)
			}
			if tc.answer {
				waitFor(t, func() bool { return window(id).Typed.After(asked) }, "the tap was not written down")
				return
			}
			time.Sleep(1500 * time.Millisecond)
			if at := window(id).Typed; at.After(asked) {
				t.Errorf("it was taken for an answer at %v", at)
			}
		})
	}
}

// An option can hold line breaks, and each line of a list is a session: one
// setting had the panel start a process for every line it made up.
func TestAMarkCannotMakeUpSessions(t *testing.T) {
	h, _ := realTmux(t)
	mustTmux(t, h, "new-session", "-d", "-s", "aaaaaaaaaaaa", "--", "cat")
	mustTmux(t, h, "set-option", "-p", "-t", "aaaaaaaaaaaa", MarkState, "working 1\nbbbbbbbbbbbb\t1\tbash\t0\t1\t0\t0\t0\t1\t\t\t\t\t1 1\tworking 1")
	if live := h.liveWindows(h.panel); len(live) != 1 {
		t.Errorf("%d sessions, want the one there is", len(live))
	}
}
