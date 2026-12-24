package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

// capture-pane emits LF lines with the ANSI colours -e kept; xterm needs
// CR LF or every line staircases.
func TestReplayHistory(t *testing.T) {
	got := string(replayHistory("\x1b[32m$ ls\x1b[0m\nfile\n"))
	if got != "\x1b[32m$ ls\x1b[0m\r\nfile\r\n" {
		t.Errorf("got %q", got)
	}
	if replayHistory("") != nil || replayHistory("\n") != nil {
		t.Error("empty history must replay nothing")
	}
}

// The attach client is the one invocation without an `env` prefix: it needs a
// TERM, and it gets its environment through cmd.Env (attachEnv) instead.
func TestAttachArgv(t *testing.T) {
	h := newTestHandler(t, nil)
	alice := Account{Name: "alice", UID: 1000, GID: 1000, Home: "/home/alice", Shell: "/bin/bash"}
	// The touch bindings go to the server in the same chain, ahead of the
	// attach; what they do is TestTouchMarkerMovesOneLinePerReport's.
	touch := ""
	for _, cmd := range touchScrollCommands() {
		touch += strings.Join(cmd, " ") + " ; "
	}
	name, argv := h.attachArgv(alice, "aaaaaaaaaaaa")
	if name != "runuser" || strings.Join(argv, " ") != "-u alice -- tmux -f /dev/null -S "+h.socketPath(alice)+" set-option -t aaaaaaaaaaaa mouse on ; "+touch+"attach-session -t aaaaaaaaaaaa" {
		t.Errorf("alice: %s %q", name, argv)
	}
	name, argv = h.attachArgv(h.panel, "aaaaaaaaaaaa")
	if name != "tmux" || strings.Join(argv, " ") != "-f /dev/null -S "+h.socketPath(h.panel)+" set-option -t aaaaaaaaaaaa mouse on ; "+touch+"attach-session -t aaaaaaaaaaaa" {
		t.Errorf("root: %s %q", name, argv)
	}
}

// The e2e fixture (e2e/fixtures/tmux-pty.py) binds touch scrolling from
// testdata/touch_scroll_bindings.json, so the browser tests drive what the
// attach really binds. Change both together.
func TestTouchScrollCommandsAreTheE2EFixtures(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "touch_scroll_bindings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture [][]string
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fixture, touchScrollCommands()) {
		got, _ := json.MarshalIndent(touchScrollCommands(), "", "  ")
		t.Errorf("testdata/touch_scroll_bindings.json is not what the attach binds; it should read\n%s", got)
	}
}

// A session that vanished between the list and the click gets one text
// frame and a close — never a PTY, never a hang.
func TestAttachWS_GoneSessionSendsOneFrameAndCloses(t *testing.T) {
	// NewMockCommander, not a zero value: SetOutput writes to Outputs, which
	// the zero value leaves nil.
	m := exec.NewMockCommander()
	// Every tmux invocation but the attach client runs behind `env`.
	m.SetOutput("env", "can't find session: aaaaaaaaaaaa", errTest)
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"})

	e := echo.New()
	e.GET("/ws/ai/attach", h.AttachWS(func() string { return "test-secret" }, nil, nil))
	srv := httptest.NewServer(e)
	defer srv.Close()

	tok, err := auth.GenerateToken("admin", "test-secret", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// ?token= is accepted from loopback only — which httptest is.
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/ai/attach?session_id=aaaaaaaaaaaa&token=" + tok
	ws, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	mt, msg, err := ws.ReadMessage()
	if err != nil || mt != websocket.TextMessage || !strings.Contains(string(msg), "session ended") {
		t.Fatalf("first frame = %d %q %v", mt, msg, err)
	}
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Error("the server must close after the notice")
	}
	for _, c := range m.Calls {
		if strings.Contains(strings.Join(c.Args, " "), "attach-session") {
			t.Error("no attach client may be started for a gone session")
		}
	}
}

func TestAttachWS_RefusesBadIDBeforeUpgrade(t *testing.T) {
	h := newTestHandler(t, &exec.MockCommander{})
	h.DB = openTestDB(t)
	e := echo.New()
	e.GET("/ws/ai/attach", h.AttachWS(func() string { return "test-secret" }, nil, nil))
	srv := httptest.NewServer(e)
	defer srv.Close()
	tok, _ := auth.GenerateToken("admin", "test-secret", time.Minute)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/ai/attach?session_id=../work&token=" + tok
	_, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if err == nil || resp == nil || resp.StatusCode != 404 {
		t.Fatalf("a malformed id must be a 404 before the upgrade; got err=%v resp=%v", err, resp)
	}
	// The refusal is the module's own code, not a bare English sentence: the
	// page keys its i18n string off it, as it does for /ai/sessions/:id.
	if code, _ := dialFailCode(t, resp); code != response.ErrAISessionNotFound {
		t.Errorf("code = %s, want %s", code, response.ErrAISessionNotFound)
	}
}

// The row's account left the allowlist (bob has a nologin shell), so there is
// no account to attach as. Refused before the upgrade, with the same code the
// REST routes use for it.
func TestAttachWS_RefusesAGoneAccountBeforeUpgrade(t *testing.T) {
	h := newTestHandler(t, &exec.MockCommander{})
	h.DB = openTestDB(t)
	if err := insertSession(h.DB, sessionRow{ID: "bbbbbbbbbbbb", Tool: ToolClaude, Title: "b", RunAs: "bob", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.GET("/ws/ai/attach", h.AttachWS(func() string { return "test-secret" }, nil, nil))
	srv := httptest.NewServer(e)
	defer srv.Close()
	tok, _ := auth.GenerateToken("admin", "test-secret", time.Minute)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/ai/attach?session_id=bbbbbbbbbbbb&token=" + tok
	_, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if err == nil || resp == nil || resp.StatusCode != 400 {
		t.Fatalf("a vanished account must be a 400 before the upgrade; got err=%v resp=%v", err, resp)
	}
	if code, _ := dialFailCode(t, resp); code != response.ErrInvalidAccount {
		t.Errorf("code = %s, want %s", code, response.ErrInvalidAccount)
	}
}

// A read error is not a not-found. Treating both as "no row" attached the
// session as the panel account — the wrong account, silently — instead of
// saying the table could not be read.
func TestAttachWS_ADatabaseErrorIsNotAMissingRow(t *testing.T) {
	h := newTestHandler(t, &exec.MockCommander{})
	h.DB = openTestDB(t)
	h.DB.Close() // every query now errors
	e := echo.New()
	e.GET("/ws/ai/attach", h.AttachWS(func() string { return "test-secret" }, nil, nil))
	srv := httptest.NewServer(e)
	defer srv.Close()
	tok, _ := auth.GenerateToken("admin", "test-secret", time.Minute)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/ai/attach?session_id=aaaaaaaaaaaa&token=" + tok
	_, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("an unreadable table must be a 500 before the upgrade; got err=%v resp=%v", err, resp)
	}
	if code, _ := dialFailCode(t, resp); code != response.ErrInternalError {
		t.Errorf("code = %s, want %s", code, response.ErrInternalError)
	}
}

// #134: a live session with no row was attached as the panel account, whatever
// socket it was on. The sockets are per uid, so a row-less session of alice's —
// her row lost to a restored backup, which still held an older one of hers —
// was looked for on root's socket: the attach answered [session ended] while
// the list, which found it on alice's, kept it live, and the page reconnected
// to it until it gave up. The attach and the text view take the account the
// list names and reach the session through that account's socket, as it;
// root's own row-less session still goes to root's socket, and one on no
// socket at all still ends with the notice.
func TestAttachWS_ARowlessSessionIsAttachedOnTheSocketItIsListedOn(t *testing.T) {
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	alice, _ := h.resolveAccount("alice")
	if err := insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolShell, Title: "a", RunAs: "alice", CWD: "/home/alice"}); err != nil {
		t.Fatal(err)
	}
	_ = setSessionEnded(h.DB, "aaaaaaaaaaaa", true)
	const aliceID, rootID = "969018a4f943", "cccccccccccc"
	m := socketsCommander(map[string]string{
		h.socketPath(h.panel): rootID + "\t1\tbash\t0\t1789348400\t0",
		h.socketPath(alice):   aliceID + "\t1\tbash\t0\t1789348400\t0",
	}, "$ ls\nnotes.txt\n")
	h.Cmd = m
	h.now = func() time.Time { return time.Unix(1789348400, 0) }

	snap, err := h.sessionsSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, s := range snap {
		listed[s.ID] = s.RunAs
	}
	if listed[aliceID] != "alice" || listed[rootID] != "root" {
		t.Fatalf("list = %v, want %s as alice and %s as root", listed, aliceID, rootID)
	}

	rec := call(t, h.SessionText, http.MethodGet, "", aliceID, "")
	if rec.Code != http.StatusOK {
		code, msg := failCode(t, rec)
		t.Errorf("text of a session listed as alice's: got %s %q, want 200", code, msg)
	}
	if got := tmuxCall(h, m.Calls, "capture-pane -p -J -t "+aliceID+" -S -"+strconv.Itoa(historyLines)); got != "alice "+h.socketPath(alice) {
		t.Errorf("the text view read %q, want alice's own socket %s", got, h.socketPath(alice))
	}

	// The attach client is started with pty.Start, not through the Commander.
	// With nothing on PATH it cannot start — after the history replay, which
	// only the socket that has the session can answer, and before anything at
	// all is exec'd: no runuser, no tmux.
	t.Setenv("PATH", t.TempDir())
	e := echo.New()
	e.GET("/ws/ai/attach", h.AttachWS(func() string { return "test-secret" }, nil, nil))
	srv := httptest.NewServer(e)
	defer srv.Close()
	tok, err := auth.GenerateToken("admin", "test-secret", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id   string
		acct Account
	}{{aliceID, alice}, {rootID, h.panel}} {
		m.Calls = nil
		url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/ai/attach?session_id=" + tc.id + "&token=" + tok
		ws, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		mt, msg, err := ws.ReadMessage()
		ws.Close()
		if err != nil || mt != websocket.BinaryMessage || string(msg) != string(replayHistory("$ ls\nnotes.txt\n")) {
			t.Errorf("%s: first frame = %d %q %v, want the replayed history", tc.id, mt, msg, err)
		}
		want := tc.acct.Name + " " + h.socketPath(tc.acct)
		if got := tmuxCall(h, m.Calls, "has-session -t "+tc.id); got != want {
			t.Errorf("%s: attach looked for it as %q, want %q", tc.id, got, want)
		}
	}

	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/ai/attach?session_id=dddddddddddd&token=" + tok
	ws, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if mt, msg, err := ws.ReadMessage(); err != nil || mt != websocket.TextMessage || !strings.Contains(string(msg), "session ended") {
		t.Errorf("a session on no socket: first frame = %d %q %v, want the [session ended] notice", mt, msg, err)
	}
}

// dialFailCode reads the failure envelope out of a refused WS handshake.
// gorilla keeps up to 1 KiB of the response body on ErrBadHandshake.
func dialFailCode(t *testing.T, resp *http.Response) (string, string) {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var env response.Response
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("bad envelope %q: %v", body, err)
	}
	if env.Success || env.Error == nil {
		t.Fatalf("expected a failure envelope, got %q", body)
	}
	return env.Error.Code, env.Error.Message
}

// The client is exec'd through runuser and then runs as the account, which can
// read its own /proc/self/environ. SFPANEL_JWT_SECRET is a supported config
// override, so inheriting the panel's environment would hand a less privileged
// account the JWT signing key — the ability to mint admin tokens, which is the
// boundary runuser is there to draw.
func TestAttachEnv_ANonPanelAccountInheritsNothing(t *testing.T) {
	h := newTestHandler(t, nil)
	base := []string{"PATH=/usr/sbin:/usr/bin", "HOME=/root", "SFPANEL_JWT_SECRET=signing-key", "NOTIFY_SOCKET=/run/systemd/notify"}

	env := attachEnv(base, Account{Name: "alice", Home: "/home/alice"}, h.panel)
	for _, key := range []string{"SFPANEL_JWT_SECRET", "NOTIFY_SOCKET"} {
		if got := lastEnv(env, key); got != "" {
			t.Errorf("alice's client carries %s=%q; env = %q", key, got, env)
		}
	}
	if lastEnv(env, "TERM") != "xterm-256color" || lastEnv(env, "HOME") != "/home/alice" ||
		lastEnv(env, "PATH") == "" || lastEnv(env, "LANG") != "C.UTF-8" {
		t.Errorf("alice's client needs TERM, PATH, LANG and its own HOME; env = %q", env)
	}

	// The panel's own account is not a boundary — the client has exactly the
	// privileges the panel already has — so it keeps the inherited environment.
	env = attachEnv(base, h.panel, h.panel)
	if lastEnv(env, "SFPANEL_JWT_SECRET") != "signing-key" || lastEnv(env, "TERM") != "xterm-256color" {
		t.Errorf("the panel account's client = %q", env)
	}
}

// The tmux command, as one invocation: a check and a cancel sent apart could
// straddle the pane entering or leaving the mode, and the cancel alone is a
// key to whatever is not in it.
func TestLeaveCopyModeIsOneConditionalCommand(t *testing.T) {
	m := exec.NewMockCommander()
	h := newTestHandler(t, m)
	h.leaveCopyMode(h.panel, "aaaaaaaaaaaa")
	if len(m.Calls) != 1 {
		t.Fatalf("%d commands, want one: %+v", len(m.Calls), m.Calls)
	}
	got := strings.Join(m.Calls[0].Args, " ")
	want := "if-shell -F -t aaaaaaaaaaaa #{pane_in_mode} send-keys -X -t aaaaaaaaaaaa cancel"
	if !strings.HasSuffix(got, want) {
		t.Errorf("tmux was run with %q, want it to end %q", got, want)
	}
}

// looked is every time the panel wrote down that a session was looked at, in
// the order tmux was told.
func looked(calls []exec.MockCall, id string) []string {
	var at []string
	for _, c := range calls {
		if i := slices.Index(c.Args, "set-option"); i >= 0 && len(c.Args) == i+5 && c.Args[i+2] == id && c.Args[i+3] == MarkSeen {
			at = append(at, c.Args[i+4])
		}
	}
	return at
}

// viewerHost is a handler on a clock of the test's own, with a commander that
// can be asked for its calls while the panel's writers are still at it.
func viewerHost(t *testing.T) (h *Handler, now *time.Time, calls func() []exec.MockCall) {
	t.Helper()
	m := exec.NewMockCommander()
	h = newTestHandler(t, m)
	at := testNow
	h.now = func() time.Time { return at }
	return h, &at, func() []exec.MockCall {
		// A writer that is done has nothing left to write: wait for that rather
		// than for a time.
		waitFor(t, func() bool {
			h.viewMu.Lock()
			defer h.viewMu.Unlock()
			for _, v := range h.views {
				if v.writing {
					return false
				}
			}
			return true
		}, "a look was never written")
		return m.Calls
	}
}

// A page says every 20 s that it is being looked at. That is a look now, and
// one written down at most every ten seconds; a page that has said nothing for
// a minute is taken for gone, since a phone's frozen page still answers pings.
func TestViewer_LooksForAMinuteAndIsWrittenEveryTen(t *testing.T) {
	h, now, calls := viewerHost(t)
	const id = "aaaaaaaaaaaa"
	start := *now
	epoch := func(d time.Duration) string { return strconv.FormatInt(start.Add(d).Unix(), 10) }
	if got := h.viewedAt(id, time.Time{}, *now); !got.IsZero() {
		t.Fatalf("looked at %v before anybody did", got)
	}
	page := new(int)
	for _, d := range []time.Duration{0, 3 * time.Second, 9 * time.Second, 10 * time.Second, 30 * time.Second} {
		*now = start.Add(d)
		h.look(h.panel, id, page, true)
		if got := h.viewedAt(id, time.Time{}, *now); !got.Equal(*now) {
			t.Errorf("at %v: looked at %v, want now", d, got)
		}
		calls()
	}
	if got, want := looked(calls(), id), []string{epoch(0), epoch(10 * time.Second), epoch(30 * time.Second)}; !slices.Equal(got, want) {
		t.Errorf("written at %v, want %v", got, want)
	}
	*now = start.Add(89 * time.Second)
	if got := h.viewedAt(id, time.Time{}, *now); !got.Equal(*now) {
		t.Errorf("59 s after the last word: looked at %v, want now", got)
	}
	*now = start.Add(90 * time.Second)
	if got := h.viewedAt(id, time.Time{}, *now); !got.Equal(start.Add(30 * time.Second)) {
		t.Errorf("a minute after the last word: looked at %v, want that word's time", got)
	}
	// What tmux holds may be newer: another browser, or before a restart.
	newer := start.Add(80 * time.Second)
	if got := h.viewedAt(id, newer, *now); !got.Equal(newer) {
		t.Errorf("looked at %v, want what tmux holds, %v", got, newer)
	}
	// The page that went quiet closes much later: it was not looking until then.
	before := len(looked(calls(), id))
	*now = start.Add(10 * time.Minute)
	h.look(h.panel, id, page, false)
	if got := h.viewedAt(id, time.Time{}, *now); !got.Equal(start.Add(30 * time.Second)) {
		t.Errorf("after it closed: looked at %v, want its last word's time", got)
	}
	if after := len(looked(calls(), id)); after != before {
		t.Error("a page that had long gone was written down as looking when its socket closed")
	}
}

// The moment somebody stops looking is written whatever was written just
// before: a turn that finished while it was watched has been seen, though the
// last word before it is older than the turn's end.
func TestViewer_TheLastLookIsWrittenWhenItEnds(t *testing.T) {
	h, now, calls := viewerHost(t)
	const id = "aaaaaaaaaaaa"
	start := *now
	phone, desk := new(int), new(int)
	h.look(h.panel, id, phone, true)
	calls()                           // written, before the next one comes
	*now = start.Add(5 * time.Second) // … a turn ends at 4 s …
	h.look(h.panel, id, phone, false)
	if got, want := looked(calls(), id), []string{strconv.FormatInt(start.Unix(), 10), strconv.FormatInt(start.Unix()+5, 10)}; !slices.Equal(got, want) {
		t.Errorf("written at %v, want %v: the end counts, seconds after the last write", got, want)
	}
	*now = start.Add(8 * time.Second)
	if got := h.viewedAt(id, time.Time{}, *now); !got.Equal(start.Add(5 * time.Second)) {
		t.Errorf("looked at %v, want the moment the look ended", got)
	}
	// Off twice, or a close after off, is one end.
	h.look(h.panel, id, phone, false)
	if got := len(looked(calls(), id)); got != 2 {
		t.Errorf("%d writes, want the two", got)
	}

	// Any page counts: the desk still looks after the phone has gone.
	h.look(h.panel, id, desk, true)
	h.look(h.panel, id, phone, true)
	*now = start.Add(20 * time.Second)
	h.look(h.panel, id, phone, false)
	*now = start.Add(40 * time.Second)
	if got := h.viewedAt(id, time.Time{}, *now); !got.Equal(*now) {
		t.Errorf("looked at %v, want now: the desk is still there", got)
	}
	// And a look at one session is none at another.
	if got := h.viewedAt("bbbbbbbbbbbb", time.Time{}, *now); !got.IsZero() {
		t.Errorf("another session was looked at %v", got)
	}
}

// The write is one tmux command on the session, and the read loop of the
// attach never waits for it: a tmux that takes its time must not hold up what
// the operator types. Nor does a slow one gather a queue: one writer to a
// session, and it writes the newest look last.
func TestViewer_WritesBesideTheReadLoopOneAtATime(t *testing.T) {
	h, now, _ := viewerHost(t)
	const id = "aaaaaaaaaaaa"
	var mu sync.Mutex
	var wrote []string
	release, started := make(chan struct{}), make(chan struct{}, 8)
	h.Cmd = &argvCommander{MockCommander: exec.NewMockCommander(), answer: func(_ string, args []string) *exec.MockResult {
		started <- struct{}{}
		<-release
		mu.Lock()
		defer mu.Unlock()
		wrote = append(wrote, args[len(args)-1])
		return &exec.MockResult{}
	}}
	start := *now
	page := new(int)
	looks := func(what string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); fn() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the read loop waited for tmux", what)
		}
	}
	looks("the first look", func() { h.look(h.panel, id, page, true) })
	select {
	case <-started: // and held there
	case <-time.After(5 * time.Second):
		t.Fatal("the look was never written")
	}
	looks("the looks after it", func() {
		for _, d := range []time.Duration{20 * time.Second, 40 * time.Second} {
			*now = start.Add(d)
			h.look(h.panel, id, page, true)
		}
		h.look(h.panel, id, page, false)
	})
	select {
	case <-started:
		t.Error("a second writer started while the first was still at it")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	last := strconv.FormatInt(start.Unix()+40, 10)
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(wrote) > 0 && wrote[len(wrote)-1] == last }, "the newest look was never written")
	mu.Lock()
	defer mu.Unlock()
	if want := []string{strconv.FormatInt(start.Unix(), 10), last}; !slices.Equal(wrote, want) {
		t.Errorf("wrote %v, want the first and the newest, %v", wrote, want)
	}
}
