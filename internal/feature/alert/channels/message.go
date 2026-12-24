package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/svrforum/SFPanel/internal/notify"
)

// The panel's own alerts (notify.Connection), sent over the three services the
// rules' channels use as well. Those keep their senders (SendTelegram and the
// others), which know a title and a severity and say only that a send failed.

// Where Telegram and Discord are reached. Tests put a server of their own
// there.
var (
	TelegramURL = "https://api.telegram.org"
	DiscordURL  = "https://discord.com"
)

// Message is one alert message.
type Message struct {
	// Lines are plain text; each is shown as one line whatever is in it. What
	// stands between two ` is a name: it is set as code, in which an address
	// is no link. Whoever writes a line takes the ` out of the name.
	Lines []string
	// Link is the page the message opens, and LinkText the button's word.
	Link     string
	LinkText string
	Silent   bool
}

// Why a message, or a question to a bot, was not taken: SendError.Reason,
// which the web words.
const (
	ReasonToken   = "token"   // no bot has this token, or not any more
	ReasonChat    = "chat"    // the bot knows no such chat
	ReasonBlocked = "blocked" // it knows the chat, and may not write there
	ReasonBusy    = "busy"    // another program reads what the bot is sent
	ReasonURL     = "url"     // nobody takes messages at the webhook's address
	ReasonRate    = "rate"    // too many messages
	ReasonNetwork = "network" // no answer, or none that is the service's
	ReasonOther   = "other"
)

// SendError is why a service did not take what it was sent. It never has the
// address in it, which has the secret: the token, or the webhook's own.
type SendError struct {
	Reason     string
	RetryAfter time.Duration // with ReasonRate, how long to wait, if the service says
	MovedTo    string        // with ReasonChat, the ID the chat has now
}

func (e *SendError) Error() string { return "the service did not take the alert: " + e.Reason }

// tooMany is ReasonRate with the wait the service asks for, but an hour at
// most: whatever it says, the alerts are not to stop for days.
func tooMany(seconds float64) *SendError {
	e := &SendError{Reason: ReasonRate}
	if seconds > 0 {
		e.RetryAfter = time.Duration(min(seconds, 3600) * float64(time.Second))
	}
	return e
}

// sendLimit is how long one call to a service may take.
const sendLimit = 10 * time.Second

// sendClient follows no redirect: a POST comes back as a GET, whose answer
// says nothing of the message, and Telegram's address, token and all, would go
// on as the Referer.
var sendClient = &http.Client{
	Timeout:       sendLimit,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// maxAnswer is more than the hundred updates getUpdates answers with come to.
const maxAnswer = 8 << 20

// post sends body to address as JSON. Without an answer it is ReasonNetwork
// alone: net/http has the address in its errors.
func post(ctx context.Context, address string, body any) (status int, header http.Header, answer []byte, err error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, nil, &SendError{Reason: ReasonOther}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, nil, &SendError{Reason: ReasonURL}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := sendClient.Do(req)
	if err != nil {
		return 0, nil, nil, &SendError{Reason: ReasonNetwork}
	}
	defer resp.Body.Close()
	answer, err = io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return 0, nil, nil, &SendError{Reason: ReasonNetwork}
	}
	return resp.StatusCode, resp.Header, answer, nil
}

// SendMessage sends m over c. The error is a *SendError.
func SendMessage(ctx context.Context, c notify.Connection, m Message) error {
	switch c.Kind {
	case notify.ViaTelegram:
		return sendTelegram(ctx, c, m)
	case notify.ViaDiscord:
		return sendDiscord(ctx, c, m)
	case notify.ViaWebhook:
		return sendWebhook(ctx, c, m)
	}
	return &SendError{Reason: ReasonOther}
}

// ---- Telegram ----

var (
	// A token goes into the path of the request.
	telegramToken = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{1,128}$`)
	telegramChat  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{1,64})$`)
)

// telegramMax is how long a message may be, in the characters it is read as.
const telegramMax = 4096

type telegramMessage struct {
	ChatID              string               `json:"chat_id"`
	Text                string               `json:"text"`
	ParseMode           string               `json:"parse_mode"`
	DisableNotification bool                 `json:"disable_notification,omitempty"`
	LinkPreview         telegramPreview      `json:"link_preview_options"`
	ReplyMarkup         *telegramReplyMarkup `json:"reply_markup,omitempty"`
}

// telegramPreview is off for every message: for an address in the text,
// Telegram's servers would come to the panel to make one.
type telegramPreview struct {
	IsDisabled bool `json:"is_disabled"`
}

type telegramReplyMarkup struct {
	InlineKeyboard [][]telegramButton `json:"inline_keyboard"`
}

type telegramButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

func sendTelegram(ctx context.Context, c notify.Connection, m Message) error {
	if !telegramChat.MatchString(c.ChatID) {
		return &SendError{Reason: ReasonChat}
	}
	send := func(button bool) error {
		lines := m.text(telegramMax, !button)
		for i, l := range lines {
			lines[i] = telegramHTML(l)
		}
		msg := telegramMessage{
			ChatID: c.ChatID, Text: strings.Join(lines, "\n"), ParseMode: "HTML",
			DisableNotification: m.Silent, LinkPreview: telegramPreview{IsDisabled: true},
		}
		if button {
			msg.ReplyMarkup = &telegramReplyMarkup{InlineKeyboard: [][]telegramButton{{{Text: m.LinkText, URL: m.Link}}}}
		}
		return telegramCall(ctx, c.BotToken, "sendMessage", msg, nil)
	}
	button := m.Link != ""
	err := send(button)
	// Telegram takes only some addresses in a button, and says so in words of
	// its own. Whatever it did not like that is not the chat's doing, the
	// message goes once more with the address to read.
	if se, ok := err.(*SendError); ok && button && se.Reason == ReasonOther {
		return send(false)
	}
	return err
}

// telegramHTML is a line in Telegram's HTML: escaped, its names as code.
func telegramHTML(line string) string {
	parts := strings.Split(line, "`")
	var b strings.Builder
	for i, p := range parts {
		p = html.EscapeString(p)
		switch {
		case i%2 == 0:
			b.WriteString(p)
		case i == len(parts)-1: // nothing closes it
			b.WriteString("`" + p)
		default:
			b.WriteString("<code>" + p + "</code>")
		}
	}
	return b.String()
}

type telegramAnswer struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
	Parameters  struct {
		RetryAfter      float64 `json:"retry_after"`
		MigrateToChatID int64   `json:"migrate_to_chat_id"`
	} `json:"parameters"`
}

// telegramCall calls one method of the bot API and reads its result into
// result, unless that is nil. The error is a *SendError.
func telegramCall(ctx context.Context, token, method string, params, result any) error {
	if !telegramToken.MatchString(token) {
		return &SendError{Reason: ReasonToken}
	}
	status, _, raw, err := post(ctx, TelegramURL+"/bot"+token+"/"+method, params)
	if err != nil {
		return err
	}
	var ans telegramAnswer
	if json.Unmarshal(raw, &ans) != nil {
		return &SendError{Reason: ReasonNetwork} // somebody else's answer
	}
	if !ans.OK {
		return telegramRefusal(status, ans)
	}
	if result != nil && json.Unmarshal(ans.Result, result) != nil {
		return &SendError{Reason: ReasonNetwork}
	}
	return nil
}

// telegramRefusal reads why Telegram refused: by the status, and where that is
// 400, whatever was wrong, by the words of the description.
func telegramRefusal(status int, ans telegramAnswer) error {
	said := strings.ToLower(ans.Description)
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(said, w) })
	}
	switch {
	case ans.Parameters.MigrateToChatID != 0:
		return &SendError{Reason: ReasonChat, MovedTo: strconv.FormatInt(ans.Parameters.MigrateToChatID, 10)}
	case status == http.StatusUnauthorized, status == http.StatusNotFound:
		return &SendError{Reason: ReasonToken}
	case status == http.StatusForbidden:
		return &SendError{Reason: ReasonBlocked}
	case status == http.StatusConflict:
		return &SendError{Reason: ReasonBusy}
	case status == http.StatusTooManyRequests:
		return tooMany(ans.Parameters.RetryAfter)
	case status >= 500:
		return &SendError{Reason: ReasonNetwork}
	case has("button"):
		// Before the words below: it quotes the button's address, and a
		// host's name can have any of them in it.
		return &SendError{Reason: ReasonOther}
	case has("chat not found", "chat_id", "peer_id_invalid", "user not found"):
		return &SendError{Reason: ReasonChat}
	case has("rights", "write_forbidden"):
		return &SendError{Reason: ReasonBlocked}
	}
	return &SendError{Reason: ReasonOther}
}

// TelegramBot is the username, without the @, of the bot token belongs to. The
// error is a *SendError.
func TelegramBot(ctx context.Context, token string) (name string, err error) {
	var bot struct {
		Username string `json:"username"`
	}
	if err := telegramCall(ctx, token, "getMe", struct{}{}, &bot); err != nil {
		return "", err
	}
	return bot.Username, nil
}

// Chat is a chat a bot was written to from, or was added to.
type Chat struct {
	ID    string `json:"id"`
	Title string `json:"title"` // a person's name for a private one
	Type  string `json:"type"`  // private group supergroup channel
}

type telegramUpdate struct {
	Message     *telegramPost `json:"message"`
	ChannelPost *telegramPost `json:"channel_post"`
	// MyChatMember is the bot itself being added, blocked or removed.
	MyChatMember *struct {
		Chat telegramChatInfo `json:"chat"`
		New  struct {
			Status string `json:"status"`
		} `json:"new_chat_member"`
	} `json:"my_chat_member"`
}

// telegramPost has no field for what was written: it is dropped unread.
type telegramPost struct {
	Chat telegramChatInfo `json:"chat"`
}

type telegramChatInfo struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// maxTitle is how much of a chat's title is kept.
const maxTitle = 128

func (c telegramChatInfo) chat() Chat {
	title := c.Title
	if title == "" {
		title = c.FirstName + " " + c.LastName
	}
	if strings.TrimSpace(title) == "" {
		title = c.Username
	}
	return Chat{ID: strconv.FormatInt(c.ID, 10), Title: Title(title), Type: c.Type}
}

// Title is a chat's title as it is shown: one line, and no longer than one.
func Title(s string) string {
	return cut(strings.Join(strings.Fields(oneLine(s)), " "), maxTitle)
}

// TelegramChats lists the chats of token's bot that Telegram still has word
// from, which it keeps for a day, the last one first; never nil. The error is
// a *SendError, ReasonBusy when another program has the bot's messages
// delivered to it. The question confirms nothing (no offset) and changes no
// setting (no allowed_updates), so a program that reads this bot too loses
// nothing by it.
func TelegramChats(ctx context.Context, token string) ([]Chat, error) {
	var updates []telegramUpdate
	if err := telegramCall(ctx, token, "getUpdates", struct{}{}, &updates); err != nil {
		return nil, err
	}
	chats := []Chat{}
	seen := map[int64]bool{}
	for _, u := range slices.Backward(updates) {
		var c telegramChatInfo
		here := true
		switch {
		case u.Message != nil:
			c = u.Message.Chat
		case u.ChannelPost != nil:
			c = u.ChannelPost.Chat
		case u.MyChatMember != nil:
			c = u.MyChatMember.Chat
			here = u.MyChatMember.New.Status != "left" && u.MyChatMember.New.Status != "kicked"
		default:
			continue
		}
		// The last word on a chat is the one that counts: the bot may have
		// been removed after somebody wrote there.
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		if here {
			chats = append(chats, c.chat())
		}
	}
	return chats, nil
}

// ---- Discord, and any other webhook ----

// discordMax is how long a message may be.
const discordMax = 2000

// Discord's message flags.
const (
	discordNoPreview      = 1 << 2
	discordNoNotification = 1 << 12
)

func sendDiscord(ctx context.Context, c notify.Connection, m Message) error {
	address := strings.TrimSpace(c.URL)
	u, err := url.Parse(address)
	if err != nil || !IsDiscordWebhook(address) {
		return &SendError{Reason: ReasonURL}
	}
	// Without wait Discord answers before it has kept the message, and does
	// not say when it could not.
	q := u.Query()
	q.Set("wait", "true")
	body := map[string]any{
		"content": strings.Join(m.text(discordMax, true), "\n"),
		"flags":   discordNoPreview,
		// A name must not call anybody, @everyone least of all.
		"allowed_mentions": map[string]any{"parse": []string{}},
	}
	if m.Silent {
		body["flags"] = discordNoPreview | discordNoNotification
	}
	return webhookAnswer(post(ctx, DiscordURL+u.EscapedPath()+"?"+q.Encode(), body))
}

// webhookMessage is what a webhook of the operator's own gets: the fields a
// rule's channel sends it (WebhookPayload), so that one receiver reads both,
// and the link and the silence apart.
type webhookMessage struct {
	WebhookPayload
	Link   string `json:"link,omitempty"`
	Silent bool   `json:"silent"`
}

func sendWebhook(ctx context.Context, c notify.Connection, m Message) error {
	address := strings.TrimSpace(c.URL)
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return &SendError{Reason: ReasonURL}
	}
	severity := "warning"
	if m.Silent {
		severity = "info"
	}
	return webhookAnswer(post(ctx, address, webhookMessage{
		WebhookPayload: WebhookPayload{
			Text:      strings.Join(m.text(telegramMax, true), "\n"),
			Title:     "SFPanel",
			Message:   strings.Join(m.text(telegramMax, false), "\n"),
			Severity:  severity,
			Source:    "SFPanel",
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		},
		Link: m.Link, Silent: m.Silent,
	}))
}

// webhookAnswer reads the answer to a webhook's post. Whatever is wrong with a
// request that Discord, or the operator's receiver, turns down is wrong with
// the address: there is nothing else to change.
func webhookAnswer(status int, header http.Header, _ []byte, err error) error {
	switch {
	case err != nil:
		return err
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusTooManyRequests:
		seconds, _ := strconv.ParseFloat(header.Get("Retry-After"), 64)
		return tooMany(seconds)
	case status >= 500:
		return &SendError{Reason: ReasonNetwork}
	}
	return &SendError{Reason: ReasonURL}
}

// ---- Text ----

// text is m's lines, with the link as the last one if it is asked for, in at
// most limit characters: a message that is too long is refused whole, every
// time it is tried again. Lines that do not fit are left out whole, with an
// ellipsis in their place; the link only when it would take half the room.
func (m Message) text(limit int, link bool) []string {
	var last []string
	if line := m.LinkText + ": " + m.Link; link && m.Link != "" && length(line) <= limit/2 {
		last = []string{line}
		limit -= length(line) + 1
	}
	const more = "…"
	var out []string
	used := 0
	for i, l := range m.Lines {
		l = oneLine(l)
		room := limit - used
		if i < len(m.Lines)-1 {
			room -= length(more) + 1 // for the ones after it
		}
		if length(l) > room {
			if i == 0 {
				out = append(out, cut(l, room-length(more))+more)
			} else {
				out = append(out, more)
			}
			break
		}
		out = append(out, l)
		used += length(l) + 1
	}
	return append(out, last...)
}

// oneLine is s with a space for everything that would start another line, or
// is no character to be seen.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

// length is how long the services count s: in UTF-16, an emoji as two.
func length(s string) int {
	n := 0
	for _, r := range s {
		n += max(1, utf16.RuneLen(r))
	}
	return n
}

// cut is the beginning of s, at most limit long.
func cut(s string, limit int) string {
	n := 0
	for i, r := range s {
		if n += max(1, utf16.RuneLen(r)); n > limit {
			return s[:i]
		}
	}
	return s
}
