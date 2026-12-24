package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/notify"
)

// No test of this package reaches a real service: one that does not start a
// server of its own (fakeService) finds nobody at this address.
func init() {
	loopbackOnly()
	TelegramURL, DiscordURL = "http://127.0.0.1:1", "http://127.0.0.1:1"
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

const canaryToken = "1234567890:canary-token-5f1c"

// answer is one of a fakeService's, status 200 when it says none.
type answer struct {
	status int
	header map[string]string
	body   string
}

// asked is a request a fakeService got.
type asked struct {
	path, query string
	body        map[string]any
}

// fakeService stands for Telegram, Discord and a webhook alike: it gives its
// answers in turn, the last one from then on.
type fakeService struct {
	url  string
	got  []asked
	next []answer
}

func newFakeService(t *testing.T, answers ...answer) *fakeService {
	t.Helper()
	f := &fakeService{next: answers}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		a := asked{path: r.URL.Path, query: r.URL.RawQuery}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &a.body); err != nil {
				t.Errorf("%s was sent %q, which is no JSON object: %v", r.URL.Path, raw, err)
			}
		}
		f.got = append(f.got, a)
		ans := f.next[0]
		if len(f.next) > 1 {
			f.next = f.next[1:]
		}
		for k, v := range ans.header {
			w.Header().Set(k, v)
		}
		if ans.status == 0 {
			ans.status = http.StatusOK
		}
		w.WriteHeader(ans.status)
		_, _ = io.WriteString(w, ans.body)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	oldT, oldD := TelegramURL, DiscordURL
	TelegramURL, DiscordURL = srv.URL, srv.URL
	t.Cleanup(func() { TelegramURL, DiscordURL = oldT, oldD })
	return f
}

func telegram() notify.Connection {
	return notify.Connection{Kind: notify.ViaTelegram, BotToken: canaryToken, ChatID: "-1001234567890"}
}

func discord() notify.Connection {
	return notify.Connection{Kind: notify.ViaDiscord, URL: "https://discord.com/api/webhooks/42/canary-path"}
}

func webhook(base string) notify.Connection {
	return notify.Connection{Kind: notify.ViaWebhook, URL: base + "/canary-path?key=canary-key"}
}

const taken = `{"ok":true,"result":{"message_id":7}}`

// refusal is err as a SendError, with nothing of any secret in what it says.
func refusal(t *testing.T, err error) *SendError {
	t.Helper()
	var se *SendError
	if !errors.As(err, &se) {
		t.Fatalf("got %v (%T), want a SendError", err, err)
	}
	if s := fmt.Sprintf("%v %+v %#v", err, err, err); strings.Contains(s, "canary") || strings.Contains(s, "http") {
		t.Fatalf("the error says %s", s)
	}
	return se
}

func TestATelegramMessage(t *testing.T) {
	f := newFakeService(t, answer{body: taken})
	m := Message{
		Lines:    []string{"`alpha-node`: `web` stopped", "1 < 2 & 3"},
		Link:     "https://192.0.2.10:3628/docker/containers?container=3f2a&tab=logs",
		LinkText: "Open",
	}
	if err := SendMessage(context.Background(), telegram(), m); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != 1 || f.got[0].path != "/bot"+canaryToken+"/sendMessage" {
		t.Fatalf("asked %+v, want one sendMessage", f.got)
	}
	want := map[string]any{
		"chat_id":              "-1001234567890",
		"text":                 "<code>alpha-node</code>: <code>web</code> stopped\n1 &lt; 2 &amp; 3",
		"parse_mode":           "HTML",
		"link_preview_options": map[string]any{"is_disabled": true},
		"reply_markup": map[string]any{"inline_keyboard": []any{[]any{
			map[string]any{"text": "Open", "url": "https://192.0.2.10:3628/docker/containers?container=3f2a&tab=logs"},
		}}},
	}
	if !reflect.DeepEqual(f.got[0].body, want) {
		t.Fatalf("sent %v\nwant %v", f.got[0].body, want)
	}

	if err := SendMessage(context.Background(), telegram(), Message{Lines: []string{"over"}, Silent: true}); err != nil {
		t.Fatal(err)
	}
	if b := f.got[1].body; b["disable_notification"] != true || b["reply_markup"] != nil {
		t.Fatalf("a silent message without a link was sent as %v", b)
	}
}

// Names come from other servers. Whatever one holds, it is a name in one line:
// no mark-up, no line of its own, and between its marks no link either.
func TestANameIsOnlyAName(t *testing.T) {
	f := newFakeService(t, answer{body: taken})
	hostile := "web</code><a href=\"https://evil.example\">x</a>\nSecond line\u2028third"
	if err := SendMessage(context.Background(), telegram(), Message{Lines: []string{"`" + hostile + "` stopped", "one ` alone"}}); err != nil {
		t.Fatal(err)
	}
	text, _ := f.got[0].body["text"].(string)
	want := "<code>web&lt;/code&gt;&lt;a href=&#34;https://evil.example&#34;&gt;x&lt;/a&gt; Second line third</code> stopped\none ` alone"
	if text != want {
		t.Fatalf("sent %q\nwant %q", text, want)
	}
}

// Telegram refuses some addresses in a button: a host with no dot, a port it
// does not like. The message must still arrive, with the address to read. The
// refusal quotes the address, whose host may hold any word the other refusals
// are told by.
func TestARefusedButtonGoesAsText(t *testing.T) {
	f := newFakeService(t,
		answer{status: 400, body: `{"ok":false,"error_code":400,"description":"Bad Request: inline keyboard button URL 'http://chat-not-found-rights:3628/x?a=1&b=2' is invalid: Wrong HTTP URL"}`},
		answer{body: taken})
	m := Message{Lines: []string{"hello"}, Link: "http://chat-not-found-rights:3628/x?a=1&b=2", LinkText: "Open"}
	if err := SendMessage(context.Background(), telegram(), m); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != 2 {
		t.Fatalf("asked %d times, want twice", len(f.got))
	}
	again := f.got[1].body
	if again["text"] != "hello\nOpen: http://chat-not-found-rights:3628/x?a=1&amp;b=2" || again["reply_markup"] != nil {
		t.Fatalf("the second time it sent %v, want the address as text and no button", again)
	}
	if !reflect.DeepEqual(again["link_preview_options"], map[string]any{"is_disabled": true}) {
		t.Fatalf("the second time it sent %v: Telegram's servers would come for a preview of the panel", again)
	}
}

func TestWhyTelegramDidNotTakeAMessage(t *testing.T) {
	long := strings.Repeat("x", 9000)
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		reason     string
		retryAfter time.Duration
		movedTo    string
	}{
		{"a token that was replaced", 401, `{"ok":false,"error_code":401,"description":"Unauthorized"}`, ReasonToken, 0, ""},
		{"a token of no bot", 404, `{"ok":false,"error_code":404,"description":"Not Found"}`, ReasonToken, 0, ""},
		{"no such chat", 400, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`, ReasonChat, 0, ""},
		{"an ID of nobody", 400, `{"ok":false,"error_code":400,"description":"Bad Request: PEER_ID_INVALID"}`, ReasonChat, 0, ""},
		{"a group that became a supergroup", 400, `{"ok":false,"error_code":400,"description":"Bad Request: group chat was upgraded to a supergroup chat","parameters":{"migrate_to_chat_id":-1009876543210}}`, ReasonChat, 0, "-1009876543210"},
		{"a bot blocked by the user", 403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`, ReasonBlocked, 0, ""},
		{"a bot that may not write", 400, `{"ok":false,"error_code":400,"description":"Bad Request: not enough rights to send text messages to the chat"}`, ReasonBlocked, 0, ""},
		{"too many messages", 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 17","parameters":{"retry_after":17}}`, ReasonRate, 17 * time.Second, ""},
		{"far too many", 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 90000","parameters":{"retry_after":90000}}`, ReasonRate, time.Hour, ""},
		{"Telegram out of order", 502, `{"ok":false,"error_code":502,"description":"Bad Gateway"}`, ReasonNetwork, 0, ""},
		{"a proxy's page in between", 200, `<html>sign in to the network</html>`, ReasonNetwork, 0, ""},
		{"a refusal nobody knows", 400, `{"ok":false,"error_code":400,"description":"Bad Request: ` + long + `"}`, ReasonOther, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeService(t, answer{status: tc.status, body: tc.body})
			se := refusal(t, SendMessage(context.Background(), telegram(), Message{Lines: []string{"hello"}}))
			if se.Reason != tc.reason || se.RetryAfter != tc.retryAfter || se.MovedTo != tc.movedTo {
				t.Fatalf("got %+v, want reason %s, retry after %v, moved to %q", *se, tc.reason, tc.retryAfter, tc.movedTo)
			}
			if len(f.got) != 1 {
				t.Fatalf("asked %d times, want once", len(f.got))
			}
		})
	}
}

// net/http puts the address in its errors, and the token is in the address.
func TestALostServiceIsNotNamed(t *testing.T) {
	broken := makeBrokenServer(t)
	oldT, oldD := TelegramURL, DiscordURL
	TelegramURL, DiscordURL = broken, broken
	t.Cleanup(func() { TelegramURL, DiscordURL = oldT, oldD })
	for name, send := range map[string]func() error{
		"telegram": func() error { return SendMessage(context.Background(), telegram(), Message{Lines: []string{"x"}}) },
		"discord":  func() error { return SendMessage(context.Background(), discord(), Message{Lines: []string{"x"}}) },
		"webhook": func() error {
			return SendMessage(context.Background(), webhook(broken), Message{Lines: []string{"x"}})
		},
		"the bot":   func() error { _, err := TelegramBot(context.Background(), canaryToken); return err },
		"the chats": func() error { _, err := TelegramChats(context.Background(), canaryToken); return err },
	} {
		if se := refusal(t, send()); se.Reason != ReasonNetwork {
			t.Errorf("%s: reason %s, want %s", name, se.Reason, ReasonNetwork)
		}
	}
}

// What cannot be a token, a chat or a webhook is refused here. A token goes
// into the path of a request, so one with a slash in it would ask for
// something else.
func TestWhatCannotBeOneIsNotSent(t *testing.T) {
	f := newFakeService(t, answer{body: taken})
	send := func(change func(*notify.Connection)) error {
		c := telegram()
		change(&c)
		return SendMessage(context.Background(), c, Message{Lines: []string{"x"}})
	}
	cases := map[string]struct {
		err    error
		reason string
	}{
		"a kind there is not": {send(func(c *notify.Connection) { c.Kind = "pager" }), ReasonOther},
		"no webhook":          {send(func(c *notify.Connection) { c.Kind = notify.ViaWebhook }), ReasonURL},
		"another scheme":      {send(func(c *notify.Connection) { c.Kind, c.URL = notify.ViaWebhook, "ftp://192.0.2.5/x" }), ReasonURL},
		"a webhook that is not Discord's": {send(func(c *notify.Connection) {
			c.Kind, c.URL = notify.ViaDiscord, "https://discord.com.evil.example/api/webhooks/1/x"
		}), ReasonURL},
	}
	for _, token := range []string{"", "canary", "1:canary/../getMe", "1:canary?x=", "1:canary token"} {
		_, err := TelegramBot(context.Background(), token)
		cases["the token "+token] = struct {
			err    error
			reason string
		}{err, ReasonToken}
	}
	for _, chat := range []string{"", "Servers", "12x", "@a b"} {
		cases["the chat "+chat] = struct {
			err    error
			reason string
		}{send(func(c *notify.Connection) { c.ChatID = chat }), ReasonChat}
	}
	for name, tc := range cases {
		if se := refusal(t, tc.err); se.Reason != tc.reason {
			t.Errorf("%s: reason %s, want %s", name, se.Reason, tc.reason)
		}
	}
	if len(f.got) != 0 {
		t.Fatalf("asked %+v, want nothing", f.got)
	}
	if err := send(func(c *notify.Connection) { c.ChatID = "@alpha_channel" }); err != nil {
		t.Fatalf("a public channel by its name: %v", err)
	}
}

// A redirect of a POST comes back as a GET, whose answer says nothing of the
// message; and following one of Telegram's would name the token in Referer.
func TestARedirectIsNotFollowed(t *testing.T) {
	followed := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { followed = true }))
	defer elsewhere.Close()
	f := newFakeService(t, answer{status: http.StatusFound, header: map[string]string{"Location": elsewhere.URL}})
	if se := refusal(t, SendMessage(context.Background(), webhook(f.url), Message{Lines: []string{"x"}})); se.Reason != ReasonURL {
		t.Errorf("a webhook that has moved: reason %s, want %s", se.Reason, ReasonURL)
	}
	if se := refusal(t, SendMessage(context.Background(), telegram(), Message{Lines: []string{"x"}})); se.Reason != ReasonNetwork {
		t.Errorf("a redirect in Telegram's place: reason %s, want %s", se.Reason, ReasonNetwork)
	}
	if followed {
		t.Fatal("the redirect was followed")
	}
}

func TestTheBotOfAToken(t *testing.T) {
	f := newFakeService(t, answer{body: `{"ok":true,"result":{"id":1234567890,"is_bot":true,"first_name":"Alpha","username":"alpha_alerts_bot"}}`})
	name, err := TelegramBot(context.Background(), canaryToken)
	if err != nil || name != "alpha_alerts_bot" {
		t.Fatalf("got %q, %v; want the bot's username", name, err)
	}
	if f.got[0].path != "/bot"+canaryToken+"/getMe" {
		t.Fatalf("asked %s, want getMe", f.got[0].path)
	}
	newFakeService(t, answer{status: 401, body: `{"ok":false,"error_code":401,"description":"Unauthorized"}`})
	if _, err := TelegramBot(context.Background(), canaryToken); refusal(t, err).Reason != ReasonToken {
		t.Fatalf("a wrong token: %v, want %s", err, ReasonToken)
	}
}

// The chats the bot was written to from, the last one first. A bot just added
// to a group sees no message there, only that it was added; one that was
// removed again, or blocked, has no chat left.
func TestTheChatsABotWasWrittenToFrom(t *testing.T) {
	f := newFakeService(t, answer{body: `{"ok":true,"result":[
		{"update_id":1,"message":{"message_id":1,"text":"canary words","chat":{"id":111,"type":"private","first_name":"Kim","last_name":"Lee"}}},
		{"update_id":2,"my_chat_member":{"chat":{"id":-222,"type":"group","title":"Old group"},"new_chat_member":{"status":"member"}}},
		{"update_id":3,"channel_post":{"message_id":9,"text":"canary words","chat":{"id":-100333,"type":"channel","title":"Servers\u0007 channel"}}},
		{"update_id":4,"my_chat_member":{"chat":{"id":-444,"type":"supergroup","title":"Home"},"new_chat_member":{"status":"administrator"}}},
		{"update_id":5,"my_chat_member":{"chat":{"id":-222,"type":"group","title":"Old group"},"new_chat_member":{"status":"kicked"}}},
		{"update_id":6,"message":{"message_id":2,"text":"canary words","chat":{"id":111,"type":"private","first_name":"Kim","last_name":"Lee"}}},
		{"update_id":7,"message":{"message_id":3,"chat":{"id":555,"type":"private","username":"no_name"}}},
		{"update_id":8,"callback_query":{"id":"1"}}]}`})
	chats, err := TelegramChats(context.Background(), canaryToken)
	if err != nil {
		t.Fatal(err)
	}
	want := []Chat{
		{ID: "555", Title: "no_name", Type: "private"},
		{ID: "111", Title: "Kim Lee", Type: "private"},
		{ID: "-444", Title: "Home", Type: "supergroup"},
		{ID: "-100333", Title: "Servers channel", Type: "channel"},
	}
	if !reflect.DeepEqual(chats, want) {
		t.Fatalf("got  %+v\nwant %+v", chats, want)
	}
	if f.got[0].path != "/bot"+canaryToken+"/getUpdates" {
		t.Fatalf("asked %s, want getUpdates", f.got[0].path)
	}
	// Either would change what another program that reads this bot gets.
	for _, param := range []string{"offset", "allowed_updates"} {
		if _, ok := f.got[0].body[param]; ok || strings.Contains(f.got[0].query, param) {
			t.Errorf("getUpdates was sent %s: %v", param, f.got[0].body)
		}
	}

	newFakeService(t, answer{body: `{"ok":true,"result":[]}`})
	if chats, err := TelegramChats(context.Background(), canaryToken); err != nil || chats == nil || len(chats) != 0 {
		t.Fatalf("nobody has written yet: %v, %v; want an empty list, not null", chats, err)
	}
}

func TestABotAnotherProgramReadsIsBusy(t *testing.T) {
	newFakeService(t, answer{status: 409, body: `{"ok":false,"error_code":409,"description":"Conflict: can't use getUpdates method while webhook is active; use deleteWebhook to delete the webhook first"}`})
	if _, err := TelegramChats(context.Background(), canaryToken); refusal(t, err).Reason != ReasonBusy {
		t.Fatalf("got %v, want %s", err, ReasonBusy)
	}
}

func TestADiscordMessage(t *testing.T) {
	f := newFakeService(t, answer{body: `{"id":"1"}`})
	c := discord()
	c.URL += "?thread_id=77"
	m := Message{Lines: []string{"`@everyone` stopped", "second"}, Link: "https://192.0.2.10:3628/x?a=1&b=2", LinkText: "Open"}
	if err := SendMessage(context.Background(), c, m); err != nil {
		t.Fatal(err)
	}
	// wait: without it Discord answers before it knows whether the message
	// is kept, and never says that it is not.
	if f.got[0].path != "/api/webhooks/42/canary-path" || f.got[0].query != "thread_id=77&wait=true" {
		t.Fatalf("asked %s?%s, want the webhook with wait", f.got[0].path, f.got[0].query)
	}
	want := map[string]any{
		"content":          "`@everyone` stopped\nsecond\nOpen: https://192.0.2.10:3628/x?a=1&b=2",
		"flags":            float64(4), // no preview
		"allowed_mentions": map[string]any{"parse": []any{}},
	}
	if !reflect.DeepEqual(f.got[0].body, want) {
		t.Fatalf("sent %v\nwant %v", f.got[0].body, want)
	}
	m.Silent = true
	if err := SendMessage(context.Background(), c, m); err != nil {
		t.Fatal(err)
	}
	if got := f.got[1].body["flags"]; got != float64(4|4096) {
		t.Fatalf("a silent one has flags %v, want no preview and no notification", got)
	}
}

func TestAWebhookMessage(t *testing.T) {
	f := newFakeService(t, answer{status: http.StatusNoContent})
	m := Message{Lines: []string{"`web` stopped", "second"}, Link: "https://192.0.2.10:3628/x", LinkText: "Open"}
	if err := SendMessage(context.Background(), webhook(f.url), m); err != nil {
		t.Fatal(err)
	}
	if f.got[0].path != "/canary-path" || f.got[0].query != "key=canary-key" {
		t.Fatalf("asked %s?%s, want the address as given", f.got[0].path, f.got[0].query)
	}
	b := f.got[0].body
	if at, _ := b["timestamp"].(string); at == "" {
		t.Fatalf("sent %v, want a timestamp", b)
	}
	delete(b, "timestamp")
	want := map[string]any{
		"text":     "`web` stopped\nsecond\nOpen: https://192.0.2.10:3628/x",
		"title":    "SFPanel",
		"message":  "`web` stopped\nsecond",
		"severity": "warning", "source": "SFPanel",
		"link": "https://192.0.2.10:3628/x", "silent": false,
	}
	if !reflect.DeepEqual(b, want) {
		t.Fatalf("sent %v\nwant %v", b, want)
	}
	if err := SendMessage(context.Background(), webhook(f.url), Message{Lines: []string{"over"}, Silent: true}); err != nil {
		t.Fatal(err)
	}
	if b := f.got[1].body; b["severity"] != "info" || b["silent"] != true || b["text"] != "over" || b["link"] != nil {
		t.Fatalf("a silent one was sent as %v", b)
	}
}

func TestWhyAWebhookDidNotTakeAMessage(t *testing.T) {
	for _, tc := range []struct {
		status     int
		header     map[string]string
		body       string
		reason     string
		retryAfter time.Duration
	}{
		{404, nil, `{"message":"Unknown Webhook","code":10015}`, ReasonURL, 0},
		{401, nil, `{"message":"Invalid Webhook Token","code":50027}`, ReasonURL, 0},
		{410, nil, `gone`, ReasonURL, 0},
		{400, nil, `{"message":"Webhooks posted to forum channels must have a thread_name or thread_id","code":220001}`, ReasonURL, 0},
		{429, map[string]string{"Retry-After": "3"}, `{"message":"You are being rate limited.","retry_after":2.4,"global":false}`, ReasonRate, 3 * time.Second},
		{429, nil, ``, ReasonRate, 0},
		{429, map[string]string{"Retry-After": "1e300"}, ``, ReasonRate, time.Hour},
		{429, map[string]string{"Retry-After": "NaN"}, ``, ReasonRate, 0},
		{429, map[string]string{"Retry-After": "Fri, 25 Dec 2026 12:00:00 GMT"}, ``, ReasonRate, 0},
		{500, nil, `oops`, ReasonNetwork, 0},
	} {
		for name, conn := range map[string]func(*fakeService) notify.Connection{
			"discord": func(*fakeService) notify.Connection { return discord() },
			"webhook": func(f *fakeService) notify.Connection { return webhook(f.url) },
		} {
			f := newFakeService(t, answer{status: tc.status, header: tc.header, body: tc.body})
			se := refusal(t, SendMessage(context.Background(), conn(f), Message{Lines: []string{"x"}}))
			if se.Reason != tc.reason || se.RetryAfter != tc.retryAfter {
				t.Errorf("%s answering %d: %+v, want reason %s, retry after %v", name, tc.status, *se, tc.reason, tc.retryAfter)
			}
		}
	}
}

// A message that is too long is refused whole, every time it is tried again.
func TestAMessageFitsWhatTheServiceTakes(t *testing.T) {
	line := "`" + strings.Repeat("이름", 100) + "` stopped" // 211 characters
	m := Message{Link: "https://192.0.2.10:3628/x", LinkText: "Open"}
	for range 40 {
		m.Lines = append(m.Lines, line)
	}
	for name, tc := range map[string]struct {
		conn notify.Connection
		max  int
		text string
	}{
		"discord":  {discord(), 2000, "content"},
		"telegram": {telegram(), 4096, "text"},
	} {
		f := newFakeService(t, answer{body: taken})
		if err := SendMessage(context.Background(), tc.conn, m); err != nil {
			t.Fatal(err)
		}
		text, _ := f.got[0].body[tc.text].(string)
		text = strings.NewReplacer("<code>", "`", "</code>", "`").Replace(text)
		if n := len([]rune(text)); n > tc.max || n < tc.max-300 {
			t.Errorf("%s was sent %d characters, want as many whole lines as fit in %d", name, n, tc.max)
		}
		if name == "discord" && !strings.HasSuffix(text, "\nOpen: https://192.0.2.10:3628/x") {
			t.Errorf("discord was sent a message without its link: …%s", text[len(text)-80:])
		}
		for _, l := range strings.Split(strings.TrimSuffix(text, "\nOpen: https://192.0.2.10:3628/x"), "\n") {
			if l != line && l != "…" {
				t.Errorf("%s was sent half a line: %s", name, l)
			}
		}
	}

	f := newFakeService(t, answer{body: taken})
	if err := SendMessage(context.Background(), telegram(), Message{Lines: []string{strings.Repeat("😀", 5000)}}); err != nil {
		t.Fatal(err)
	}
	if text, _ := f.got[0].body["text"].(string); len([]rune(text)) > 2048 || len([]rune(text)) < 2000 {
		t.Errorf("one line that is too long by itself: %d characters, want it cut (an emoji counts as two)", len([]rune(text)))
	}

	f = newFakeService(t, answer{body: taken})
	if err := SendMessage(context.Background(), discord(), Message{Lines: []string{"hello"}, Link: "https://192.0.2.10/" + strings.Repeat("x", 3000), LinkText: "Open"}); err != nil {
		t.Fatal(err)
	}
	if text := f.got[0].body["content"]; text != "hello" {
		t.Errorf("a link longer than a message can be was sent as %.60v…, want the message without it", text)
	}
}
