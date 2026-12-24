package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

// call runs a handler with a JSON body and optional :id path param.
func call(t *testing.T, fn echo.HandlerFunc, method, body, id string, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/ai/sessions"+query, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	if id != "" {
		c.SetParamNames("id")
		c.SetParamValues(id)
	}
	if err := fn(c); err != nil {
		t.Fatal(err)
	}
	return rec
}

// callParams is `call` with several path parameters.
func callParams(t *testing.T, fn echo.HandlerFunc, method, body string, params map[string]string, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/ai"+query, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	names, values := make([]string, 0, len(params)), make([]string, 0, len(params))
	for k, v := range params {
		names, values = append(names, k), append(values, v)
	}
	c.SetParamNames(names...)
	c.SetParamValues(values...)
	if err := fn(c); err != nil {
		t.Fatal(err)
	}
	return rec
}

func failCode(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var env response.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad envelope %q: %v", rec.Body.String(), err)
	}
	if env.Success || env.Error == nil {
		t.Fatalf("expected a failure envelope, got %s", rec.Body.String())
	}
	return env.Error.Code, env.Error.Message
}

// tmuxMock answers "tmux exists, systemd-run exists, list-windows says X".
// The key is "env": every tmux invocation runs behind the account's explicit
// environment (accounts.go), so that is the command the Commander sees. Exit 0
// on that key also means serverRunning is true, i.e. a spawn takes the client
// form — use noServerMock for the first-session case.
func tmuxMock(listWindows string) *exec.MockCommander {
	return &exec.MockCommander{Outputs: map[string]exec.MockResult{
		"exists:tmux": {}, "exists:systemd-run": {}, "infocmp": {},
		"env": {Output: listWindows}, "systemd-run": {},
	}}
}

// noServerMock is a host where the account has no tmux server yet: every
// client command fails, which is exactly what list-sessions and list-windows
// do with nothing on the socket.
func noServerMock() *exec.MockCommander {
	m := tmuxMock("")
	m.Outputs["env"] = exec.MockResult{Err: errTest}
	return m
}

func TestCreateSession_RefusesBadInput(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	_ = os.WriteFile(file, nil, 0o600)
	cases := []struct {
		name, body, code, msg string
	}{
		{"unknown tool", `{"tool":"vim","cwd":"` + dir + `"}`, response.ErrInvalidTool, ""},
		{"nologin account", `{"tool":"claude","cwd":"` + dir + `","run_as":"bob"}`, response.ErrInvalidAccount, ""},
		{"relative cwd", `{"tool":"claude","cwd":"stacks/app"}`, response.ErrInvalidPath, "relative"},
		{"missing cwd", `{"tool":"claude","cwd":"` + dir + `/nope"}`, response.ErrInvalidPath, "missing"},
		{"cwd is a file", `{"tool":"claude","cwd":"` + file + `"}`, response.ErrInvalidPath, "not a directory"},
	}
	for _, tc := range cases {
		h := newTestHandler(t, tmuxMock(""))
		h.DB = openTestDB(t)
		rec := call(t, h.CreateSession, http.MethodPost, tc.body, "", "")
		code, msg := failCode(t, rec)
		if code != tc.code || !strings.Contains(msg, tc.msg) {
			t.Errorf("%s: got %s %q, want %s containing %q", tc.name, code, msg, tc.code, tc.msg)
		}
		if n := len(h.Cmd.(*exec.MockCommander).Calls); n != 0 {
			t.Errorf("%s: refused input must never reach tmux, but %d commands ran", tc.name, n)
		}
	}
}

func TestCreateSession_RefusesWithoutTmux(t *testing.T) {
	m := tmuxMock("")
	delete(m.Outputs, "exists:tmux")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"shell","cwd":"`+t.TempDir()+`"}`, "", "")
	if code, _ := failCode(t, rec); code != response.ErrTmuxMissing || rec.Code != http.StatusServiceUnavailable {
		t.Errorf("got %s/%d, want TMUX_MISSING/503", code, rec.Code)
	}
}

// A tmux below the floor produced a bare COMMAND_FAILED from the usage error
// tmuxOptions triggers. Assert the reason: TMUX_MISSING/503, both versions in
// the message so the operator knows what to upgrade from, and no spawn at all.
func TestCreateSession_RefusesTooOldTmux(t *testing.T) {
	for _, fn := range []struct {
		name string
		call func(*Handler) *httptest.ResponseRecorder
	}{
		{"create", func(h *Handler) *httptest.ResponseRecorder {
			return call(t, h.CreateSession, http.MethodPost, `{"tool":"shell","cwd":"/"}`, "", "")
		}},
		{"restart", func(h *Handler) *httptest.ResponseRecorder {
			_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"})
			_ = setSessionEnded(h.DB, "aaaaaaaaaaaa", true)
			return call(t, h.RestartSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
		}},
	} {
		m := noServerMock()
		m.Outputs["tmux"] = exec.MockResult{Output: "tmux 3.0a\n"}
		h := newTestHandler(t, m)
		h.DB = openTestDB(t)
		rec := fn.call(h)
		code, msg := failCode(t, rec)
		if code != response.ErrTmuxMissing || rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: got %s/%d, want TMUX_MISSING/503", fn.name, code, rec.Code)
		}
		if !strings.Contains(msg, "3.2") || !strings.Contains(msg, "3.0a") {
			t.Errorf("%s: message %q must name both the required and the found version", fn.name, msg)
		}
		for _, c := range m.Calls {
			if c.Name == "systemd-run" || c.Name == "setsid" || slices.Contains(c.Args, "new-session") {
				t.Errorf("%s: a refused create must not spawn: %+v", fn.name, c)
			}
		}
	}
}

// The first session for an account starts its tmux server as a transient
// service owned by PID 1 — the whole point of the design, because a scope
// would inherit the panel's PrivateTmp namespace and lose its /tmp on every
// restart. Assert the reason: --uid/--gid and Type=forking, and no runuser or
// env prefix, which systemd makes unnecessary.
func TestCreateSession_StartsTheServerAsAServiceAndStoresRow(t *testing.T) {
	m := noServerMock()
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	dir := t.TempDir()
	rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"claude","cwd":"`+dir+`","run_as":"alice"}`, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data Session `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	s := env.Data
	if !validSessionID(s.ID) || s.Tool != "claude" || s.RunAs != "alice" || s.Title != "Claude · "+filepath.Base(dir) || s.State != StateWorking || s.Persistence != "service" {
		t.Errorf("created = %+v", s)
	}
	// The create response is built in Go, not read back, so its created_at
	// must already be the format the very next list will return.
	if _, err := time.Parse(time.RFC3339, s.CreatedAt); err != nil {
		t.Errorf("created_at %q is not RFC 3339: %v", s.CreatedAt, err)
	}
	alice, _ := h.resolveAccount("alice")
	want := "--unit=sfpanel-ai-1000 --collect --uid=alice --gid=1000 -p Type=forking -p OOMPolicy=continue --setenv=LANG=C.UTF-8 --setenv=COLORTERM=truecolor -- tmux -f /dev/null -S " + h.socketPath(alice)
	var spawned bool
	for _, c := range m.Calls {
		if c.Name != "systemd-run" {
			continue
		}
		joined := strings.Join(c.Args, " ")
		if !strings.HasPrefix(joined, want) {
			t.Errorf("spawn argv = %q\nwant prefix %q", joined, want)
		}
		for _, bad := range []string{"--scope", "runuser", "env", "-e"} {
			if slices.Contains(c.Args, bad) {
				t.Errorf("the service form must not carry %s: %q", bad, c.Args)
			}
		}
		spawned = true
	}
	if !spawned {
		t.Errorf("no transient-service spawn for alice in %+v", m.Calls)
	}
	if _, ok, _ := getSessionRow(h.DB, s.ID); !ok {
		t.Error("row not stored")
	}
}

// A second session for the same account must not ask for the unit again — the
// unit name is per account and systemd would refuse it. When list-sessions
// answers, the spawn is an ordinary client on the running server.
func TestCreateSession_SecondSessionUsesTheRunningServer(t *testing.T) {
	m := tmuxMock("")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"claude","cwd":"`+t.TempDir()+`","run_as":"alice"}`, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	alice, _ := h.resolveAccount("alice")
	want := envPrefix(h, alice) + " runuser -u alice -- tmux -f /dev/null -S " + h.socketPath(alice)
	var spawned bool
	for _, c := range m.Calls {
		if c.Name == "systemd-run" {
			t.Errorf("the server is already up; no unit may be requested: %+v", c)
		}
		if c.Name == "env" && slices.Contains(c.Args, "new-session") {
			if joined := strings.Join(c.Args, " "); !strings.HasPrefix(joined, want) {
				t.Errorf("spawn argv = %q\nwant prefix %q", joined, want)
			}
			spawned = true
		}
	}
	if !spawned {
		t.Errorf("no client-form spawn for alice in %+v", m.Calls)
	}
}

// A panel that is not root cannot ask PID 1 to run a unit as anyone, so it
// never emits systemd-run and must say so: persistence "process" is what puts
// the warning marker on the tab.
func TestCreateSession_NonRootPanelIsProcessMode(t *testing.T) {
	m := noServerMock()
	h := newTestHandler(t, m)
	h.isRoot = func() bool { return false }
	h.DB = openTestDB(t)
	rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"shell","cwd":"`+t.TempDir()+`"}`, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data Session `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Data.Persistence != "process" {
		t.Errorf("persistence = %q, want process", env.Data.Persistence)
	}
	var spawned bool
	for _, c := range m.Calls {
		if c.Name == "systemd-run" {
			t.Errorf("a non-root panel must never invoke systemd-run: %+v", c)
		}
		if c.Name == "setsid" {
			spawned = true
		}
	}
	if !spawned {
		t.Errorf("no setsid fallback spawn in %+v", m.Calls)
	}
}

func TestCreateSession_Limit(t *testing.T) {
	var lines []string
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	for i := 0; i < maxSessions; i++ {
		id := strings.Repeat(string(rune('a'+i%6)), 11) + string(rune('0'+i%10))
		_ = insertSession(h.DB, sessionRow{ID: id, Tool: ToolShell, Title: id, RunAs: "root", CWD: "/"})
		lines = append(lines, id+"\t1\tbash\t0\t1789348400\t0")
	}
	h.Cmd = tmuxMock(strings.Join(lines, "\n"))
	rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"shell","cwd":"/"}`, "", "")
	if code, _ := failCode(t, rec); code != response.ErrAISessionLimit {
		t.Errorf("21st live session: got %s, want AI_SESSION_LIMIT", code)
	}
}

func TestListSessions_StatesAndUnknown(t *testing.T) {
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"})
	_ = insertSession(h.DB, sessionRow{ID: "bbbbbbbbbbbb", Tool: ToolCodex, Title: "b", RunAs: "root", CWD: "/"})
	// a: claude idle 6 s → waiting; b: gone → ended; c: live without a row → unknown; work: not a panel id → ignored
	h.Cmd = tmuxMock("aaaaaaaaaaaa\t1\tclaude\t1\t1789348394\t0\ncccccccccccc\t1\tbash\t0\t1789348400\t0\nwork\t1\tbash\t0\t1789348400\t0")
	h.now = func() time.Time { return time.Unix(1789348400, 0) }
	rec := call(t, h.ListSessions, http.MethodGet, "", "", "")
	var env struct {
		Data []Session `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	got := map[string]Session{}
	for _, s := range env.Data {
		got[s.ID] = s
	}
	if len(got) != 3 {
		t.Fatalf("got %d sessions %v, want a, b, c", len(got), got)
	}
	if got["aaaaaaaaaaaa"].State != StateWaiting || !got["aaaaaaaaaaaa"].Attached {
		t.Errorf("a = %+v", got["aaaaaaaaaaaa"])
	}
	if got["bbbbbbbbbbbb"].State != StateEnded || got["bbbbbbbbbbbb"].EndedAt == "" {
		t.Errorf("b = %+v", got["bbbbbbbbbbbb"])
	}
	// The freshly stamped ended_at goes out before the row is re-read, so it
	// has to be formatted the way the row will come back: RFC 3339.
	if _, err := time.Parse(time.RFC3339, got["bbbbbbbbbbbb"].EndedAt); err != nil {
		t.Errorf("ended_at %q is not RFC 3339: %v", got["bbbbbbbbbbbb"].EndedAt, err)
	}
	if !got["cccccccccccc"].Unknown || got["cccccccccccc"].Title != "cccccccccccc" {
		t.Errorf("c = %+v", got["cccccccccccc"])
	}
	if r, _, _ := getSessionRow(h.DB, "bbbbbbbbbbbb"); !r.EndedAt.Valid {
		t.Error("an ended session must be stamped in the table")
	}
}

// Creation order has to be total. An unknown session has no row and therefore
// no created_at, so comparing that field alone let the unknowns land wherever
// the socket happened to list them — a different tab order on every 5 s poll.
func TestListSessions_OrderIsTotalWithUnknownsLast(t *testing.T) {
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	for _, id := range []string{"ffffffffffff", "eeeeeeeeeeee"} {
		_ = insertSession(h.DB, sessionRow{ID: id, Tool: ToolShell, Title: id, RunAs: "root", CWD: "/"})
	}
	// e was created first, f second, whatever their ids say.
	if _, err := h.DB.Exec(`UPDATE ai_sessions SET created_at = '2026-09-13 00:00:00' WHERE id = 'eeeeeeeeeeee'`); err != nil {
		t.Fatal(err)
	}
	h.Cmd = tmuxMock(strings.Join([]string{
		"ffffffffffff\t1\tbash\t0\t1789348400\t0",
		"eeeeeeeeeeee\t1\tbash\t0\t1789348400\t0",
		"bbbbbbbbbbbb\t1\tbash\t0\t1789348400\t0",
		"aaaaaaaaaaaa\t1\tbash\t0\t1789348400\t0",
	}, "\n"))
	want := "eeeeeeeeeeee ffffffffffff aaaaaaaaaaaa bbbbbbbbbbbb"
	for i := 0; i < 20; i++ { // the live map is iterated in random order
		snap, err := h.sessionsSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(snap))
		for _, s := range snap {
			ids = append(ids, s.ID)
		}
		if strings.Join(ids, " ") != want {
			t.Fatalf("poll %d: order = %v, want %q (rows in creation order, unknowns last by id)", i, ids, want)
		}
	}
}

func TestRerun_OnlyFromShell(t *testing.T) {
	h := newTestHandler(t, tmuxMock("aaaaaaaaaaaa\t1\tclaude\t0\t1789348400\t0"))
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"})
	rec := call(t, h.RerunSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
	if code, _ := failCode(t, rec); code != response.ErrAISessionState {
		t.Errorf("rerun while working: got %s, want AI_SESSION_STATE", code)
	}

	m := tmuxMock("aaaaaaaaaaaa\t1\tbash\t0\t1789348400\t0")
	h.Cmd = m
	rec = call(t, h.RerunSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rerun from shell: %d %s", rec.Code, rec.Body.String())
	}
	last := m.Calls[len(m.Calls)-1]
	want := envPrefix(h, h.panel) + " tmux -f /dev/null -S " + h.socketPath(h.panel) + " send-keys -t aaaaaaaaaaaa claude Enter"
	if last.Name != "env" || strings.Join(last.Args, " ") != want {
		t.Errorf("send-keys = %s %q\nwant env %q", last.Name, last.Args, want)
	}
}

func TestRestart_OnlyWhenEnded(t *testing.T) {
	h := newTestHandler(t, tmuxMock("aaaaaaaaaaaa\t1\tbash\t0\t1789348400\t0"))
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"})
	rec := call(t, h.RestartSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
	if code, _ := failCode(t, rec); code != response.ErrAISessionState {
		t.Errorf("restart while live: got %s, want AI_SESSION_STATE", code)
	}

	m := noServerMock()
	h.Cmd = m
	_ = setSessionEnded(h.DB, "aaaaaaaaaaaa", true)
	rec = call(t, h.RestartSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("restart: %d %s", rec.Code, rec.Body.String())
	}
	if m.Calls[len(m.Calls)-1].Name != "systemd-run" {
		t.Errorf("restart must spawn again, last call %+v", m.Calls[len(m.Calls)-1])
	}
	if r, _, _ := getSessionRow(h.DB, "aaaaaaaaaaaa"); r.EndedAt.Valid {
		t.Error("ended_at must be cleared by a restart")
	}
}

// A restart adds a live session, so it meets the same ceiling a create does.
// Without the check, twenty ended tabs were twenty free sessions.
func TestRestart_CountsAgainstTheSessionLimit(t *testing.T) {
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	var lines []string
	for i := 0; i < maxSessions; i++ {
		id := strings.Repeat(string(rune('a'+i%6)), 11) + string(rune('0'+i%10))
		_ = insertSession(h.DB, sessionRow{ID: id, Tool: ToolShell, Title: id, RunAs: "root", CWD: "/"})
		lines = append(lines, id+"\t1\tbash\t0\t1789348400\t0")
	}
	_ = insertSession(h.DB, sessionRow{ID: "fedcba987654", Tool: ToolClaude, Title: "ended", RunAs: "root", CWD: "/"})
	_ = setSessionEnded(h.DB, "fedcba987654", true)
	m := tmuxMock(strings.Join(lines, "\n"))
	h.Cmd = m

	rec := call(t, h.RestartSession, http.MethodPost, "", "fedcba987654", "")
	if code, _ := failCode(t, rec); code != response.ErrAISessionLimit {
		t.Errorf("restart at the ceiling: got %s, want AI_SESSION_LIMIT", code)
	}
	for _, c := range m.Calls {
		if c.Name == "systemd-run" || c.Name == "setsid" || slices.Contains(c.Args, "new-session") {
			t.Errorf("a refused restart must not spawn: %+v", c)
		}
	}
}

// Spec §1: a live session with no row "can still be attached or killed". The
// tab bar offers 종료 for it, so the row lookup's 404 left the operator a tab
// they could not close and a tmux session they could not reach.
func TestDelete_LiveSessionWithoutARow(t *testing.T) {
	m := tmuxMock("cccccccccccc\t1\tclaude\t0\t1789348400\t0")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)

	rec := call(t, h.DeleteSession, http.MethodDelete, "", "cccccccccccc", "")
	if rec.Code != http.StatusOK {
		code, msg := failCode(t, rec)
		t.Fatalf("row-less live session: got %s %q, want 200", code, msg)
	}
	var killed bool
	for _, c := range m.Calls {
		if strings.HasSuffix(strings.Join(c.Args, " "), "kill-session -t cccccccccccc") {
			killed = true
		}
	}
	if !killed {
		t.Errorf("the tmux session must be killed; calls %+v", m.Calls)
	}

	// An id that is neither in the table nor on any socket is still a 404.
	rec = call(t, h.DeleteSession, http.MethodDelete, "", "dddddddddddd", "")
	if code, _ := failCode(t, rec); code != response.ErrAISessionNotFound || rec.Code != http.StatusNotFound {
		t.Errorf("unknown id: got %s/%d, want AI_SESSION_NOT_FOUND/404", code, rec.Code)
	}
}

func TestRenameAndDelete(t *testing.T) {
	m := tmuxMock("aaaaaaaaaaaa\t1\tbash\t0\t1789348400\t0")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolShell, Title: "a", RunAs: "root", CWD: "/"})

	rec := call(t, h.RenameSession, http.MethodPatch, `{"title":"  "}`, "aaaaaaaaaaaa", "")
	if code, _ := failCode(t, rec); code != response.ErrInvalidBody {
		t.Errorf("blank title: got %s, want INVALID_BODY", code)
	}
	rec = call(t, h.RenameSession, http.MethodPatch, `{"title":"my work"}`, "zzzzzzzzzzzz", "")
	if code, _ := failCode(t, rec); code != response.ErrAISessionNotFound {
		t.Errorf("unknown id: got %s, want AI_SESSION_NOT_FOUND", code)
	}
	rec = call(t, h.RenameSession, http.MethodPatch, `{"title":"my work"}`, "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rename: %s", rec.Body.String())
	}

	rec = call(t, h.DeleteSession, http.MethodDelete, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %s", rec.Body.String())
	}
	var killed bool
	for _, c := range m.Calls {
		if strings.HasSuffix(strings.Join(c.Args, " "), "tmux -f /dev/null -S "+h.socketPath(h.panel)+" kill-session -t aaaaaaaaaaaa") {
			killed = true
		}
	}
	if !killed {
		t.Errorf("a live session must be killed on delete; calls %+v", m.Calls)
	}
	if _, ok, _ := getSessionRow(h.DB, "aaaaaaaaaaaa"); ok {
		t.Error("row must be gone")
	}
}

// A row whose run_as has left the allowlist (removed, shell set to nologin,
// or the panel no longer root) must still be deletable: the tmux session it
// names is gone by definition, and the operator needs the tab closable.
// Rerun and restart still refuse, because they spawn as that account.
func TestDelete_AccountOffTheAllowlist(t *testing.T) {
	m := tmuxMock("")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	// bob is nologin in the passwd fixture, so resolveAccount("bob") fails.
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "bob", CWD: "/"})
	_ = insertSession(h.DB, sessionRow{ID: "bbbbbbbbbbbb", Tool: ToolClaude, Title: "b", RunAs: "bob", CWD: "/"})

	rec := call(t, h.DeleteSession, http.MethodDelete, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		code, msg := failCode(t, rec)
		t.Fatalf("delete with an off-allowlist account: got %s %q, want 200", code, msg)
	}
	if _, ok, _ := getSessionRow(h.DB, "aaaaaaaaaaaa"); ok {
		t.Error("row must be gone even when its account cannot be resolved")
	}
	for _, c := range m.Calls {
		if strings.Contains(strings.Join(c.Args, " "), "kill-session") {
			t.Errorf("no account to run as, yet tmux ran: %+v", c)
		}
	}

	rec = call(t, h.RerunSession, http.MethodPost, "", "bbbbbbbbbbbb", "")
	if code, _ := failCode(t, rec); code != response.ErrInvalidAccount {
		t.Errorf("rerun needs the account: got %s, want INVALID_ACCOUNT", code)
	}
	rec = call(t, h.RestartSession, http.MethodPost, "", "bbbbbbbbbbbb", "")
	if code, _ := failCode(t, rec); code != response.ErrInvalidAccount {
		t.Errorf("restart needs the account: got %s, want INVALID_ACCOUNT", code)
	}
}

func TestDirs(t *testing.T) {
	h := newTestHandler(t, tmuxMock(""))
	h.DB = openTestDB(t)
	h.StacksPath = t.TempDir()
	_ = os.Mkdir(filepath.Join(h.StacksPath, "app1"), 0o755)
	_ = os.WriteFile(filepath.Join(h.StacksPath, "notes.txt"), nil, 0o600)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolShell, Title: "a", RunAs: "root", CWD: "/srv"})
	rec := call(t, h.Dirs, http.MethodGet, "", "", "?user=dave")
	var env struct {
		Data struct {
			Recent []string `json:"recent"`
			Stacks []string `json:"stacks"`
			Home   string   `json:"home"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Data.Home != "/home/dave" || len(env.Data.Stacks) != 1 || env.Data.Stacks[0] != filepath.Join(h.StacksPath, "app1") || len(env.Data.Recent) != 1 || env.Data.Recent[0] != "/srv" {
		t.Errorf("dirs = %+v", env.Data)
	}
	rec = call(t, h.Dirs, http.MethodGet, "", "", "?user=bob")
	if code, _ := failCode(t, rec); code != response.ErrInvalidAccount {
		t.Errorf("bob: got %s, want INVALID_ACCOUNT", code)
	}
}

// gateCommander holds the first new-session for one account inside the
// Commander until the test lets it out, and announces every later one. Every
// other call answers from the embedded mock. This is how the spawn lock is
// asserted by ordering rather than by wall-clock timing: MockCommander records
// argv but cannot block, and a "it took less than 45 s" assertion would prove
// nothing about which lock was held.
type gateCommander struct {
	*exec.MockCommander
	socket  string // whose new-session is gated: the account's socket path
	mu      sync.Mutex
	held    bool
	entered chan struct{} // closed once the gated call is inside
	release chan struct{} // close to let it out
	arrived chan struct{} // one send per later new-session on that socket
}

func newGateCommander(m *exec.MockCommander, socket string) *gateCommander {
	return &gateCommander{MockCommander: m, socket: socket,
		entered: make(chan struct{}), release: make(chan struct{}), arrived: make(chan struct{}, 4)}
}

func (g *gateCommander) RunWithTimeout(d time.Duration, name string, args ...string) (string, error) {
	out, err := g.MockCommander.RunWithTimeout(d, name, args...)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, g.socket) || !slices.Contains(args, "new-session") {
		return out, err
	}
	g.mu.Lock()
	first := !g.held
	g.held = true
	g.mu.Unlock()
	if !first {
		g.arrived <- struct{}{}
		return out, err
	}
	close(g.entered)
	<-g.release
	return out, err
}

// The spawn lock is per account. It is held across the check-then-act pair and
// up to three 15 s command runs, so a process-wide one turned a single
// account's hung systemd-run into a 45 s stall on every other account's
// creates. Both halves are asserted: while alice's spawn is held inside the
// Commander, dave's must finish, and a second one for alice must not.
func TestSpawn_LocksPerAccountNotProcessWide(t *testing.T) {
	// Exit 0 on the socket means the server is up, so each spawn is a single
	// client-form call and the gate is the only thing that can block it.
	m := tmuxMock("")
	h := newTestHandler(t, m)
	alice, _ := h.resolveAccount("alice")
	dave, _ := h.resolveAccount("dave")
	g := newGateCommander(m, h.socketPath(alice))
	h.Cmd = g

	first := make(chan error, 1)
	go func() { first <- h.spawn("0123456789ab", "/", ToolShell, "", alice, LaunchOptions{}) }()
	<-g.entered // alice's new-session is inside the Commander; her lock is held

	other := make(chan error, 1)
	go func() { other <- h.spawn("0123456789ac", "/", ToolShell, "", dave, LaunchOptions{}) }()
	select {
	case err := <-other:
		if err != nil {
			t.Fatalf("dave's spawn: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("dave's spawn never finished while alice's was held: the lock is shared between accounts")
	}

	// Only the first new-session on alice's socket is gated, so a second one
	// that got past her lock would sail straight through the Commander — that
	// is what makes this fail when the per-account lock is taken out.
	second := make(chan error, 1)
	go func() { second <- h.spawn("0123456789ad", "/", ToolShell, "", alice, LaunchOptions{}) }()
	select {
	case <-g.arrived:
		t.Fatal("a second spawn for alice reached tmux while the first still held her lock")
	case err := <-second:
		t.Fatalf("a second spawn for alice finished while the first still held her lock: %v", err)
	case <-time.After(250 * time.Millisecond):
	}

	close(g.release)
	if err := <-first; err != nil {
		t.Fatalf("alice's first spawn: %v", err)
	}
	if err := <-second; err != nil {
		t.Fatalf("alice's second spawn: %v", err)
	}
	<-g.arrived // it ran, and only after the first was let go
}

// argvCommander answers by what the argv says, not by the command name alone:
// every tmux invocation in this module is an `env` call, so a test that needs
// list-sessions to answer while new-session refuses cannot say so through
// MockCommander's name-keyed Outputs. A nil answer falls through to the mock.
type argvCommander struct {
	*exec.MockCommander
	answer func(name string, args []string) *exec.MockResult
}

func (a *argvCommander) Run(name string, args ...string) (string, error) {
	return a.RunWithTimeout(0, name, args...)
}

func (a *argvCommander) RunWithTimeout(d time.Duration, name string, args ...string) (string, error) {
	out, err := a.MockCommander.RunWithTimeout(d, name, args...)
	if r := a.answer(name, args); r != nil {
		return r.Output, r.Err
	}
	return out, err
}

func (a *argvCommander) RunCtx(_ context.Context, name string, args ...string) (string, error) {
	return a.RunWithTimeout(0, name, args...)
}

// socketsCommander is a host with one tmux server per socket in sockets, each
// carrying the windows its value lists (listWindowsFormat lines). Every answer
// is per socket, the way tmux's are: list-windows lists that socket's windows,
// and has-session, capture-pane and kill-session find a session only on the
// socket that has it. The messages are tmux 3.6's own; a socket missing from
// the map has no server on it. A capture returns history.
func socketsCommander(sockets map[string]string, history string) *argvCommander {
	return &argvCommander{MockCommander: tmuxMock(""), answer: func(name string, args []string) *exec.MockResult {
		if name != "env" {
			return nil
		}
		socket := ""
		if i := slices.Index(args, "-S"); i >= 0 && i+1 < len(args) {
			socket = args[i+1]
		}
		windows, up := sockets[socket]
		if !up {
			return &exec.MockResult{Output: "no server running on " + socket, Err: errTest}
		}
		if slices.Contains(args, "list-windows") {
			return &exec.MockResult{Output: windows}
		}
		if i := slices.Index(args, "-t"); i >= 0 && i+1 < len(args) {
			id := args[i+1]
			if _, ok := parseListWindows(windows)[id]; !ok {
				if slices.Contains(args, "capture-pane") {
					return &exec.MockResult{Output: "can't find pane: " + id, Err: errTest}
				}
				return &exec.MockResult{Output: "can't find session: " + id, Err: errTest}
			}
			if slices.Contains(args, "capture-pane") {
				return &exec.MockResult{Output: history}
			}
		}
		return &exec.MockResult{}
	}}
}

// tmuxCall names the first recorded call whose argv ends with suffix by the
// account it ran as and the socket it named: "alice <socket>", or the panel
// account for a call without runuser. "" when no call ends that way.
func tmuxCall(h *Handler, calls []exec.MockCall, suffix string) string {
	for _, c := range calls {
		joined := strings.Join(c.Args, " ")
		if !strings.HasSuffix(joined, suffix) {
			continue
		}
		who := h.panel.Name
		if i := slices.Index(c.Args, "runuser"); i >= 0 && i+2 < len(c.Args) {
			who = c.Args[i+2]
		}
		socket := ""
		if i := slices.Index(c.Args, "-S"); i >= 0 && i+1 < len(c.Args) {
			socket = c.Args[i+1]
		}
		return who + " " + socket
	}
	return ""
}

// #134. A session whose row is gone — a backup restored over a newer database,
// a lost database — was only ever looked for on the sockets of the panel
// account and of the accounts some row named. The sockets are per uid, so a
// row-less session of an account no row names any more was on none of them:
// not listed, not attachable, and its 종료 answered 404. Every account with a
// socket directory is asked, and the session is listed, and killed, as the
// account whose socket it is on.
func TestListSessions_FindsARowlessSessionOnASocketNoRowNames(t *testing.T) {
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	alice, _ := h.resolveAccount("alice")
	// The directories a spawn leaves behind, made the way a spawn makes them:
	// alice's, and bob's from before his shell became nologin.
	bob := Account{Name: "bob", UID: 1001, GID: 1001, Home: "/home/bob", Shell: "/usr/sbin/nologin"}
	for _, a := range []Account{alice, bob} {
		if err := h.ensureSocketDir(a); err != nil {
			t.Fatal(err)
		}
	}
	const id = "969018a4f943"
	m := socketsCommander(map[string]string{
		h.socketPath(alice): id + "\t1\tbash\t0\t1789348400\t0",
		h.socketPath(bob):   "bbbbbbbbbbbb\t1\tbash\t0\t1789348400\t0",
	}, "")
	h.Cmd = m
	h.now = func() time.Time { return time.Unix(1789348400, 0) }

	snap, err := h.sessionsSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap) != 1 || snap[0].ID != id || snap[0].RunAs != "alice" || !snap[0].Unknown || snap[0].State != StateShell {
		t.Fatalf("snapshot = %+v, want only %s, unknown, listed as alice — the account whose socket it is on", snap, id)
	}
	// bob is off the allowlist: there is no account to ask his socket as.
	for _, c := range m.Calls {
		if slices.Contains(c.Args, "bob") || strings.Contains(strings.Join(c.Args, " "), h.socketPath(bob)) {
			t.Errorf("an account off the allowlist was asked: %+v", c)
		}
	}

	rec := call(t, h.DeleteSession, http.MethodDelete, "", id, "")
	if rec.Code != http.StatusOK {
		code, msg := failCode(t, rec)
		t.Fatalf("종료 of a session listed as alice's: got %s %q, want 200", code, msg)
	}
	if got := tmuxCall(h, m.Calls, "kill-session -t "+id); got != "alice "+h.socketPath(alice) {
		t.Errorf("kill-session ran as %q, want alice on her own socket %s", got, h.socketPath(alice))
	}
}

// systemd-run can exit non-zero *after* the new-session in its argv has taken
// hold. The retry then asked for a second session of the same name, tmux said
// "duplicate session", and the create failed with COMMAND_FAILED — leaving a
// live session on the socket that no row knew about, which the page could only
// show as unknown. has-session settles it before the retry: the spawn that
// already happened is the one that counts.
func TestCreateSession_KeepsTheSessionARacedUnitAlreadyCreated(t *testing.T) {
	m := noServerMock()
	m.Outputs["systemd-run"] = exec.MockResult{Output: "Job for sfpanel-ai-1000.service failed", Err: errTest}
	var listSessions, hasSession, newSession int
	cmd := &argvCommander{MockCommander: m, answer: func(name string, args []string) *exec.MockResult {
		if name != "env" {
			return nil
		}
		switch {
		case slices.Contains(args, "list-sessions"):
			listSessions++
			if listSessions == 1 {
				return &exec.MockResult{Err: errTest} // no server yet: the spawn takes the service form
			}
			return &exec.MockResult{} // the unit did leave a server behind
		case slices.Contains(args, "has-session"):
			hasSession++
			return &exec.MockResult{} // and the session it created is on it
		case slices.Contains(args, "new-session"):
			newSession++
			return &exec.MockResult{Output: "duplicate session: 0123456789ab", Err: errTest}
		}
		return nil
	}}
	h := newTestHandler(t, m)
	h.Cmd = cmd
	h.DB = openTestDB(t)

	rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"claude","cwd":"`+t.TempDir()+`","run_as":"alice"}`, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s — the session the unit created must not be thrown away", rec.Code, rec.Body.String())
	}
	var env struct {
		Data Session `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := getSessionRow(h.DB, env.Data.ID); !ok {
		t.Error("no row stored: the live session would be reachable only as an unknown tab")
	}
	if hasSession != 1 {
		t.Errorf("has-session ran %d times, want exactly one probe before the retry", hasSession)
	}
	if newSession != 0 {
		t.Errorf("new-session was re-issued %d times; tmux would answer \"duplicate session\" and the create would fail", newSession)
	}
}

// A profile is validated against the list the picker was built from, before
// anything is spawned: an unknown name is a refusal, never a directory the
// panel creates on the fly (spec §3). Assert the reason — INVALID_BODY naming
// the field — and that no command ran.
func TestCreateSession_ProfileMustBeOneThatExists(t *testing.T) {
	m := tmuxMock("")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	home := t.TempDir()
	h.panel.Home = home
	dir := t.TempDir()

	rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"codex","cwd":"`+dir+`","profile":"ghost"}`, "", "")
	if code, msg := failCode(t, rec); code != response.ErrInvalidBody || !strings.Contains(msg, "profile") {
		t.Errorf("unknown profile: got %s %q, want INVALID_BODY naming the field", code, msg)
	}
	if len(m.Calls) != 0 {
		t.Errorf("a refused profile must never reach tmux: %+v", m.Calls)
	}
	// The wording is part of the assertion here, not decoration: the
	// membership check below refuses a shell session too (it has no profile
	// directory of any name), so only the message proves the tool half of the
	// guard is the one that answered.
	rec = call(t, h.CreateSession, http.MethodPost, `{"tool":"shell","cwd":"`+dir+`","profile":"work"}`, "", "")
	if code, msg := failCode(t, rec); code != response.ErrInvalidBody || !strings.Contains(msg, "shell") {
		t.Errorf("shell + profile: got %s %q, want INVALID_BODY saying a shell session has no profile", code, msg)
	}

	// a profile that exists is stored, titled and spawned with the variable
	_ = os.MkdirAll(filepath.Join(home, profileRootName, "codex", "work"), 0o700)
	rec = call(t, h.CreateSession, http.MethodPost, `{"tool":"codex","cwd":"`+dir+`","profile":"work"}`, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %s", rec.Body.String())
	}
	var env struct {
		Data Session `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Data.Profile != "work" {
		t.Errorf("session profile = %q, want work: %+v", env.Data.Profile, env.Data)
	}
	// Spelled out rather than compared against defaultTitle, which is the
	// function under test here: a re-added parenthetical would match itself.
	if want := "Codex · " + filepath.Base(dir); env.Data.Title != want {
		t.Errorf("generated title = %q, want %q: the tab's pill is the profile indicator, and a second copy in the title costs width in a strip that truncates around 18 characters and goes stale on a rename the pill survives", env.Data.Title, want)
	}
	row, _, _ := getSessionRow(h.DB, env.Data.ID)
	if row.Profile != "work" {
		t.Errorf("row profile = %q", row.Profile)
	}
	var spawned bool
	for _, c := range m.Calls {
		if strings.Contains(strings.Join(c.Args, " "), "CODEX_HOME="+filepath.Join(home, profileRootName, "codex", "work")) {
			spawned = true
		}
	}
	if !spawned {
		t.Errorf("spawn did not carry the profile: %+v", m.Calls)
	}
}

// A restart re-spawns from the row, so it has to carry the row's profile: a
// Codex session created on "work" that came back on the default profile would
// silently be a different login in the same tab.
func TestRestart_ReusesTheRowsProfile(t *testing.T) {
	m := noServerMock()
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	home := t.TempDir()
	h.panel.Home = home
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, profileRootName, "codex", "work"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolCodex, Title: "Codex · x", RunAs: "root", CWD: dir, Profile: "work"})
	_ = setSessionEnded(h.DB, "aaaaaaaaaaaa", true)

	rec := call(t, h.RestartSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("restart: %s", rec.Body.String())
	}
	want := "CODEX_HOME=" + filepath.Join(home, profileRootName, "codex", "work")
	var spawned bool
	for _, c := range m.Calls {
		// The pair, not just the value: `--setenv=<var>` would put the
		// profile in the tmux server's environment, where every later
		// session of the account would inherit it.
		if i := slices.Index(c.Args, "-e"); i >= 0 && i+1 < len(c.Args) && c.Args[i+1] == want {
			spawned = true
		}
	}
	if !spawned {
		t.Errorf("the restart spawn dropped the row's profile: %+v", m.Calls)
	}
}

// assertSpawnCarries finds the spawn among a mock's calls and asserts the
// words that follow the tool's name. The elements, not a joined string: the
// wrapper hands them to the tool through `"$@"`, so a change that folded them
// into the -c script — handing operator text to a shell to parse — has to be
// visible here.
func assertSpawnCarries(t *testing.T, m *exec.MockCommander, tool string, want []string) {
	t.Helper()
	for _, c := range m.Calls {
		if !slices.Contains(c.Args, "new-session") {
			continue
		}
		i := slices.Index(c.Args, tool)
		if i < 0 {
			t.Errorf("no %s in the spawn argv: %q", tool, c.Args)
			return
		}
		if got := c.Args[i+1:]; !slices.Equal(got, want) {
			t.Errorf("spawn argv after %s = %q, want %q", tool, got, want)
		}
		for _, a := range c.Args {
			if len(want) > 0 && strings.Contains(a, `command "$0"`) && strings.Contains(a, want[0]) {
				t.Errorf("the options were folded into the -c script: %q", a)
			}
		}
		return
	}
	t.Errorf("no spawn in %+v", m.Calls)
}

// Claude refuses --dangerously-skip-permissions when it runs as root, so the
// panel says so while the operator is still looking at the account selector
// rather than letting the pane die with the CLI's own error. Codex's bypass
// flag has no such rule of its own, and the asymmetry is deliberate: the
// panel does not invent a refusal the tool does not have.
func TestCreateSession_LaunchRootDanger(t *testing.T) {
	m := tmuxMock("")
	h := newTestHandler(t, m) // panel account is root in this fixture
	h.DB = openTestDB(t)
	dir := t.TempDir()
	body := `{"tool":"claude","cwd":"` + dir + `","launch":{"dangerous":true}}`
	rec := call(t, h.CreateSession, http.MethodPost, body, "", "")
	code, msg := failCode(t, rec)
	if code != response.ErrAILaunchRootDanger || !strings.Contains(msg, "root") {
		t.Errorf("claude+dangerous+root: got %s %q, want AI_LAUNCH_ROOT_DANGER naming root", code, msg)
	}
	if len(m.Calls) != 0 {
		t.Errorf("a refused launch must never reach tmux: %+v", m.Calls)
	}
	// The rule is about the account, not about the flag: the same options for
	// a non-root account are accepted. Without this case a guard that refused
	// every dangerous claude session would pass the one above.
	rec = call(t, h.CreateSession, http.MethodPost, `{"tool":"claude","cwd":"`+dir+`","run_as":"alice","launch":{"dangerous":true}}`, "", "")
	if rec.Code != http.StatusOK {
		t.Errorf("claude+dangerous+alice: %s", rec.Body.String())
	}
	// Codex has no such rule of its own, so the panel does not invent one.
	rec = call(t, h.CreateSession, http.MethodPost, `{"tool":"codex","cwd":"`+dir+`","launch":{"dangerous":true}}`, "", "")
	if rec.Code != http.StatusOK {
		t.Errorf("codex+dangerous+root: %s", rec.Body.String())
	}
}

// The options have to survive the whole round trip — the create response, the
// row, the list, and the spawn's argv. A create that stored them but spawned
// bare (or the reverse) would give the operator a session whose tab says one
// thing and whose pane does another, and 다시 시작 would not reproduce it.
func TestCreateSession_LaunchIsStoredAndSpawned(t *testing.T) {
	m := noServerMock()
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	dir := t.TempDir()
	body := `{"tool":"claude","cwd":"` + dir + `","run_as":"alice","launch":{"continue":"last","permission":"acceptEdits","model":"opus-5"}}`
	rec := call(t, h.CreateSession, http.MethodPost, body, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data Session `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if l := env.Data.Launch; l == nil || l.Continue != "last" || l.Permission != "acceptEdits" || l.Model != "opus-5" {
		t.Errorf("created session launch = %+v, want the three choices back", env.Data.Launch)
	}
	row, found, err := getSessionRow(h.DB, env.Data.ID)
	if err != nil || !found {
		t.Fatalf("row: found=%v err=%v", found, err)
	}
	stored, err := decodeLaunch(row.Launch)
	if err != nil || stored.Continue != "last" || stored.Permission != "acceptEdits" || stored.Model != "opus-5" {
		t.Errorf("row launch %q decoded to %+v (%v), want the three choices", row.Launch, stored, err)
	}
	// The list is where the tab reads them back (spec §4), and it decodes the
	// column rather than reusing the create's in-memory copy — so the create
	// response above would pass on its own even if the snapshot dropped them.
	rec = call(t, h.ListSessions, http.MethodGet, "", "", "")
	var listEnv struct {
		Data []Session `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listEnv)
	if len(listEnv.Data) != 1 || listEnv.Data[0].Launch == nil || listEnv.Data[0].Launch.Permission != "acceptEdits" {
		t.Errorf("list = %+v, want the session's launch options on it", listEnv.Data)
	}
	assertSpawnCarries(t, m, ToolClaude, []string{"--continue", "--permission-mode", "acceptEdits", "--model", "opus-5"})
}

// A restart re-spawns from the row, so it has to carry the row's launch: a
// Codex session created with `resume --last` that came back bare would be a
// different conversation in the same tab, with nothing on screen to say so.
func TestRestart_ReusesTheRowsLaunch(t *testing.T) {
	m := noServerMock()
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	dir := t.TempDir()
	launch, err := LaunchOptions{Continue: continueLast, Sandbox: "read-only"}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolCodex, Title: "Codex · x", RunAs: "root", CWD: dir, Launch: launch})
	_ = setSessionEnded(h.DB, "aaaaaaaaaaaa", true)

	rec := call(t, h.RestartSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("restart: %s", rec.Body.String())
	}
	// The panel's own first (root options), then `resume --last` as the
	// subcommand it is, then the sandbox.
	assertSpawnCarries(t, m, ToolCodex, afterCodexRoot("resume", "--last", "--sandbox", "read-only"))
}

// 다시 실행 types the tool into a pane that has dropped back to its shell, so
// it must type the options too: a rerun that sent a bare `claude` would
// silently drop the session's continue and permission choices.
//
// tmux puts nothing between adjacent send-keys arguments — `send-keys claude
// --continue` types "claude--continue" (verified on tmux 3.6) — so the command
// line is ONE argument. Assert that element rather than a join of the whole
// argv, or a regression to one argument per word would still look right here.
func TestRerun_SendsTheToolWithItsOptions(t *testing.T) {
	m := tmuxMock("aaaaaaaaaaaa\t1\tbash\t0\t1789348400\t0")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	launch, err := LaunchOptions{Continue: continueLast, Permission: "acceptEdits"}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/", Launch: launch})

	rec := call(t, h.RerunSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rerun: %d %s", rec.Code, rec.Body.String())
	}
	last := m.Calls[len(m.Calls)-1]
	i := slices.Index(last.Args, "send-keys")
	if i < 0 || len(last.Args) != i+5 {
		t.Fatalf("send-keys call = %s %q, want `send-keys -t <id> <line> Enter`", last.Name, last.Args)
	}
	if got, want := last.Args[i+3], `claude --continue --permission-mode acceptEdits`; got != want {
		t.Errorf("typed %q, want %q as one argument", got, want)
	}
	if last.Args[i+4] != "Enter" {
		t.Errorf("the line must end with the Enter key: %q", last.Args)
	}
}

// Options for a tool that takes none are refused rather than dropped: a shell
// session that quietly ignored 이어서 하기 is not the session that was asked
// for. The message names the field and the tool, because the dialog shows it
// beside the control that produced it.
func TestCreateSession_LaunchOnShellIsRefused(t *testing.T) {
	dir := t.TempDir()
	for _, tool := range []string{ToolShell, ToolGemini} {
		m := tmuxMock("")
		h := newTestHandler(t, m)
		h.DB = openTestDB(t)
		body := `{"tool":"` + tool + `","cwd":"` + dir + `","launch":{"continue":"last"}}`
		rec := call(t, h.CreateSession, http.MethodPost, body, "", "")
		code, msg := failCode(t, rec)
		if code != response.ErrInvalidBody || !strings.Contains(msg, "launch") || !strings.Contains(msg, tool) {
			t.Errorf("%s + options: got %s %q, want INVALID_BODY naming launch and the tool", tool, code, msg)
		}
		if len(m.Calls) != 0 {
			t.Errorf("%s: a refused launch must never reach tmux: %+v", tool, m.Calls)
		}
	}
	// An absent object and an empty one are the same thing and neither is an
	// error: every client that predates the feature sends nothing, and a
	// client that sends the field with nothing in it means the same.
	for _, body := range []string{`{"tool":"shell","cwd":"` + dir + `"}`, `{"tool":"shell","cwd":"` + dir + `","launch":{}}`} {
		h := newTestHandler(t, tmuxMock(""))
		h.DB = openTestDB(t)
		if rec := call(t, h.CreateSession, http.MethodPost, body, "", ""); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

// The launch options are checked BEFORE the cwd, and the order is the
// assertion: this body breaks both rules, so whichever block runs first is
// the code that comes back. Swapping the two blocks in CreateSession answers
// INVALID_PATH here and every other launch test stays green, which is why
// this case exists.
//
// The order matters because the two refusals are not equally cheap to be
// wrong about: a directory that does not exist is a typo the operator sees in
// the field, while an option set that was quietly accepted after a cwd
// refusal would be remembered by the dialog and posted again.
func TestCreateSession_LaunchIsCheckedBeforeTheDirectory(t *testing.T) {
	m := tmuxMock("")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	// A relative path (INVALID_PATH) and a model name with a slash in it
	// (INVALID_BODY, `launch:`), in one request.
	body := `{"tool":"claude","cwd":"relative/dir","run_as":"alice","launch":{"model":"openai/gpt-5"}}`
	rec := call(t, h.CreateSession, http.MethodPost, body, "", "")
	code, msg := failCode(t, rec)
	if code != response.ErrInvalidBody || !strings.HasPrefix(msg, "launch:") {
		t.Errorf("got %s %q, want INVALID_BODY naming launch — the cwd must not be the refusal that wins", code, msg)
	}
	if len(m.Calls) != 0 {
		t.Errorf("a refused create must never reach tmux: %+v", m.Calls)
	}
}

// A stored option set this panel cannot build is a row from a newer panel (or
// an edited database), and restart answers it the way rerun does: 500 naming
// the rule it could not satisfy. Not COMMAND_FAILED — which is what came back
// while the only toolArgv call was the one inside spawn — because no command
// had run at that point and no tmux output existed to sanitize.
func TestRestart_UnbuildableStoredLaunchIsNotACommandFailure(t *testing.T) {
	m := noServerMock()
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	dir := t.TempDir()
	// Written past Encode's validation, the way a newer panel's row or a hand
	// edit would be.
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "root", CWD: dir, Launch: `{"model":"opus 5"}`})
	_ = setSessionEnded(h.DB, "aaaaaaaaaaaa", true)

	rec := call(t, h.RestartSession, http.MethodPost, "", "aaaaaaaaaaaa", "")
	code, msg := failCode(t, rec)
	if code != response.ErrInternalError || !strings.Contains(msg, "launch:") || !strings.Contains(msg, "model") {
		t.Errorf("got %s %q, want INTERNAL_ERROR naming the launch rule (rerun's answer)", code, msg)
	}
	for _, c := range m.Calls {
		if slices.Contains(c.Args, "new-session") {
			t.Errorf("a set that cannot be built must not reach a spawn: %+v", c)
		}
	}
}

// A tmux session draws into the terminal's alternate buffer, so the browser
// holds one screen of it; the text view asks tmux for the history. -J joins
// the lines tmux wrapped, and the blanks and empty rows tmux keeps are trimmed.
func TestSessionText_CapturesTheHistoryJoined(t *testing.T) {
	m := tmuxMock("line one   \n$ cat /opt/stacks/app/docker-compose.yml\ngzip: stdin: not in gzip format\n\n\n")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolShell, Title: "a", RunAs: "root", CWD: "/"})

	rec := call(t, h.SessionText, http.MethodGet, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("text: %d %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			Text string `json:"text"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	want := "line one\n$ cat /opt/stacks/app/docker-compose.yml\ngzip: stdin: not in gzip format"
	if env.Data.Text != want {
		t.Errorf("text = %q, want %q", env.Data.Text, want)
	}
	var captured bool
	for _, c := range m.Calls {
		if strings.HasSuffix(strings.Join(c.Args, " "), "capture-pane -p -J -t aaaaaaaaaaaa -S -"+strconv.Itoa(historyLines)) {
			captured = true
		}
	}
	if !captured {
		t.Errorf("want a joined capture of the history; calls %+v", m.Calls)
	}
}

func TestSessionText_RefusesABadIDAndAnEndedSession(t *testing.T) {
	h := newTestHandler(t, noServerMock())
	h.DB = openTestDB(t)
	if code, _ := failCode(t, call(t, h.SessionText, http.MethodGet, "", "../etc", "")); code != response.ErrAISessionNotFound {
		t.Errorf("bad id: got %s, want AI_SESSION_NOT_FOUND", code)
	}
	if code, _ := failCode(t, call(t, h.SessionText, http.MethodGet, "", "bbbbbbbbbbbb", "")); code != response.ErrAISessionNotFound {
		t.Errorf("ended session: got %s, want AI_SESSION_NOT_FOUND", code)
	}
}

// The history view's copy keeps what the text view trims: colours, and the
// screen's blank rows at the bottom. The page writes it into a terminal of the
// screen's size and opens on its last rows, so a trimmed bottom would open the
// view rows away from the screen the operator was looking at.
func TestSessionScrollback_KeepsColoursAndTheScreensBlankRows(t *testing.T) {
	out := "line one   \n\x1b[31m$ ls\x1b[0m\n\n\n"
	m := tmuxMock(out)
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolCodex, Title: "a", RunAs: "root", CWD: "/"})

	rec := call(t, h.SessionScrollback, http.MethodGet, "", "aaaaaaaaaaaa", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scrollback: %d %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			Alternate bool   `json:"alternate"`
			Text      string `json:"text"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Alternate || env.Data.Text != strings.TrimSuffix(out, "\n") {
		t.Errorf("scrollback = %+v, want the capture as is, less its final newline", env.Data)
	}
	var captured bool
	for _, c := range m.Calls {
		if strings.HasSuffix(strings.Join(c.Args, " "), "capture-pane -p -e -J -t aaaaaaaaaaaa -S -"+strconv.Itoa(historyLines)) {
			captured = true
		}
	}
	if !captured {
		t.Errorf("want a coloured, joined capture down to the screen's last row; calls %+v", m.Calls)
	}
}

// A program in the alternate screen keeps its history to itself; a capture
// would show the history from before it started and its screen, so none is
// taken. Nor in copy mode, whose view the copy's bottom is not.
func TestSessionScrollback_SaysAlternateAndCapturesNothing(t *testing.T) {
	m := tmuxMock("1 0 80 24\n")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolCodex, Title: "a", RunAs: "root", CWD: "/"})

	rec := call(t, h.SessionScrollback, http.MethodGet, "", "aaaaaaaaaaaa", "")
	var env struct {
		Data struct {
			Alternate bool   `json:"alternate"`
			Text      string `json:"text"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if !env.Data.Alternate || env.Data.Text != "" {
		t.Errorf("scrollback = %+v, want alternate with no text", env.Data)
	}
	for _, c := range m.Calls {
		if slices.Contains(c.Args, "capture-pane") {
			t.Errorf("an alternate-screen pane must not be captured: %+v", c)
		}
	}
	if code, _ := failCode(t, call(t, h.SessionScrollback, http.MethodGet, "", "../etc", "")); code != response.ErrAISessionNotFound {
		t.Errorf("bad id: got %s, want AI_SESSION_NOT_FOUND", code)
	}
}

// 다시 실행 types the inline override with the rest: a rerun that typed a bare
// `codex resume --last` would bring the conversation back into the alternate
// screen, out of the history view's reach.
func TestRerun_TypesCodexInline(t *testing.T) {
	launch, err := LaunchOptions{Continue: continueLast, Sandbox: "read-only"}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	m := tmuxMock("aaaaaaaaaaaa\t1\tbash\t0\t1789348400\t0")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolCodex, Title: "Codex · x", RunAs: "root", CWD: "/", Launch: launch})
	if rec := call(t, h.RerunSession, http.MethodPost, "", "aaaaaaaaaaaa", ""); rec.Code != http.StatusOK {
		t.Fatalf("rerun: %d %s", rec.Code, rec.Body.String())
	}
	last := m.Calls[len(m.Calls)-1]
	if i := slices.Index(last.Args, "send-keys"); i < 0 || last.Args[i+3] != "codex "+strings.Join(codexRoot, " ")+" resume --last --sandbox read-only" {
		t.Errorf("rerun typed %q, want codex resumed inline", last.Args)
	}
}
