package alert

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/middleware"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/feature/alert/channels"
	"github.com/svrforum/SFPanel/internal/notify"
)

// The alert connection (notify.Connection): where the panel sends what it says
// of itself, beside the channels of the rules an operator writes. There is one
// for a cluster and one for a panel on its own, and these are its routes, on
// managers only.
//
// A read is answered from the manager's own copy, so that it works without a
// leader. All the rest is the leader's, which is the one that sends: whether
// the bot is found and the message taken has to be tried from there.
//
// The secret goes in and does not come out. The answers have its last four
// characters (connectedView), and what a service refused is a word of ours
// (channels.SendError), never its error, which has the address in it.

// connectionStore keeps the connection and what was sent over it: the cluster
// manager, or a panelStore.
type connectionStore interface {
	AlertConnection() (*notify.Connection, error)
	PutAlertConnection(c notify.Connection) error
	DeleteAlertConnection() error
	AlertState() (notify.State, error)
	PutAlertState(st notify.State) error
	UpdateAlertState(change func(*notify.State)) error
	// AlertSender is the server that is to send, the leader ("" without one;
	// its id is "" too on a panel on its own), and how many managers there are.
	// Whether it does is in the state (notify.State.Keeper).
	AlertSender() (id, name string, managers int)
}

// panelStore is the connection of a panel that is in no cluster, in its
// database. A panel has one: its lock is what makes UpdateAlertState whole.
type panelStore struct {
	db *sql.DB
	mu sync.Mutex
}

func (s *panelStore) AlertConnection() (*notify.Connection, error) {
	c, _, err := notify.LoadLocal(s.db)
	return c, err
}

func (s *panelStore) PutAlertConnection(c notify.Connection) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return notify.SaveLocal(s.db, c)
}

func (s *panelStore) DeleteAlertConnection() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return notify.CutLocal(s.db)
}

func (s *panelStore) AlertState() (notify.State, error) {
	_, st, err := notify.LoadLocal(s.db)
	return st, err
}

func (s *panelStore) PutAlertState(st notify.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return notify.SaveLocalState(s.db, st)
}

func (s *panelStore) UpdateAlertState(change func(*notify.State)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, st, err := notify.LoadLocal(s.db)
	if err != nil {
		return err
	}
	change(&st)
	return notify.SaveLocalState(s.db, st)
}

func (s *panelStore) AlertSender() (id, name string, managers int) {
	host, _ := os.Hostname()
	return "", host, 1
}

// place is where this server stands: a cluster member whose cluster did not
// start (down), the leader or not, and as the leader whether its state holds
// every committed entry. A panel on its own leads itself.
type place struct{ down, leader, caughtUp bool }

// caughtUpWait bounds the wait for the barrier a new leader's first write
// takes, as the task API's does.
const caughtUpWait = 2 * time.Second

// tryLimit is how long the calls a request makes to a service may take
// together. A follower waits thirty seconds for the leader, and so does the
// page. A variable so tests can shorten it.
var tryLimit = 12 * time.Second

// ConnectionHandler serves the alert connection's routes.
type ConnectionHandler struct {
	// where is who keeps the connection and where this server stands, asked
	// for every request: a manager is activated without a restart.
	where func() (connectionStore, place)
	// toLeader sends a request on to the leader (middleware.ProxyToLeader).
	toLeader func(c echo.Context) (handled bool, err error)
	now      func() time.Time
	// Problems is how many things need the operator now, on every server, for
	// the message a connection is made with. The operator waits for it, so it
	// must not take more than some seconds of tryLimit. Nil, or not known, the
	// message does not mention it.
	Problems func(ctx context.Context) (n int, known bool)
	// mu makes the changes one at a time: each starts from what the one before
	// it left. One that is still trying its message holds the next one up.
	mu sync.Mutex
}

// NewConnectionHandler returns the routes over the cluster manager getMgr
// returns, or over db while that is nil. memberNotRunning tells a panel on its
// own from a cluster member whose cluster did not start, which has no manager
// either: the connection is the cluster's there, and out of reach.
func NewConnectionHandler(db *sql.DB, getMgr func() *cluster.Manager, memberNotRunning func() bool) *ConnectionHandler {
	own := &panelStore{db: db}
	h := &ConnectionHandler{now: time.Now}
	h.where = func() (connectionStore, place) {
		m := getMgr()
		switch {
		case m == nil && memberNotRunning():
			return nil, place{down: true}
		case m == nil:
			return own, place{leader: true, caughtUp: true}
		case !m.IsLeader():
			return m, place{}
		}
		return m, place{leader: true, caughtUp: m.CaughtUpLeader(caughtUpWait)}
	}
	h.toLeader = func(c echo.Context) (bool, error) { return middleware.ProxyToLeader(c, getMgr()) }
	return h
}

// connectionView is what every route but the search for chats answers with:
// these three fields, and the others only while there is a connection.
type connectionView struct {
	Connected bool   `json:"connected"`
	Managers  int    `json:"managers"`
	Sender    string `json:"sender"`
	*connectedView
}

type connectedView struct {
	Kind         string          `json:"kind"`
	Name         string          `json:"name"` // the bot's username
	Chat         string          `json:"chat"` // its title, or its ID
	SecretTail   string          `json:"secret_tail"`
	BaseURL      string          `json:"base_url"`
	Lang         string          `json:"lang"`
	Off          []string        `json:"off"`
	DoneAfterMin int             `json:"done_after_min"`
	UpdatedAt    time.Time       `json:"updated_at"`
	UpdatedBy    string          `json:"updated_by"`
	LastSentAt   *time.Time      `json:"last_sent_at"`
	Failure      *notify.Failure `json:"failure"`
	// Leader is the server that leads and does not send, while Sender is
	// empty: silence would read as nothing being wrong.
	Leader string `json:"leader,omitempty"`
}

// secretTail is the last four characters of a secret, by which an operator
// tells two apart. A short one has none to spare.
func secretTail(secret string) string {
	r := []rune(secret)
	if len(r) < 8 {
		return ""
	}
	return string(r[len(r)-4:])
}

// answer is the connection as it now stands in st.
func (h *ConnectionHandler) answer(c echo.Context, st connectionStore) error {
	conn, err := st.AlertConnection()
	var sent notify.State
	if err == nil {
		sent, err = st.AlertState()
	}
	if err != nil {
		return storeFailed(c, "read", err)
	}
	v := connectionView{}
	id, leader, managers := st.AlertSender()
	v.Sender, v.Managers = leader, managers
	if conn == nil {
		return response.OK(c, v)
	}
	v.Connected = true
	v.connectedView = &connectedView{
		Kind: conn.Kind, Name: conn.BotName, Chat: conn.ChatTitle, SecretTail: secretTail(conn.Secret()),
		BaseURL: conn.BaseURL, Lang: conn.Lang, Off: conn.Off, DoneAfterMin: conn.DoneAfterMin,
		UpdatedAt: conn.UpdatedAt, UpdatedBy: conn.UpdatedBy, Failure: sent.Failure,
	}
	if v.Chat == "" {
		v.Chat = conn.ChatID
	}
	if v.Off == nil {
		v.Off = []string{}
	}
	if id != sent.Keeper {
		v.Sender, v.Leader = "", leader
	}
	if !sent.LastSentAt.IsZero() {
		v.LastSentAt = &sent.LastSentAt
	}
	return response.OK(c, v)
}

// take answers a request that is not this server's to carry out, or returns
// the store it is to be carried out on: a follower sends it to the leader, body
// unread, and a leader that has not caught up with what the last one wrote
// waits. Nothing may be sent before that: a message says the connection works,
// and one that could not be saved does not.
func (h *ConnectionHandler) take(c echo.Context) (st connectionStore, handled bool, err error) {
	st, p := h.where()
	switch {
	case p.down:
		return nil, true, notRunning(c)
	case !p.leader:
		if handled, err := h.toLeader(c); handled {
			return nil, true, err
		}
		// A peer sent it here for the leader, which this server no longer is.
		return nil, true, notLeader(c)
	case !p.caughtUp:
		return nil, true, response.Fail(c, http.StatusServiceUnavailable, response.ErrInternalError, "The cluster leader is catching up: retry in a few seconds")
	}
	return st, false, nil
}

// Get answers GET /alerts/connection.
func (h *ConnectionHandler) Get(c echo.Context) error {
	st, p := h.where()
	if p.down {
		return notRunning(c)
	}
	return h.answer(c, st)
}

// failingAfter is how long the alerts have to have been failing before Home
// says so: a service that is away for some minutes is its own affair.
const failingAfter = time.Hour

// Connected reports whether there is an alert connection, for Home's advice to
// make one. One that cannot be read, or not from here, is no reason to advise.
func (h *ConnectionHandler) Connected() bool {
	st, p := h.where()
	if p.down {
		return true
	}
	conn, err := st.AlertConnection()
	return err != nil || conn != nil
}

// Failing reports since when no alert has gone out, once that is an hour: the
// alerts cannot say it themselves, so Home has to.
func (h *ConnectionHandler) Failing() (since time.Time, ok bool) {
	st, p := h.where()
	if p.down {
		return time.Time{}, false
	}
	sent, err := st.AlertState()
	if err != nil || sent.Failure == nil || h.now().Sub(sent.Failure.Since) < failingAfter {
		return time.Time{}, false
	}
	return sent.Failure.Since, true
}

// connectionBody is PUT /alerts/connection's body.
type connectionBody struct {
	Kind         string   `json:"kind"`
	BotToken     string   `json:"bot_token"`
	ChatID       string   `json:"chat_id"`
	ChatTitle    string   `json:"chat_title"`
	URL          string   `json:"url"`
	BaseURL      string   `json:"base_url"`
	Lang         string   `json:"lang"`
	Off          []string `json:"off"`
	DoneAfterMin int      `json:"done_after_min"`
}

// connection is what the body asks for. What an answer never shows cannot be
// sent back by the page, so a secret or a chat left empty is the one of old,
// the connection there is now, if that goes through the same service.
func (b connectionBody) connection(old *notify.Connection) notify.Connection {
	c := notify.Connection{Kind: b.Kind, Lang: b.Lang, DoneAfterMin: b.DoneAfterMin, Off: b.Off}
	if old == nil || old.Kind != b.Kind {
		old = &notify.Connection{}
	}
	if b.Kind != notify.ViaTelegram {
		if c.URL = strings.TrimSpace(b.URL); c.URL == "" {
			c.URL = old.URL
		}
		return c
	}
	if c.BotToken = strings.TrimSpace(b.BotToken); c.BotToken == "" {
		c.BotToken = old.BotToken
	}
	c.ChatID, c.ChatTitle = strings.TrimSpace(b.ChatID), channels.Title(b.ChatTitle)
	if c.ChatID == "" {
		c.ChatID, c.ChatTitle = old.ChatID, old.ChatTitle
	}
	return c
}

// Put answers PUT /alerts/connection: connects, in the place of the connection
// there may be. The service gets a message first, the way an alert goes, and
// only when it has taken it is anything saved.
func (h *ConnectionHandler) Put(c echo.Context) error {
	st, handled, err := h.take(c)
	if handled {
		return err
	}
	b := connectionBody{Lang: langEnglish, DoneAfterMin: defaultDoneAfterMin}
	if err := c.Bind(&b); err != nil {
		return badBody(c)
	}
	if b.Kind != notify.ViaTelegram && b.Kind != notify.ViaDiscord && b.Kind != notify.ViaWebhook {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "kind must be telegram, discord or webhook")
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	old, err := st.AlertConnection()
	if err != nil && !errors.Is(err, notify.ErrUnreadable) {
		return storeFailed(c, "read", err)
	}
	conn := b.connection(old)
	if handled, err := checkSettings(c, &conn, b.BaseURL); handled {
		return err
	}

	ctx, cancel := tryContext(c)
	defer cancel()
	if conn.Kind == notify.ViaTelegram {
		if conn.BotName, err = channels.TelegramBot(ctx, conn.BotToken); err != nil {
			return notTaken(c, conn, err)
		}
	}
	asked := conn // its chat may turn out to have moved
	if err := h.try(ctx, &conn); err != nil {
		return notTaken(c, conn, err)
	}

	now := h.now().UTC()
	conn.ID, conn.FirstAt, conn.CreatedAt = newConnectionID(), now, now
	if old != nil && (sameChat(*old, asked) || sameChat(*old, conn)) {
		conn.ID, conn.CreatedAt = old.ID, old.CreatedAt
	}
	conn.UpdatedAt, conn.UpdatedBy = now, operator(c)
	if err := st.PutAlertConnection(conn); err != nil {
		return storeFailed(c, "saved", err)
	}
	h.wentOut(st, now)
	return h.answer(c, st)
}

// connectionChange is PATCH /alerts/connection's body: what is left out stays.
type connectionChange struct {
	BaseURL      *string   `json:"base_url"`
	Lang         *string   `json:"lang"`
	Off          *[]string `json:"off"`
	DoneAfterMin *int      `json:"done_after_min"`
}

// Patch answers PATCH /alerts/connection: what is sent, and in what words, but
// not where to. Nothing is tried.
func (h *ConnectionHandler) Patch(c echo.Context) error {
	st, handled, err := h.take(c)
	if handled {
		return err
	}
	var b connectionChange
	if err := c.Bind(&b); err != nil {
		return badBody(c)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	conn, err := st.AlertConnection()
	if err != nil {
		return storeFailed(c, "read", err)
	}
	if conn == nil {
		return notConnected(c)
	}
	base := conn.BaseURL
	if b.BaseURL != nil {
		base = *b.BaseURL
	}
	if b.Lang != nil {
		conn.Lang = *b.Lang
	}
	if b.Off != nil {
		conn.Off = *b.Off
	}
	if b.DoneAfterMin != nil {
		conn.DoneAfterMin = *b.DoneAfterMin
	}
	if handled, err := checkSettings(c, conn, base); handled {
		return err
	}
	conn.UpdatedAt, conn.UpdatedBy = h.now().UTC(), operator(c)
	if err := st.PutAlertConnection(*conn); err != nil {
		return storeFailed(c, "saved", err)
	}
	return h.answer(c, st)
}

// Delete answers DELETE /alerts/connection: cuts it, also when there is none.
func (h *ConnectionHandler) Delete(c echo.Context) error {
	st, handled, err := h.take(c)
	if handled {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := st.DeleteAlertConnection(); err != nil {
		return storeFailed(c, "removed", err)
	}
	return h.answer(c, st)
}

// Test answers POST /alerts/connection/test: sends a message over the
// connection there is. One that is refused is the answer's to say and changes
// nothing: what the state calls a failure is an alert that did not go out.
func (h *ConnectionHandler) Test(c echo.Context) error {
	st, handled, err := h.take(c)
	if handled {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	conn, err := st.AlertConnection()
	if err != nil {
		return storeFailed(c, "read", err)
	}
	if conn == nil {
		return notConnected(c)
	}
	ctx, cancel := tryContext(c)
	defer cancel()
	chat := conn.ChatID
	if err := h.try(ctx, conn); err != nil {
		return notTaken(c, *conn, err)
	}
	if conn.ChatID != chat {
		if err := st.PutAlertConnection(*conn); err != nil {
			logger().Warn("the alert chat's new ID was not saved", "error", err)
		}
	}
	h.wentOut(st, h.now().UTC())
	return h.answer(c, st)
}

// FindChats answers POST /alerts/connection/telegram {bot_token}: whose token
// it is and the chats it can write to, {bot, chats}. The token is the stored
// one when it is left empty, for sending to another chat.
func (h *ConnectionHandler) FindChats(c echo.Context) error {
	st, handled, err := h.take(c)
	if handled {
		return err
	}
	var b struct {
		BotToken string `json:"bot_token"`
	}
	if err := c.Bind(&b); err != nil {
		return badBody(c)
	}
	bot := notify.Connection{Kind: notify.ViaTelegram, BotToken: strings.TrimSpace(b.BotToken)}
	if bot.BotToken == "" {
		old, err := st.AlertConnection()
		if err != nil && !errors.Is(err, notify.ErrUnreadable) {
			return storeFailed(c, "read", err)
		}
		if old != nil {
			bot.BotToken = old.BotToken // empty, if that goes through another service
		}
	}
	ctx, cancel := tryContext(c)
	defer cancel()
	if bot.BotName, err = channels.TelegramBot(ctx, bot.BotToken); err != nil {
		return notTaken(c, bot, err)
	}
	chats, err := channels.TelegramChats(ctx, bot.BotToken)
	if err != nil {
		return notTaken(c, bot, err)
	}
	return response.OK(c, struct {
		Bot   string          `json:"bot"`
		Chats []channels.Chat `json:"chats"`
	}{bot.BotName, chats})
}

// tryContext is for the calls a request makes to a service. They go on when the
// page is left: a message that was taken is saved, and told of as sent.
func tryContext(c echo.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(c.Request().Context()), tryLimit)
}

// The words of the message a connection is tried with.
var tryWords = map[string]struct {
	hello, open string
	problems    func(n int) string
}{
	langKorean: {"SFPanel 시험 메시지예요.", "열기", func(n int) string {
		if n == 0 {
			return "지금 확인할 것은 없어요."
		}
		return fmt.Sprintf("지금 확인할 것이 %d개 있어요.", n)
	}},
	langEnglish: {"This is a test message from SFPanel.", "Open", func(n int) string {
		switch n {
		case 0:
			return "Nothing needs your attention now."
		case 1:
			return "1 thing needs your attention now."
		}
		return fmt.Sprintf("%d things need your attention now.", n)
	}},
}

// alertsPage is where the message leads: the page the operator is on, to see
// that the button opens it.
const alertsPage = "/settings?tab=alerts"

// try sends the message that shows conn works, the way an alert goes.
func (h *ConnectionHandler) try(ctx context.Context, conn *notify.Connection) error {
	words, ok := tryWords[conn.Lang]
	if !ok { // one that only a later version has
		words = tryWords[langEnglish]
	}
	m := channels.Message{Lines: []string{words.hello}}
	if h.Problems != nil {
		if n, known := h.Problems(ctx); known {
			m.Lines = append(m.Lines, words.problems(n))
		}
	}
	if conn.BaseURL != "" {
		m.Link, m.LinkText = conn.BaseURL+alertsPage, words.open
	}
	return deliver(ctx, conn, m)
}

// deliver sends m over conn. A group that Telegram has made a supergroup of
// takes it only under its new ID, which conn has afterwards: for the caller to
// save.
func deliver(ctx context.Context, conn *notify.Connection, m channels.Message) error {
	err := channels.SendMessage(ctx, *conn, m)
	var se *channels.SendError
	if errors.As(err, &se) && se.MovedTo != "" {
		conn.ChatID = se.MovedTo
		err = channels.SendMessage(ctx, *conn, m)
	}
	return err
}

// wentOut records that a message was taken: whatever kept the others back is
// over.
func (h *ConnectionHandler) wentOut(st connectionStore, at time.Time) {
	id, _, _ := st.AlertSender()
	if err := st.UpdateAlertState(func(s *notify.State) { s.Keeper, s.LastSentAt, s.Failure = id, at, nil }); err != nil {
		logger().Warn("when the last alert message went out was not saved", "error", err)
	}
}

// sameChat reports whether a and b end in the same place, which has been told
// what was sent over the one. A token starts with its bot's ID, so one that
// was made anew is still that bot's.
func sameChat(a, b notify.Connection) bool {
	botA, _, _ := strings.Cut(a.BotToken, ":")
	botB, _, _ := strings.Cut(b.BotToken, ":")
	return a.Kind == b.Kind && a.URL == b.URL && a.ChatID == b.ChatID && botA == botB
}

func newConnectionID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails (Go 1.24)
	return hex.EncodeToString(b)
}

func operator(c echo.Context) string {
	username, _ := c.Get("username").(string)
	return username
}

// ---- What a connection may be set to ----

// The languages a message can be in.
const (
	langKorean  = "ko"
	langEnglish = "en"
)

// doneAfterMin are the choices for how long a session must have worked for its
// end to be told.
var doneAfterMin = []int{2, defaultDoneAfterMin, 30}

const defaultDoneAfterMin = 10

// kindPattern is any kind, known here or not: the page may be of a later
// version than the leader, and what it switched off must stay off.
var kindPattern = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

// checkSettings puts what c is to be set to in order, base as its address, or
// answers the request with what is wrong with it.
func checkSettings(c echo.Context, conn *notify.Connection, base string) (handled bool, err error) {
	address, ok := panelAddress(base)
	if !ok {
		return true, refused(c, reasonLink, nil)
	}
	conn.BaseURL = address
	why := ""
	switch {
	case conn.Lang != langKorean && conn.Lang != langEnglish:
		why = "lang must be ko or en"
	case !slices.Contains(doneAfterMin, conn.DoneAfterMin):
		why = "done_after_min must be 2, 10 or 30"
	case slices.ContainsFunc(conn.Off, func(kind string) bool { return !kindPattern.MatchString(kind) }):
		why = "off must list kinds of alerts"
	}
	if why != "" {
		return true, response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, why)
	}
	off := slices.Clone(conn.Off)
	slices.Sort(off)
	conn.Off = slices.Compact(off)
	return false, nil
}

// hostName is a host that is a name, and no IP address: letters, digits, '-'
// and '_' in parts, of which the last is no number. One that ends in a number
// is an address to a browser, or nothing it opens.
var hostName = regexp.MustCompile(`^([\pL\pM\pN_-]+\.)*[\pL\pM\pN_-]*[\pL\pM_-][\pL\pM\pN_-]*\.?$`)

// panelAddress is s as the start of a link: http(s)://host[:port], and nothing
// that would make the path behind it something else. Empty is no address,
// which is fine: the messages have no link then.
func panelAddress(s string) (string, bool) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "/")
	if s == "" {
		return "", true
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	// url.Parse lets most punctuation be part of a host, so that a ';' typed
	// for the ':' before the port would make a link that leads nowhere.
	if host := u.Hostname(); net.ParseIP(host) == nil && !hostName.MatchString(host) {
		return "", false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", false
		}
	}
	// Whatever else it had is missing here. The case is not: a phone begins
	// what is typed with a capital.
	address := u.Scheme + "://" + u.Host
	if !strings.EqualFold(address, s) || strings.HasSuffix(address, ":") {
		return "", false
	}
	return address, true
}

// ---- Refusals ----

// reasonLink is the one reason that is not a service's (channels.SendError):
// the panel's own address is none.
const reasonLink = "link"

// refusedWords are the reasons that are the operator's to change something
// about, in English for whoever does not word them by the reason.
var refusedWords = map[string]string{
	channels.ReasonToken:   "Telegram knows no bot with this token",
	channels.ReasonChat:    "The bot knows no such chat: write to it there first",
	channels.ReasonBlocked: "The bot may not write in this chat",
	channels.ReasonBusy:    "Another program reads this bot's messages",
	channels.ReasonURL:     "Nobody takes messages at this webhook's address",
	reasonLink:             "The panel's address must be http(s)://host[:port] and nothing more",
}

func refused(c echo.Context, reason string, details map[string]string) error {
	if details == nil {
		details = map[string]string{}
	}
	details["reason"] = reason
	return response.FailWith(c, http.StatusBadRequest, response.ErrAlertConnectionRefused, refusedWords[reason], details)
}

// notTaken answers with why a service did not take what it was sent for conn.
func notTaken(c echo.Context, conn notify.Connection, err error) error {
	var se *channels.SendError
	if !errors.As(err, &se) {
		se = &channels.SendError{Reason: channels.ReasonOther}
	}
	logger().Warn("the alert connection's service did not take a call", "kind", conn.Kind, "reason", se.Reason)
	details := map[string]string{"reason": se.Reason}
	if se.Reason == channels.ReasonBusy {
		details["bot"] = conn.BotName // the page goes on with a chat's ID
	}
	if _, ours := refusedWords[se.Reason]; ours {
		return refused(c, se.Reason, details)
	}
	if se.RetryAfter > 0 {
		details["retry_after"] = strconv.Itoa(int(se.RetryAfter.Round(time.Second) / time.Second))
	}
	return response.FailWith(c, http.StatusBadGateway, response.ErrAlertConnectionUnreachable, "The service could not take the message now: try again in a moment", details)
}

func badBody(c echo.Context) error {
	return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
}

func notConnected(c echo.Context) error {
	return response.Fail(c, http.StatusConflict, response.ErrAlertNotConnected, "No alert connection is set up")
}

func notRunning(c echo.Context) error {
	return response.Fail(c, http.StatusConflict, response.ErrClusterNotRunning,
		"This node is a cluster member but its cluster service did not start. Restart the panel and check its log.")
}

// storeFailed answers that the connection could not be read, saved or removed
// (what): there is another leader since the request came, or its store failed.
func storeFailed(c echo.Context, what string, err error) error {
	if errors.Is(err, cluster.ErrNotLeader) {
		return notLeader(c)
	}
	message := "The alert connection could not be " + what
	logger().Error(message, "error", err)
	return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, message)
}

func notLeader(c echo.Context) error {
	return response.Fail(c, http.StatusServiceUnavailable, response.ErrInternalError, "This node is not the cluster leader: retry in a few seconds")
}
