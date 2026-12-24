package alert

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	mw "github.com/svrforum/SFPanel/internal/api/middleware"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/config"
	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/feature/alert/channels"
	"github.com/svrforum/SFPanel/internal/notify"
)

// No test of this package reaches a real service: without a fakeServices
// nobody answers.
func init() {
	loopbackOnly()
	channels.TelegramURL, channels.DiscordURL = "http://127.0.0.1:1", "http://127.0.0.1:1"
}

// loopbackOnly is the transport every sender here uses, cut off from the world:
// whatever a test, or a guard taken out, makes one send to, no real service
// gets it.
func loopbackOnly() {
	var d net.Dialer
	http.DefaultTransport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(address)
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("a test tried to reach %s", address)
		}
		return d.DialContext(ctx, network, address)
	}
}

const (
	tokenA     = "1234567890:canary-token-5f1c"
	tokenA2    = "1234567890:canary-token-made-anew-77b0" // the same bot's
	tokenB     = "5555555555:canary-token-of-another-90aa"
	discordURL = "https://discord.com/api/webhooks/42/canary-path-3d2e"
	panelURL   = "https://panel.example.com"
)

var christmas = time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)

// fakeServices are Telegram, Discord and a webhook. Every call is taken, but
// for those refuse has an answer to.
type fakeServices struct {
	url    string
	mu     sync.Mutex
	calls  []serviceCall
	refuse func(serviceCall) (status int, body string)
}

type serviceCall struct {
	method string // of Telegram's API, or "webhook"
	secret string // what of the address is one
	body   map[string]any
}

func newFakeServices(t *testing.T) *fakeServices {
	t.Helper()
	f := &fakeServices{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		call := serviceCall{method: "webhook", secret: r.URL.Path}
		_ = json.Unmarshal(raw, &call.body)
		if rest, ok := strings.CutPrefix(r.URL.Path, "/bot"); ok {
			call.secret, call.method, _ = strings.Cut(rest, "/")
		}
		status, body := http.StatusOK, map[string]string{
			"getMe":       `{"ok":true,"result":{"username":"alpha_alerts_bot"}}`,
			"getUpdates":  `{"ok":true,"result":[{"update_id":1,"message":{"text":"canary words","chat":{"id":-1001,"type":"supergroup","title":"Servers"}}}]}`,
			"sendMessage": `{"ok":true,"result":{}}`,
			"webhook":     `{"id":"1"}`,
		}[call.method]
		f.mu.Lock()
		f.calls = append(f.calls, call)
		refuse := f.refuse
		f.mu.Unlock()
		if refuse != nil {
			if s, b := refuse(call); s != 0 {
				status, body = s, b
			}
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	oldT, oldD := channels.TelegramURL, channels.DiscordURL
	channels.TelegramURL, channels.DiscordURL = srv.URL, srv.URL
	t.Cleanup(func() { channels.TelegramURL, channels.DiscordURL = oldT, oldD })
	return f
}

// say makes every call of method answer with status and body from now on;
// with no method, all are taken again.
func (f *fakeServices) say(method string, status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse = func(c serviceCall) (int, string) {
		if method != "" && c.method == method {
			return status, body
		}
		return 0, ""
	}
}

// messages are the calls that carried one, so far.
func (f *fakeServices) messages() []serviceCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []serviceCall
	for _, c := range f.calls {
		if c.method == "sendMessage" || c.method == "webhook" {
			out = append(out, c)
		}
	}
	return out
}

var (
	alone         = place{leader: true, caughtUp: true}
	followerPlace = place{}
	notStarted    = place{down: true}
	behindPlace   = place{leader: true}
)

// connectionFixture serves the connection's routes over a panel's own
// database, from a place a test sets, behind the middleware that writes the
// audit rows and the access log.
type connectionFixture struct {
	t     *testing.T
	db    *sql.DB
	e     *echo.Echo
	h     *ConnectionHandler
	svc   *fakeServices
	place place
	// toLeader is what a follower sent on, as the leader reads it; fromPeer
	// makes every request one that a peer sent, which is not sent on.
	toLeader []string
	fromPeer bool
	audit    *sfdb.AsyncWriter
	answers  []string
}

func newConnectionFixture(t *testing.T) *connectionFixture {
	t.Helper()
	f := &connectionFixture{t: t, db: openMigratedDB(t), svc: newFakeServices(t), place: alone}
	ctx, cancel := context.WithCancel(context.Background())
	f.audit = sfdb.NewAsyncWriter(ctx, f.db, "audit", 64)
	t.Cleanup(func() { cancel(); f.audit.Wait() })
	f.h = NewConnectionHandler(f.db, func() *cluster.Manager { return nil }, func() bool { return false })
	f.h.now = func() time.Time { return christmas }
	own := &panelStore{db: f.db}
	f.h.where = func() (connectionStore, place) { return own, f.place }
	f.h.toLeader = func(c echo.Context) (bool, error) {
		if f.fromPeer {
			return false, nil
		}
		b, err := io.ReadAll(c.Request().Body)
		if err != nil {
			t.Fatalf("the leader could not read the body: %v", err)
		}
		f.toLeader = append(f.toLeader, c.Request().Method+" "+string(b))
		return true, response.OK(c, "the leader's answer")
	}
	f.e = echo.New()
	f.e.Use(mw.RequestLogger())
	f.e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.Set("username", "admin")
			return next(c)
		}
	})
	f.e.Use(mw.AuditMiddleware(f.audit, nil))
	g := f.e.Group("/api/v1/alerts/connection")
	g.GET("", f.h.Get)
	g.PUT("", f.h.Put)
	g.PATCH("", f.h.Patch)
	g.DELETE("", f.h.Delete)
	g.POST("/test", f.h.Test)
	g.POST("/telegram", f.h.FindChats)
	return f
}

type connectionAnswer struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Details map[string]string `json:"details"`
	} `json:"error"`
}

func (f *connectionFixture) call(method, path, body string) (int, connectionAnswer) {
	f.t.Helper()
	r := httptest.NewRequest(method, "/api/v1/alerts/connection"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.e.ServeHTTP(rec, r)
	f.answers = append(f.answers, method+" "+path+" → "+rec.Body.String())
	var ans connectionAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
		f.t.Fatalf("%s %s: %d %q is not the API's envelope", method, path, rec.Code, rec.Body)
	}
	return rec.Code, ans
}

// fields is an answer's data by key.
func (a connectionAnswer) fields(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(a.Data, &m); err != nil {
		t.Fatalf("data %s: %v", a.Data, err)
	}
	return m
}

// put connects with body changed by the pairs: a key and its value, or a key
// and nil to leave it out.
func putBody(changes ...any) string {
	b := map[string]any{
		"kind": "telegram", "bot_token": tokenA, "chat_id": "-1001", "chat_title": "Servers", "url": "",
		"base_url": panelURL, "lang": "en", "off": []string{}, "done_after_min": 10,
	}
	for i := 0; i < len(changes); i += 2 {
		if changes[i+1] == nil {
			delete(b, changes[i].(string))
			continue
		}
		b[changes[i].(string)] = changes[i+1]
	}
	raw, _ := json.Marshal(b)
	return string(raw)
}

// connect connects the panel to a Telegram chat, or fails the test.
func (f *connectionFixture) connect(changes ...any) map[string]any {
	f.t.Helper()
	code, ans := f.call(http.MethodPut, "", putBody(changes...))
	if code != http.StatusOK {
		f.t.Fatalf("connecting: %d %+v", code, ans.Error)
	}
	return ans.fields(f.t)
}

func (f *connectionFixture) stored() (*notify.Connection, notify.State) {
	f.t.Helper()
	c, st, err := notify.LoadLocal(f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	return c, st
}

func wantFailure(t *testing.T, what string, code int, ans connectionAnswer, status int, errCode, reason string) {
	t.Helper()
	if code != status || ans.Error.Code != errCode || ans.Error.Details["reason"] != reason {
		t.Errorf("%s: %d %+v, want %d %s with reason %q", what, code, ans.Error, status, errCode, reason)
	}
}

func hostname(t *testing.T) string {
	t.Helper()
	h, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// The answers are what web/src/types/api.ts AlertConnection reads: every field
// there while connected, and three while not.
func TestAPanelConnectsToATelegramChat(t *testing.T) {
	f := newConnectionFixture(t)
	none := map[string]any{"connected": false, "managers": float64(1), "sender": hostname(t)}
	if code, ans := f.call(http.MethodGet, "", ""); code != http.StatusOK || !reflect.DeepEqual(ans.fields(t), none) {
		t.Fatalf("before: %d %s, want %v", code, ans.Data, none)
	}

	got := f.connect("off", []string{"share_down", "disk_full", "share_down"}, "lang", "ko", "done_after_min", nil)
	want := map[string]any{
		"connected": true, "kind": "telegram", "name": "alpha_alerts_bot", "chat": "Servers", "secret_tail": "5f1c",
		"base_url": panelURL, "lang": "ko", "off": []any{"disk_full", "share_down"}, "done_after_min": float64(10),
		"updated_at": "2026-12-25T09:00:00Z", "updated_by": "admin", "last_sent_at": "2026-12-25T09:00:00Z", "failure": nil,
		"managers": float64(1), "sender": hostname(t),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("connected: %v\nwant       %v", got, want)
	}
	if code, ans := f.call(http.MethodGet, "", ""); code != http.StatusOK || !reflect.DeepEqual(ans.fields(t), want) {
		t.Fatalf("read again: %d %s, want the same", code, ans.Data)
	}
	c, _ := f.stored()
	if c == nil || c.BotToken != tokenA || c.ChatID != "-1001" || c.ID == "" || !c.FirstAt.Equal(christmas) || !c.CreatedAt.Equal(christmas) {
		t.Fatalf("stored %+v, want the token, the chat, an ID and since when", c)
	}

	// The message went the way an alert goes, with the button to press.
	sent := f.svc.messages()
	if len(sent) != 1 || sent[0].secret != tokenA || sent[0].body["chat_id"] != "-1001" {
		t.Fatalf("sent %+v, want one message to the chat", sent)
	}
	button := fmt.Sprint(sent[0].body["reply_markup"])
	if !strings.Contains(button, panelURL+"/settings?tab=alerts") || !strings.Contains(button, "열기") {
		t.Fatalf("its button is %s, want the alerts page in Korean", button)
	}

	if code, ans := f.call(http.MethodDelete, "", ""); code != http.StatusOK || !reflect.DeepEqual(ans.fields(t), none) {
		t.Fatalf("cut: %d %s, want %v", code, ans.Data, none)
	}
	if code, ans := f.call(http.MethodDelete, "", ""); code != http.StatusOK || !reflect.DeepEqual(ans.fields(t), none) {
		t.Fatalf("cut twice: %d %s", code, ans.Data)
	}
}

// Without a list or a failure the page still reads them: off is a list, and
// failure null.
func TestAConnectionWithNothingSwitchedOff(t *testing.T) {
	f := newConnectionFixture(t)
	got := f.connect("off", nil)
	if off, ok := got["off"].([]any); !ok || len(off) != 0 {
		t.Fatalf("off is %v, want an empty list", got["off"])
	}
	c, _ := f.stored()
	if err := (&panelStore{db: f.db}).PutAlertState(notify.State{Connection: c.ID, Failure: &notify.Failure{Reason: "blocked", Since: christmas}}); err != nil {
		t.Fatal(err)
	}
	_, ans := f.call(http.MethodGet, "", "")
	v := ans.fields(t)
	if !reflect.DeepEqual(v["failure"], map[string]any{"reason": "blocked", "since": "2026-12-25T09:00:00Z"}) {
		t.Fatalf("failure is %v, want its reason and since when", v["failure"])
	}
	if at, ok := v["last_sent_at"]; !ok || at != nil {
		t.Fatalf("last_sent_at is %v (%v), want null: nothing went out", at, ok)
	}
}

// The chat is shown by its title, in one line and cut short; by its ID when
// that was typed in and nobody knows the title.
func TestTheNameOfTheChat(t *testing.T) {
	f := newConnectionFixture(t)
	if got := f.connect("chat_title", " Ser\nvers  "+strings.Repeat("x", 300))["chat"]; got != "Ser vers "+strings.Repeat("x", 119) {
		t.Errorf("a long title in two lines is %q", got)
	}
	if got := f.connect("chat_title", "", "chat_id", "@alpha_channel")["chat"]; got != "@alpha_channel" {
		t.Errorf("a chat without a title is %q, want its ID", got)
	}
}

func TestTheOtherTwoServices(t *testing.T) {
	f := newConnectionFixture(t)
	for _, tc := range []struct{ kind, url, path, tail string }{
		{"discord", discordURL, "/api/webhooks/42/canary-path-3d2e", "3d2e"},
		{"webhook", f.svc.url + "/canary-hook-91c0", "/canary-hook-91c0", "91c0"},
	} {
		got := f.connect("kind", tc.kind, "bot_token", "", "chat_id", "", "chat_title", "", "url", tc.url)
		// Not the host either: some services put the secret there.
		if got["kind"] != tc.kind || got["name"] != "" || got["chat"] != "" || got["secret_tail"] != tc.tail {
			t.Errorf("%s: %v, want its kind and the last four characters, and no name", tc.kind, got)
		}
		sent := f.svc.messages()
		if last := sent[len(sent)-1]; last.secret != tc.path {
			t.Errorf("%s: sent to %s, want %s", tc.kind, last.secret, tc.path)
		}
	}
}

// Nothing is saved before the service has taken a message: a connection that
// was never seen to work looks like one that does. Nor is a refusal passed on
// as it came: the web takes a 401 for the end of its own session.
func TestAConnectionIsSavedOnceItsMessageWasTaken(t *testing.T) {
	const (
		unauthorized = `{"ok":false,"error_code":401,"description":"Unauthorized"}`
		noChat       = `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`
		blocked      = `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
		slowDown     = `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":17}}`
	)
	onDiscord := []any{"kind", "discord", "url", discordURL}
	for _, tc := range []struct {
		name    string
		change  []any
		method  string
		status  int
		answer  string
		want    int
		code    string
		reason  string
		message bool // it came to a message
	}{
		{"a wrong token", nil, "getMe", 401, unauthorized, 400, response.ErrAlertConnectionRefused, "token", false},
		{"what is no token", []any{"bot_token", "canary/x"}, "", 0, "", 400, response.ErrAlertConnectionRefused, "token", false},
		{"no token", []any{"bot_token", ""}, "", 0, "", 400, response.ErrAlertConnectionRefused, "token", false},
		{"a chat there is not", nil, "sendMessage", 400, noChat, 400, response.ErrAlertConnectionRefused, "chat", true},
		{"no chat", []any{"chat_id", ""}, "", 0, "", 400, response.ErrAlertConnectionRefused, "chat", false},
		{"a bot that was blocked", nil, "sendMessage", 403, blocked, 400, response.ErrAlertConnectionRefused, "blocked", true},
		{"a webhook that is gone", onDiscord, "webhook", 404, `{"message":"Unknown Webhook"}`, 400, response.ErrAlertConnectionRefused, "url", true},
		{"no webhook", []any{"kind", "webhook", "url", ""}, "", 0, "", 400, response.ErrAlertConnectionRefused, "url", false},
		{"what is no webhook of Discord's", []any{"kind", "discord", "url", panelURL}, "", 0, "", 400, response.ErrAlertConnectionRefused, "url", false},
		{"a service out of order", nil, "sendMessage", 502, `<html>`, 502, response.ErrAlertConnectionUnreachable, "network", true},
		{"a service that is asked too much", nil, "sendMessage", 429, slowDown, 502, response.ErrAlertConnectionUnreachable, "rate", true},
		{"a refusal nobody knows", nil, "sendMessage", 400, `{"ok":false,"description":"Bad Request: x"}`, 502, response.ErrAlertConnectionUnreachable, "other", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newConnectionFixture(t)
			if tc.method != "" {
				f.svc.say(tc.method, tc.status, tc.answer)
			}
			code, ans := f.call(http.MethodPut, "", putBody(tc.change...))
			wantFailure(t, "PUT", code, ans, tc.want, tc.code, tc.reason)
			if tc.reason == "rate" && ans.Error.Details["retry_after"] != "17" {
				t.Errorf("details %v, want how long to wait", ans.Error.Details)
			}
			if n := len(f.svc.messages()); (n > 0) != tc.message {
				t.Errorf("%d messages, want one: %v", n, tc.message)
			}
			if c, _ := f.stored(); c != nil {
				t.Fatalf("saved all the same: %+v", c)
			}
			// It leaves the connection there is as it was, too.
			f.svc.say("", 0, "")
			f.connect("base_url", "https://before.example.com")
			if tc.method != "" {
				f.svc.say(tc.method, tc.status, tc.answer)
				if code, _ := f.call(http.MethodPut, "", putBody(append([]any{"lang", "ko"}, tc.change...)...)); code != tc.want {
					t.Fatalf("over another connection: %d", code)
				}
				if c, _ := f.stored(); c == nil || c.BaseURL != "https://before.example.com" || c.Lang != "en" {
					t.Fatalf("the connection there was is now %+v", c)
				}
			}
		})
	}
}

// The panel's address is what every link starts with: a host and a port, and
// nothing that would make the paths behind it something else.
func TestThePanelsAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://panel.example.com":       "https://panel.example.com",
		"http://192.0.2.10:3628":          "http://192.0.2.10:3628",
		" https://panel.example.com/ ":    "https://panel.example.com",
		"Https://panel.example.com":       "https://panel.example.com",
		"https://[2001:db8::1]:3628":      "https://[2001:db8::1]:3628",
		"":                                "",
		"panel.example.com":               "refused",
		"ftp://panel.example.com":         "refused",
		"javascript:alert(1)":             "refused",
		"https://":                        "refused",
		"https://:3628":                   "refused",
		"https://panel.example.com/x":     "refused",
		"https://panel.example.com?a=1":   "refused",
		"https://panel.example.com/?":     "refused",
		"https://panel.example.com#x":     "refused",
		"https://user@panel.example.com":  "refused",
		"https://panel.example.com:99999": "refused",
		"https://panel.example.com:":      "refused",
		"https://a b":                     "refused",
		"https://panel.example.com\nx":    "refused",
		"https:panel.example.com":         "refused",

		// No browser opens these, though url.Parse takes most of them: another
		// key hit for the ':', what is no name, and numbers that are no address.
		"https://192.0.2.10;3628":   "refused",
		"https://192.0.2.10,3628":   "refused",
		"https://192.0.2.10.3628":   "refused",
		"https://192.0.2.310:3628":  "refused",
		"https://2001:db8::1":       "refused",
		"https://[alpha-node]:3628": "refused",
		"http://alpha-node&x=1":     "refused",
		`https://a"b<c>`:            "refused",
		"https://(none)":            "refused",
		"https://a..b":              "refused",

		"http://alpha-node:3628":         "http://alpha-node:3628",
		"http://alpha_node.example.com.": "http://alpha_node.example.com.",
		"https://9.example.com":          "https://9.example.com",
		"https://xn--9n2bp8q.example":    "https://xn--9n2bp8q.example",
		"https://예시.example.com":         "https://예시.example.com",
	} {
		got, ok := panelAddress(in)
		if !ok {
			got = "refused"
		}
		if got != want {
			t.Errorf("%q is %q, want %q", in, got, want)
		}
	}
	f := newConnectionFixture(t)
	for _, wrong := range []string{"https://panel.example.com/x", "https://192.0.2.10;3628"} {
		code, ans := f.call(http.MethodPut, "", putBody("base_url", wrong))
		wantFailure(t, "PUT with "+wrong, code, ans, 400, response.ErrAlertConnectionRefused, "link")
	}
	if n := len(f.svc.messages()); n != 0 {
		t.Errorf("%d messages were sent with them", n)
	}
	f.connect()
	code, ans := f.call(http.MethodPatch, "", `{"base_url":"ftp://x"}`)
	wantFailure(t, "PATCH with another scheme", code, ans, 400, response.ErrAlertConnectionRefused, "link")
	if c, _ := f.stored(); c.BaseURL != panelURL {
		t.Errorf("the address is now %q", c.BaseURL)
	}
	// Without an address, messages have no link.
	f.connect("base_url", "")
	if sent := f.svc.messages(); sent[len(sent)-1].body["reply_markup"] != nil {
		t.Errorf("a message has a button to nowhere: %v", sent[len(sent)-1].body)
	}
}

// The page cannot send back what it was never shown: a secret left empty, and
// the chat, stay as they are stored. Only for the same service: a bot's token
// is no webhook's address.
func TestWhatIsLeftEmptyStaysAsStored(t *testing.T) {
	f := newConnectionFixture(t)
	f.connect()
	f.connect("bot_token", "", "chat_id", "", "chat_title", "", "lang", "ko")
	if c, _ := f.stored(); c.BotToken != tokenA || c.ChatID != "-1001" || c.ChatTitle != "Servers" || c.Lang != "ko" {
		t.Fatalf("stored %+v, want the token and the chat kept, in Korean", c)
	}
	// A token that was made anew, for the same chat.
	f.connect("bot_token", tokenA2, "chat_id", "")
	if c, _ := f.stored(); c.BotToken != tokenA2 || c.ChatID != "-1001" {
		t.Fatalf("stored %+v, want the new token and the chat kept", c)
	}
	sent := f.svc.messages()
	if last := sent[len(sent)-1]; last.secret != tokenA2 || last.body["chat_id"] != "-1001" {
		t.Fatalf("tried with %+v, want the new token and the stored chat", last)
	}

	for _, kind := range []string{"discord", "webhook"} {
		code, ans := f.call(http.MethodPut, "", putBody("kind", kind, "url", ""))
		wantFailure(t, "a "+kind+" without an address", code, ans, 400, response.ErrAlertConnectionRefused, "url")
	}
	f.connect("kind", "discord", "url", discordURL)
	f.connect("kind", "discord", "url", "", "lang", "ko")
	if c, _ := f.stored(); c.URL != discordURL || c.BotToken != "" || c.ChatID != "" {
		t.Fatalf("stored %+v, want the webhook kept, and nothing of Telegram", c)
	}
	code, ans := f.call(http.MethodPut, "", putBody("bot_token", ""))
	wantFailure(t, "Telegram again without a token", code, ans, 400, response.ErrAlertConnectionRefused, "token")
	code, ans = f.call(http.MethodPut, "", putBody("kind", "webhook", "url", ""))
	wantFailure(t, "another webhook without an address", code, ans, 400, response.ErrAlertConnectionRefused, "url")
}

// What was sent is known to the chat it was sent to. The same chat connected
// again, with a new token, is not told a second time; another chat is told
// everything that is open.
func TestTheSameChatIsNotToldTwice(t *testing.T) {
	f := newConnectionFixture(t)
	f.connect()
	first, _ := f.stored()
	tell := func(c *notify.Connection) {
		t.Helper()
		if err := (&panelStore{db: f.db}).PutAlertState(notify.State{Connection: c.ID, Sent: []notify.Sent{{Key: "disk_full /", Kind: "disk_full"}},
			Failure: &notify.Failure{Reason: "token", Since: christmas}}); err != nil {
			t.Fatal(err)
		}
	}
	tell(first)
	f.h.now = func() time.Time { return christmas.Add(time.Hour) }
	f.connect("bot_token", tokenA2)
	c, st := f.stored()
	if c.ID != first.ID || !c.CreatedAt.Equal(christmas) || !c.UpdatedAt.Equal(christmas.Add(time.Hour)) {
		t.Fatalf("the same bot and chat are %+v, want the connection it was", c)
	}
	if len(st.Sent) != 1 || st.Failure != nil || !st.LastSentAt.Equal(christmas.Add(time.Hour)) {
		t.Fatalf("its state is %+v, want what was sent, and a message that just went out", st)
	}

	for name, change := range map[string][]any{
		"another chat":    {"chat_id", "-1002"},
		"another bot":     {"bot_token", tokenB},
		"another service": {"kind", "discord", "url", discordURL},
	} {
		f.connect()
		before, _ := f.stored()
		tell(before)
		f.connect(change...)
		c, st := f.stored()
		if c.ID == before.ID || !c.CreatedAt.Equal(christmas.Add(time.Hour)) || len(st.Sent) != 0 || st.Failure != nil {
			t.Errorf("%s is %+v, which has been told %+v; want a new connection, told nothing", name, c, st)
		}
		if !c.FirstAt.Equal(christmas) {
			t.Errorf("%s: first connected at %v, want %v: that does not change", name, c.FirstAt, christmas)
		}
	}
}

// A group that Telegram has made a supergroup of has another ID, and takes
// messages under that one only.
func TestAChatThatMovedIsFollowed(t *testing.T) {
	f := newConnectionFixture(t)
	f.connect()
	f.svc.refuse = func(c serviceCall) (int, string) {
		if c.body["chat_id"] == "-1001" {
			return 400, `{"ok":false,"error_code":400,"description":"Bad Request: group chat was upgraded to a supergroup chat","parameters":{"migrate_to_chat_id":-1009876}}`
		}
		return 0, ""
	}
	if code, ans := f.call(http.MethodPost, "/test", ""); code != http.StatusOK {
		t.Fatalf("test: %d %+v", code, ans.Error)
	}
	if c, _ := f.stored(); c.ChatID != "-1009876" {
		t.Fatalf("after a test the chat is %s, want the one it is now", c.ChatID)
	}
	// It is the same chat by either ID.
	before, _ := f.stored()
	f.connect()
	if c, _ := f.stored(); c.ChatID != "-1009876" || c.ID != before.ID {
		t.Fatalf("connected with the old ID, it is %s with the chat %s; want the connection it was, with the ID the chat has now", c.ID, c.ChatID)
	}
	if err := (&panelStore{db: f.db}).PutAlertConnection(notify.Connection{ID: "c9", Kind: notify.ViaTelegram, BotToken: tokenA, ChatID: "-1001"}); err != nil {
		t.Fatal(err)
	}
	f.connect("chat_id", "")
	if c, _ := f.stored(); c.ChatID != "-1009876" || c.ID != "c9" {
		t.Fatalf("a stored chat that has moved since: %s with the chat %s, want c9 with the ID the chat has now", c.ID, c.ChatID)
	}
}

// A message that arrives has to be followed by the connection being saved,
// also when the operator has left the page meanwhile. One that nobody takes is
// given up while the page still waits.
func TestWhatIsTriedIsTriedToTheEnd(t *testing.T) {
	f := newConnectionFixture(t)
	ctx, leave := context.WithCancel(context.Background())
	f.svc.refuse = func(c serviceCall) (int, string) {
		if c.method == "sendMessage" {
			leave()
		}
		return 0, ""
	}
	r := httptest.NewRequestWithContext(ctx, http.MethodPut, "/api/v1/alerts/connection", strings.NewReader(putBody()))
	r.Header.Set("Content-Type", "application/json")
	f.e.ServeHTTP(httptest.NewRecorder(), r)
	if c, st := f.stored(); c == nil || !st.LastSentAt.Equal(christmas) {
		t.Fatalf("the message arrived, and stored are %+v, %+v", c, st)
	}

	old := tryLimit
	t.Cleanup(func() { tryLimit = old })
	tryLimit = 200 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	f.svc.refuse = func(serviceCall) (int, string) { <-release; return 0, "" }
	start := time.Now()
	code, ans := f.call(http.MethodPost, "/test", "")
	wantFailure(t, "a service that does not answer", code, ans, http.StatusBadGateway, response.ErrAlertConnectionUnreachable, "network")
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
}

// B keeps the token by leaving it empty, and is still trying its message when
// A replaces it. A has to wait, or B writes back the token A has replaced.
func TestAChangeStartsFromWhatTheOneBeforeItLeft(t *testing.T) {
	f := newConnectionFixture(t)
	f.connect()
	var once sync.Once
	a := make(chan int, 1)
	f.svc.refuse = func(c serviceCall) (int, string) {
		if c.method != "sendMessage" || c.secret != tokenA {
			return 0, ""
		}
		once.Do(func() {
			go func() {
				r := httptest.NewRequest(http.MethodPut, "/api/v1/alerts/connection", strings.NewReader(putBody("bot_token", tokenA2)))
				r.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				f.e.ServeHTTP(rec, r)
				a <- rec.Code
			}()
			// Without an order between the two, A is saved in this window.
			select {
			case code := <-a:
				a <- code
			case <-time.After(200 * time.Millisecond):
			}
		})
		return 0, ""
	}
	f.connect("bot_token", "", "lang", "ko")
	select {
	case code := <-a:
		if code != http.StatusOK {
			t.Fatalf("A: %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("A never ended")
	}
	if c, _ := f.stored(); c.BotToken != tokenA2 {
		t.Fatalf("stored …%s, want A's token …%s", secretTail(c.BotToken), secretTail(tokenA2))
	}
}

// The panel's own store, as the cluster's: what a request notes down of its
// message must not take what the alerts have sent meanwhile.
func TestUpdatesOfAPanelsStateDoNotOverwriteEachOther(t *testing.T) {
	st := &panelStore{db: openMigratedDB(t)}
	if err := st.PutAlertConnection(notify.Connection{ID: "c1", Kind: notify.ViaTelegram}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if err := st.UpdateAlertState(func(s *notify.State) {
				s.Sent = append(s.Sent, notify.Sent{Key: fmt.Sprint(i), Kind: "disk_full"})
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if s, err := st.AlertState(); err != nil || len(s.Sent) != 20 {
		t.Fatalf("%d of 20 updates are there (%v)", len(s.Sent), err)
	}
}

func TestAChangeOfTheConnection(t *testing.T) {
	f := newConnectionFixture(t)
	code, ans := f.call(http.MethodPatch, "", `{"lang":"ko"}`)
	wantFailure(t, "a change of nothing", code, ans, http.StatusConflict, response.ErrAlertNotConnected, "")

	f.connect()
	before, _ := f.stored()
	n := len(f.svc.messages())
	f.h.now = func() time.Time { return christmas.Add(time.Hour) }
	code, ans = f.call(http.MethodPatch, "", `{"off":["session_done","backup_failed"],"done_after_min":30}`)
	if code != http.StatusOK {
		t.Fatalf("PATCH: %d %+v", code, ans.Error)
	}
	v := ans.fields(t)
	if !reflect.DeepEqual(v["off"], []any{"backup_failed", "session_done"}) || v["done_after_min"] != float64(30) || v["lang"] != "en" || v["base_url"] != panelURL {
		t.Fatalf("answered %v, want the two changes and the rest as it was", v)
	}
	want := *before
	want.Off, want.DoneAfterMin, want.UpdatedAt = []string{"backup_failed", "session_done"}, 30, christmas.Add(time.Hour)
	if c, _ := f.stored(); !reflect.DeepEqual(*c, want) {
		t.Fatalf("stored %#v\nwant   %#v", *c, want)
	}
	if got := len(f.svc.messages()); got != n {
		t.Errorf("a change sent %d messages", got-n)
	}
	if code, ans = f.call(http.MethodPatch, "", `{"off":[],"base_url":"","lang":"ko"}`); code != http.StatusOK {
		t.Fatalf("PATCH: %d %+v", code, ans.Error)
	}
	if c, _ := f.stored(); len(c.Off) != 0 || c.BaseURL != "" || c.Lang != "ko" || c.DoneAfterMin != 30 {
		t.Fatalf("stored %+v, want an empty list and address taken as such", c)
	}

	for body, code := range map[string]string{
		`{"done_after_min":5}`:        response.ErrInvalidValue,
		`{"done_after_min":0}`:        response.ErrInvalidValue,
		`{"lang":"de"}`:               response.ErrInvalidValue,
		`{"off":["disk full"]}`:       response.ErrInvalidValue,
		`{"off":["` + tokenA + `"]}`:  response.ErrInvalidValue,
		`{"off":"` + tokenA + `"}`:    response.ErrInvalidBody,
		`{"lang":` + tokenA + `}`:     response.ErrInvalidBody,
		`{"base_url":"javascript:x"}`: response.ErrAlertConnectionRefused,
		`{"base_url":"https://a/b"}`:  response.ErrAlertConnectionRefused,
		`{"off":["a","b","c","d` + strings.Repeat(`","x`, 90) + `"]}`: "",
	} {
		status, ans := f.call(http.MethodPatch, "", body)
		if code == "" { // 94 entries, but five kinds
			if status != http.StatusOK {
				t.Errorf("%.40s: %d %+v, want 200", body, status, ans.Error)
			}
			continue
		}
		if status != http.StatusBadRequest || ans.Error.Code != code {
			t.Errorf("%s: %d %+v, want 400 %s", body, status, ans.Error, code)
		}
	}
	for _, change := range [][]any{{"lang", "de"}, {"done_after_min", 5}, {"off", []string{"disk full"}}, {"kind", "pager"}, {"kind", ""}} {
		if status, ans := f.call(http.MethodPut, "", putBody(change...)); status != http.StatusBadRequest || ans.Error.Code != response.ErrInvalidValue {
			t.Errorf("PUT with %v: %d %+v, want 400 %s", change, status, ans.Error, response.ErrInvalidValue)
		}
	}
}

func TestATestOfTheConnection(t *testing.T) {
	f := newConnectionFixture(t)
	code, ans := f.call(http.MethodPost, "/test", "")
	wantFailure(t, "a test of nothing", code, ans, http.StatusConflict, response.ErrAlertNotConnected, "")
	if n := len(f.svc.messages()); n != 0 {
		t.Fatalf("%d messages", n)
	}

	f.connect("lang", "ko")
	c, _ := f.stored()
	failing := notify.State{Connection: c.ID, Sent: []notify.Sent{{Key: "k", Kind: "disk_full"}}, LastSentAt: christmas, Failure: &notify.Failure{Reason: "blocked", Since: christmas}}
	if err := (&panelStore{db: f.db}).PutAlertState(failing); err != nil {
		t.Fatal(err)
	}
	f.h.now = func() time.Time { return christmas.Add(time.Hour) }

	// A test that is not taken says why, and changes nothing: whether alerts
	// go out is for the alerts to find out.
	f.svc.say("sendMessage", 403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was kicked from the supergroup chat"}`)
	code, ans = f.call(http.MethodPost, "/test", "")
	wantFailure(t, "a test", code, ans, http.StatusBadRequest, response.ErrAlertConnectionRefused, "blocked")
	if _, st := f.stored(); !reflect.DeepEqual(st, failing) {
		t.Fatalf("a test that failed made the state %+v", st)
	}

	f.svc.say("", 0, "")
	if code, ans = f.call(http.MethodPost, "/test", ""); code != http.StatusOK {
		t.Fatalf("a test: %d %+v", code, ans.Error)
	}
	if v := ans.fields(t); v["last_sent_at"] != "2026-12-25T10:00:00Z" || v["failure"] != nil {
		t.Fatalf("answered %v, want a message that just went out and no failure", v)
	}
	if _, st := f.stored(); len(st.Sent) != 1 || st.Failure != nil {
		t.Fatalf("the state is %+v, want what was sent before kept", st)
	}
	sent := f.svc.messages()
	if last := sent[len(sent)-1]; !strings.Contains(fmt.Sprint(last.body["text"]), "시험") || last.body["disable_notification"] != nil {
		t.Fatalf("sent %v, want a message in Korean, with its sound", last.body)
	}
}

// The first message says how much there is to look at, so that nobody takes
// the silence after it for all being well. Not known, it says nothing of it.
func TestTheMessageSaysHowMuchNeedsTheOperator(t *testing.T) {
	f := newConnectionFixture(t)
	text := func(changes ...any) string {
		t.Helper()
		f.connect(changes...)
		sent := f.svc.messages()
		return fmt.Sprint(sent[len(sent)-1].body["text"])
	}
	if got := text(); strings.Contains(got, "\n") {
		t.Errorf("without a count it says %q, want one line", got)
	}
	n, known := 0, true
	f.h.Problems = func(context.Context) (int, bool) { return n, known }
	for _, tc := range []struct {
		n        int
		lang, in string
	}{
		{3, "ko", "3개"}, {1, "ko", "1개"}, {0, "ko", "없어요"},
		{3, "en", "3 things need"}, {1, "en", "1 thing needs"}, {0, "en", "Nothing needs"},
	} {
		n = tc.n
		if got := text("lang", tc.lang); !strings.Contains(got, tc.in) {
			t.Errorf("%d in %s: %q, want %q in it", tc.n, tc.lang, got, tc.in)
		}
	}
	known = false
	if got := text(); strings.Contains(got, "\n") {
		t.Errorf("not known, it says %q, want one line", got)
	}
}

// What Home says of the alerts: they cannot say it themselves.
func TestHomeKnowsWhetherTheAlertsWork(t *testing.T) {
	f := newConnectionFixture(t)
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	f.h.now = func() time.Time { return now }
	if f.h.Connected() {
		t.Error("connected before anybody did it")
	}
	f.connect()
	if !f.h.Connected() {
		t.Error("not connected afterwards")
	}
	since := now.Add(-59 * time.Minute)
	fail := func(st *notify.State) { st.Failure = &notify.Failure{Reason: channels.ReasonNetwork, Since: since} }
	st, _ := f.h.where()
	if err := st.UpdateAlertState(fail); err != nil {
		t.Fatal(err)
	}
	if at, ok := f.h.Failing(); ok {
		t.Errorf("failing since %v, which is less than an hour", at)
	}
	since = now.Add(-time.Hour)
	if err := st.UpdateAlertState(fail); err != nil {
		t.Fatal(err)
	}
	if at, ok := f.h.Failing(); !ok || !at.Equal(since) {
		t.Errorf("failing: %v, %v; want since %v", at, ok, since)
	}
	// A cluster that did not start keeps its connection out of reach: that is
	// no reason to advise making one.
	f.h.where = func() (connectionStore, place) { return nil, place{down: true} }
	if _, ok := f.h.Failing(); ok || !f.h.Connected() {
		t.Error("out of reach is taken for not connected, or for failing")
	}
}

func TestTheChatsABotCanWriteTo(t *testing.T) {
	f := newConnectionFixture(t)
	want := map[string]any{"bot": "alpha_alerts_bot", "chats": []any{map[string]any{"id": "-1001", "title": "Servers", "type": "supergroup"}}}
	code, ans := f.call(http.MethodPost, "/telegram", `{"bot_token":"`+tokenA+`"}`)
	if code != http.StatusOK || !reflect.DeepEqual(ans.fields(t), want) {
		t.Fatalf("got %d %s, want %v", code, ans.Data, want)
	}
	if c, _ := f.stored(); c != nil {
		t.Fatalf("looking for a chat stored %+v", c)
	}
	code, ans = f.call(http.MethodPost, "/telegram", `{}`)
	wantFailure(t, "without a token", code, ans, http.StatusBadRequest, response.ErrAlertConnectionRefused, "token")
	code, ans = f.call(http.MethodPost, "/telegram", tokenA)
	wantFailure(t, "with no JSON", code, ans, http.StatusBadRequest, response.ErrInvalidBody, "")

	f.svc.say("getUpdates", 200, `{"ok":true,"result":[]}`)
	if code, ans = f.call(http.MethodPost, "/telegram", `{"bot_token":"`+tokenA+`"}`); code != http.StatusOK || !strings.Contains(string(ans.Data), `"chats":[]`) {
		t.Fatalf("before anybody has written: %d %s, want an empty list", code, ans.Data)
	}
	// The page goes on with a chat ID typed in, and shows whose it is.
	f.svc.say("getUpdates", 409, `{"ok":false,"error_code":409,"description":"Conflict: terminated by other getUpdates request"}`)
	code, ans = f.call(http.MethodPost, "/telegram", `{"bot_token":"`+tokenA+`"}`)
	wantFailure(t, "another program's bot", code, ans, http.StatusBadRequest, response.ErrAlertConnectionRefused, "busy")
	if ans.Error.Details["bot"] != "alpha_alerts_bot" {
		t.Errorf("details %v, want the bot's name", ans.Error.Details)
	}
	f.svc.say("getMe", 401, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
	code, ans = f.call(http.MethodPost, "/telegram", `{"bot_token":"`+tokenA+`"}`)
	wantFailure(t, "a wrong token", code, ans, http.StatusBadRequest, response.ErrAlertConnectionRefused, "token")

	// To send to another chat, the token need not be typed again.
	f.svc.say("", 0, "")
	f.connect()
	if code, ans = f.call(http.MethodPost, "/telegram", `{"bot_token":""}`); code != http.StatusOK || !reflect.DeepEqual(ans.fields(t), want) {
		t.Fatalf("with the stored token: %d %s, want %v", code, ans.Data, want)
	}
	f.connect("kind", "discord", "url", discordURL)
	code, ans = f.call(http.MethodPost, "/telegram", `{}`)
	wantFailure(t, "with a webhook stored", code, ans, http.StatusBadRequest, response.ErrAlertConnectionRefused, "token")
}

// everyWrite is every route but the read, with a body it would take.
var everyWrite = []struct{ method, path, body string }{
	{http.MethodPut, "", putBody()},
	{http.MethodPatch, "", `{"lang":"ko"}`},
	{http.MethodDelete, "", ""},
	{http.MethodPost, "/test", ""},
	{http.MethodPost, "/telegram", `{"bot_token":"` + tokenA + `"}`},
}

// The leader is the one that sends, so it has to try as well. A read is
// answered from the manager's own copy: it works without a leader.
func TestAFollowerSendsWritesToTheLeader(t *testing.T) {
	f := newConnectionFixture(t)
	f.connect()
	f.place = followerPlace
	calls := len(f.svc.calls)
	for _, w := range everyWrite {
		code, ans := f.call(w.method, w.path, w.body)
		if code != http.StatusOK || string(ans.Data) != `"the leader's answer"` {
			t.Errorf("%s %s: %d %s, want the leader's answer", w.method, w.path, code, ans.Data)
		}
		if got := f.toLeader[len(f.toLeader)-1]; got != w.method+" "+w.body {
			t.Errorf("sent on %q, want the request as it came", got)
		}
	}
	if len(f.toLeader) != len(everyWrite) || len(f.svc.calls) != calls {
		t.Errorf("%d requests sent on and %d calls made here, want all of them and none", len(f.toLeader), len(f.svc.calls)-calls)
	}
	if code, ans := f.call(http.MethodGet, "", ""); code != http.StatusOK || ans.fields(t)["connected"] != true {
		t.Errorf("a read on a follower: %d %s, want its own copy", code, ans.Data)
	}
	if c, _ := f.stored(); c == nil || c.Lang != "en" {
		t.Errorf("a follower changed its own copy: %+v", c)
	}
}

// A message that goes out before the connection can be saved says something
// that is not so. A leader that lost its place, or has not caught up with it,
// says so first.
func TestAManagerThatCannotSaveSendsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		place    place
		fromPeer bool
		status   int
		code     string
		words    string
	}{
		"a leader behind":                    {behindPlace, false, http.StatusServiceUnavailable, response.ErrInternalError, "catching up"},
		"a follower taken for the leader":    {followerPlace, true, http.StatusServiceUnavailable, response.ErrInternalError, "not the cluster leader"},
		"a member whose cluster did not run": {notStarted, false, http.StatusConflict, response.ErrClusterNotRunning, "cluster member"},
	} {
		f := newConnectionFixture(t)
		f.place, f.fromPeer = tc.place, tc.fromPeer
		for _, w := range everyWrite {
			code, ans := f.call(w.method, w.path, w.body)
			if code != tc.status || ans.Error.Code != tc.code || !strings.Contains(ans.Error.Message, tc.words) {
				t.Errorf("%s: %s %s: %d %+v, want %d %s saying %q", name, w.method, w.path, code, ans.Error, tc.status, tc.code, tc.words)
			}
		}
		if len(f.svc.calls) != 0 || len(f.toLeader) != 0 {
			t.Errorf("%s: %d calls to a service, %d requests sent on; want neither", name, len(f.svc.calls), len(f.toLeader))
		}
		var rows int
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM alert_connection`).Scan(&rows); err != nil || rows != 0 {
			t.Errorf("%s: %d rows written to this server's own table (%v)", name, rows, err)
		}
	}
	// It does not know the cluster's connection either: "none" would be wrong.
	f := newConnectionFixture(t)
	f.place = notStarted
	code, ans := f.call(http.MethodGet, "", "")
	wantFailure(t, "a read there", code, ans, http.StatusConflict, response.ErrClusterNotRunning, "")
}

// The token is written once and never comes back: not in an answer or a
// refusal, nor in the audit rows, the access log or any other table. Its last
// four characters do. It did reach the service and its own row: the test looks
// where it would show.
func TestNoSecretLeaves(t *testing.T) {
	logs := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	f := newConnectionFixture(t)
	bodies := []struct{ method, path, body string }{
		{http.MethodPut, "", putBody()},
		{http.MethodPut, "", putBody("bot_token", tokenA2)},
		{http.MethodPut, "", putBody("bot_token", "", "chat_id", "")},
		{http.MethodPut, "", putBody("bot_token", tokenB+"/x")},
		{http.MethodPut, "", putBody("base_url", "https://"+tokenA+"/"+tokenA)},
		{http.MethodPut, "", putBody("lang", tokenA)},
		{http.MethodPut, "", putBody("kind", tokenA)},
		{http.MethodPut, "", putBody("off", []string{tokenA})},
		{http.MethodPut, "", putBody("off", tokenA)},
		{http.MethodPut, "", `{"bot_token":"` + tokenA + `",}`},
		{http.MethodPut, "", putBody("kind", "discord", "url", discordURL)},
		{http.MethodPut, "", putBody("kind", "discord", "url", "https://evil.example/canary-x")},
		{http.MethodPut, "", putBody("kind", "webhook", "url", f.svc.url+"/canary-hook-91c0?key=canary-key-1")},
		{http.MethodPut, "", putBody("kind", "webhook", "url", "ftp://canary.example/canary-x")},
		{http.MethodPatch, "", `{"lang":"ko"}`},
		{http.MethodPatch, "", `{"off":"` + tokenA + `"}`},
		{http.MethodPost, "/test", ""},
		{http.MethodPost, "/telegram", `{"bot_token":"` + tokenA + `"}`},
		{http.MethodPost, "/telegram", `{"bot_token":` + tokenA + `}`},
		{http.MethodPost, "/telegram", `{}`},
		{http.MethodGet, "", ""},
		{http.MethodDelete, "", ""},
	}
	everything := func() {
		for _, b := range bodies {
			f.call(b.method, b.path, b.body)
		}
	}
	everything()
	for _, refusal := range []struct {
		method string
		status int
		body   string
	}{
		{"getMe", 401, `{"ok":false,"error_code":401,"description":"Unauthorized"}`},
		{"sendMessage", 400, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`},
		{"getUpdates", 409, `{"ok":false,"error_code":409,"description":"Conflict"}`},
		{"webhook", 404, `{"message":"Unknown Webhook"}`},
		{"sendMessage", 200, `not Telegram`},
	} {
		f.svc.say(refusal.method, refusal.status, refusal.body)
		everything()
	}
	f.svc.say("", 0, "")
	f.connect()
	c, _ := f.stored()
	if err := (&panelStore{db: f.db}).PutAlertState(notify.State{Connection: c.ID, Failure: &notify.Failure{Reason: "token", Since: christmas}}); err != nil {
		t.Fatal(err)
	}
	// With nobody there: the error of the call has the address in it.
	oldT, oldD := channels.TelegramURL, channels.DiscordURL
	channels.TelegramURL, channels.DiscordURL = "http://127.0.0.1:1", "http://127.0.0.1:1"
	everything()
	channels.TelegramURL, channels.DiscordURL = oldT, oldD
	f.connect()

	if c, _ := f.stored(); c.BotToken != tokenA {
		t.Fatalf("stored %q, want the token: nothing else here would show it", c.BotToken)
	}
	if sent := f.svc.messages(); !slices.ContainsFunc(sent, func(c serviceCall) bool { return c.secret == tokenA }) {
		t.Fatal("the service never got the token")
	}
	if !strings.Contains(strings.Join(f.answers, "\n"), `"secret_tail":"5f1c"`) {
		t.Fatal("no answer says which token it is")
	}

	deadline := time.Now().Add(5 * time.Second)
	for rows := 0; rows < 20; time.Sleep(10 * time.Millisecond) {
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit_logs`).Scan(&rows); err != nil || time.Now().After(deadline) {
			t.Fatalf("%d audit rows (%v), want one for every write", rows, err)
		}
	}
	places := map[string]string{"an answer": strings.Join(f.answers, "\n"), "the log": logs.String()}
	for name, dump := range tablesOf(t, f.db) {
		if name != "alert_connection" {
			places["the table "+name] = dump
		}
	}
	for _, needed := range []string{"the table audit_logs", "the table settings", "the table alert_channels"} {
		if _, ok := places[needed]; !ok {
			t.Fatalf("%s was not looked at", needed)
		}
	}
	if !strings.Contains(places["the log"], "/api/v1/alerts/connection") || !strings.Contains(places["the table audit_logs"], "/api/v1/alerts/connection") {
		t.Fatal("the log or the audit has no line of these requests")
	}
	for where, text := range places {
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "canary") {
				t.Errorf("%s has it: %s", where, line)
			}
		}
	}
}

// tablesOf is everything in db, as text by table.
func tablesOf(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	var names []string
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	rows.Close()
	out := map[string]string{}
	for _, n := range names {
		rows, err := db.Query(`SELECT * FROM "` + n + `"`)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		cols, _ := rows.Columns()
		var b strings.Builder
		for rows.Next() {
			vals := make([]any, len(cols))
			for i := range vals {
				vals[i] = new(any)
			}
			if err := rows.Scan(vals...); err != nil {
				t.Fatal(err)
			}
			for _, v := range vals {
				fmt.Fprintf(&b, "%v ", *v.(*any))
			}
			b.WriteString("\n")
		}
		rows.Close()
		out[n] = b.String()
	}
	return out
}

// On a manager the connection is the cluster's: in its replicated state, and
// not in the server's own table. The sender is the leader, by its name; with
// most managers gone there is none, and what the connection is can still be
// read.
func TestAClustersConnectionIsInItsReplicatedState(t *testing.T) {
	svc := newFakeServices(t)
	db := openMigratedDB(t)
	var mgr *cluster.Manager
	running := true
	h := NewConnectionHandler(db, func() *cluster.Manager { return mgr }, func() bool { return !running })
	e := echo.New()
	e.GET("/c", h.Get)
	e.PUT("/c", h.Put)
	do := func(method, body string) (int, connectionAnswer) {
		t.Helper()
		r := httptest.NewRequest(method, "/c", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, r)
		var ans connectionAnswer
		if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
			t.Fatalf("%s: %d %s", method, rec.Code, rec.Body)
		}
		return rec.Code, ans
	}

	running = false
	if code, ans := do(http.MethodPut, putBody()); code != http.StatusConflict || ans.Error.Code != response.ErrClusterNotRunning {
		t.Fatalf("a member whose cluster did not start: %d %+v", code, ans.Error)
	}
	running = true

	mgr = oneNodeCluster(t, "alpha-node")
	code, ans := do(http.MethodPut, putBody())
	if code != http.StatusOK {
		t.Fatalf("PUT: %d %+v", code, ans.Error)
	}
	if v := ans.fields(t); v["sender"] != "alpha-node" || v["managers"] != float64(1) || v["last_sent_at"] == nil {
		t.Fatalf("answered %v, want the leader's name", v)
	}
	if c, err := mgr.AlertConnection(); err != nil || c == nil || c.BotToken != tokenA {
		t.Fatalf("the cluster has %+v, %v", c, err)
	}
	if c, _, err := notify.LoadLocal(db); err != nil || c != nil {
		t.Fatalf("the server's own table has %+v, %v; want nothing", c, err)
	}
	if code, ans = do(http.MethodGet, ""); code != http.StatusOK || ans.fields(t)["connected"] != true {
		t.Fatalf("GET: %d %s", code, ans.Data)
	}
	// A leader that has not taken the sending over, as one of an older version
	// never does, is not called the sender.
	if err := mgr.UpdateAlertState(func(s *notify.State) { s.Keeper = "the one before" }); err != nil {
		t.Fatal(err)
	}
	if _, ans = do(http.MethodGet, ""); ans.fields(t)["sender"] != "" || ans.fields(t)["leader"] != "alpha-node" {
		t.Fatalf("answered %s, want no sender and the leader's name", ans.Data)
	}
	if keys := slices.Sorted(maps.Keys(mgr.GetRaft().GetFSM().ConfigWithPrefix("alerts/"))); !slices.Equal(keys, []string{"alerts/connection", "alerts/state"}) {
		t.Fatalf("replicated: %v", keys)
	}

	// A second voter that is not there: the leader steps down for good.
	_ = mgr.GetRaft().PromoteToVoter("ghost", "127.0.0.1:1")
	for deadline := time.Now().Add(20 * time.Second); mgr.IsLeader() || mgr.GetRaft().LeaderID() != ""; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the leader did not step down")
		}
	}
	sent := len(svc.messages())
	if code, ans = do(http.MethodPut, putBody("lang", "ko")); code != http.StatusServiceUnavailable || ans.Error.Code != response.ErrInternalError || !strings.Contains(ans.Error.Message, "No cluster leader") {
		t.Fatalf("PUT without a leader: %d %+v, want 503 saying so", code, ans.Error)
	}
	if n := len(svc.messages()); n != sent {
		t.Fatalf("%d messages went out for a connection nobody could save", n-sent)
	}
	code, ans = do(http.MethodGet, "")
	if code != http.StatusOK {
		t.Fatalf("GET without a leader: %d %+v", code, ans.Error)
	}
	if v := ans.fields(t); v["connected"] != true || v["sender"] != "" || v["lang"] != "en" {
		t.Fatalf("read without a leader: %v, want the connection, and nobody who sends", v)
	}
}

// oneNodeCluster is a cluster this process leads, on loopback.
func oneNodeCluster(t *testing.T, name string) *cluster.Manager {
	t.Helper()
	var port int
	for range 20 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port = l.Addr().(*net.TCPAddr).Port
		l.Close()
		if next, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port+1)); err == nil {
			next.Close()
			break
		}
	}
	dir := t.TempDir()
	mgr := cluster.NewManager(&config.ClusterConfig{
		NodeName: name, AdvertiseAddress: "127.0.0.1", GRPCPort: port, APIPort: 1,
		DataDir: filepath.Join(dir, "raft"), CertDir: filepath.Join(dir, "certs"),
	})
	if err := mgr.Init("alerts"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Shutdown)
	return mgr
}
