package notify

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
)

// The services alerts go through, as Connection.Kind.
const (
	ViaTelegram = "telegram"
	ViaDiscord  = "discord"
	ViaWebhook  = "webhook"
)

// Connection is where the panel's alerts go: one for a cluster, in the
// managers' replicated state (cluster.Manager), or one for a panel on its own,
// in its database (LoadLocal). BotToken, or URL for the other two services, is
// a secret: whoever has it writes in the operator's chat. It goes into its
// store and to the service, and nowhere else.
type Connection struct {
	// ID is another one for every place the alerts go to: what was sent is
	// kept under it (State), and another chat has been told nothing.
	ID        string `json:"id,omitempty"`
	Kind      string `json:"kind,omitempty"`
	BotToken  string `json:"bot_token,omitempty"`
	BotName   string `json:"bot_name,omitempty"` // its username, without the @
	ChatID    string `json:"chat_id,omitempty"`
	ChatTitle string `json:"chat_title,omitempty"`
	URL       string `json:"url,omitempty"`
	// BaseURL is the panel's address in the links, http(s)://host[:port];
	// empty, a message has none.
	BaseURL string `json:"base_url,omitempty"`
	Lang    string `json:"lang,omitempty"` // of the messages: ko or en
	// Off are the kinds that are not sent. The others are, so that one a
	// later version brings starts switched on.
	Off []string `json:"off,omitempty"`
	// DoneAfterMin is how long a session must have worked for its end to be
	// told, in minutes.
	DoneAfterMin int `json:"done_after_min,omitempty"`
	// FirstAt is when alerts were first connected here, to whatever it was.
	// What was wrong before then is old and is not sent; what went wrong while
	// a later connection was cut or failing is news. So it outlives the
	// connection (CutLocal).
	FirstAt   time.Time `json:"first_at,omitzero"`
	CreatedAt time.Time `json:"created_at,omitzero"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
	UpdatedBy string    `json:"updated_by,omitempty"`
}

// Secret is what may not be shown of c: the bot's token, or the webhook's
// address.
func (c Connection) Secret() string {
	if c.Kind == ViaTelegram {
		return c.BotToken
	}
	return c.URL
}

// String and LogValue are c for a log line, which must not have its secret.
func (c Connection) String() string { return fmt.Sprintf("%s connection %s", c.Kind, c.ID) }

func (c Connection) LogValue() slog.Value { return slog.StringValue(c.String()) }

// Replacing is c as it is stored in the place of old, which may be what a cut
// connection left.
func (c Connection) Replacing(old Connection) Connection {
	if !old.FirstAt.IsZero() && (c.FirstAt.IsZero() || old.FirstAt.Before(c.FirstAt)) {
		c.FirstAt = old.FirstAt
	}
	return c
}

// Cut is what stays of c once it is disconnected: that there was one, and
// since when. It has no Kind, which is how a store tells it from a connection.
func (c Connection) Cut() Connection { return Connection{FirstAt: c.FirstAt} }

// State is what was sent over a connection. It is kept beside it, so that
// another leader, or a panel that starts again, does not send it a second
// time.
type State struct {
	Connection string `json:"connection,omitempty"` // the ID of the one it is about
	// Keeper is the server that sends and keeps this, by ID: the leader, from
	// its first round on. A leader that is not it does not send: it has only
	// just been elected, or its panel is older than the sending. Empty on a
	// panel on its own.
	Keeper     string    `json:"keeper,omitempty"`
	Sent       []Sent    `json:"sent,omitempty"` // told, and not over
	Over       []Closed  `json:"over,omitempty"` // over for less than 24 hours
	Loud       []Loud    `json:"loud,omitempty"` // the messages with a sound of the last hour
	LastSentAt time.Time `json:"last_sent_at,omitzero"`
	Failure    *Failure  `json:"failure,omitempty"` // nil while messages go out
}

// Sent is one thing the operator was told of.
type Sent struct {
	// Key names it among the things on its server: a problem's kind and
	// subject, or a session's ID and since. Node is not in it.
	Key      string `json:"key"`
	Node     string `json:"node,omitempty"` // the server's ID; none outside a cluster
	NodeName string `json:"node_name,omitempty"`
	Kind     string `json:"kind"`
	Subject  string `json:"subject,omitempty"`
	// Since is when it began and At when it was told, by the clock of the one
	// that sent it. MissingSince is the first answer it was not in.
	Since        time.Time  `json:"since,omitzero"`
	At           time.Time  `json:"at,omitzero"`
	MissingSince *time.Time `json:"missing_since,omitempty"`
	// Again: it had been told to be over earlier that day.
	Again bool `json:"again,omitempty"`
}

// Closed is something that is over. Back within a day it makes no sound, and
// its end is not told again until it has been well for a day.
type Closed struct {
	Key  string    `json:"key"`
	Node string    `json:"node,omitempty"`
	At   time.Time `json:"at"`
	// Untold is what the operator was last told, when that was not its end.
	Untold *Sent `json:"untold,omitempty"`
}

// Loud is a message about problems that made a sound. An hour has only so
// many, and only so many about one server.
type Loud struct {
	At    time.Time `json:"at"`
	Nodes []string  `json:"nodes,omitempty"` // the servers it was about
	// Hushed is not one of them, but when it was said that the hour's others
	// come without a sound.
	Hushed bool `json:"hushed,omitempty"`
}

// Failure is why messages do not go out: a reason of channels.SendError, and
// since when it is that one.
type Failure struct {
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
}

// About reports whether st is of c, and not of the one before it, or of one
// that has been cut.
func (st State) About(c Connection) bool { return c.Kind != "" && st.Connection == c.ID }

// Moved is what st has of the server from, now called to and name: a panel has
// no ID until it is in a cluster, and none again when it has left. The other
// servers' is left out.
func (st State) Moved(from, to, name string) State {
	next := st
	next.Keeper = to // whoever has it now is the one that sends
	next.Sent, next.Over, next.Loud = nil, nil, nil
	for _, s := range st.Sent {
		if s.Node == from {
			s.Node, s.NodeName = to, name
			next.Sent = append(next.Sent, s)
		}
	}
	for _, o := range st.Over {
		if o.Node == from {
			o.Node = to
			next.Over = append(next.Over, o)
		}
	}
	for _, l := range st.Loud {
		if slices.Contains(l.Nodes, from) {
			l.Nodes = []string{to}
			next.Loud = append(next.Loud, l)
		}
	}
	return next
}

// ErrUnreadable is a stored connection that does not decode. The decoder's own
// error can quote the value, and is not passed on.
var ErrUnreadable = errors.New("the stored alert connection does not decode")

// DecodeConnection reads a connection as its store keeps it, or what is left
// of a cut one (no Kind).
func DecodeConnection(stored string) (Connection, error) {
	var c Connection
	if json.Unmarshal([]byte(stored), &c) != nil {
		return Connection{}, ErrUnreadable
	}
	return c, nil
}

// DecodeState reads what was sent over c: nothing, if what is stored is not
// about c. Nor is one that does not decode: the operator is told twice rather
// than not at all.
func DecodeState(stored string, c Connection) State {
	var st State
	if json.Unmarshal([]byte(stored), &st) != nil || !st.About(c) {
		return State{Connection: c.ID}
	}
	return st
}

// A panel on its own keeps its connection in its database: the one row of
// alert_connection, which is the exception to this package having no SQL. Not
// the settings table, every row of which GET /settings answers with. In a
// cluster the row is neither read nor there (cluster.Manager.SeedAlertsFromDB,
// KeepAlertsInDB).

// LoadLocal is this panel's connection and what was sent over it; nil when it
// has none.
func LoadLocal(db *sql.DB) (*Connection, State, error) {
	c, st, err := StoredLocal(db)
	if err != nil || c.Kind == "" {
		return nil, State{}, err
	}
	return &c, st, nil
}

// StoredLocal is the two as they are stored, for a move to another store: a
// connection with no Kind is what a cut one left (Cut), or nothing at all.
func StoredLocal(db *sql.DB) (Connection, State, error) {
	c, state, err := loadRow(db)
	if err != nil {
		return Connection{}, State{}, err
	}
	return c, DecodeState(state, c), nil
}

func loadRow(db *sql.DB) (c Connection, state string, err error) {
	var settings string
	err = db.QueryRow(`SELECT settings, state FROM alert_connection WHERE id = 1`).Scan(&settings, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return Connection{}, "", nil
	}
	if err != nil {
		return Connection{}, "", err
	}
	c, err = DecodeConnection(settings)
	return c, state, err
}

// SaveLocal makes c this panel's connection, new or changed. What was sent
// stays as it is, and counts only while c keeps its ID.
func SaveLocal(db *sql.DB, c Connection) error {
	old, _, err := loadRow(db)
	if err != nil && !errors.Is(err, ErrUnreadable) {
		return err
	}
	settings, err := json.Marshal(c.Replacing(old))
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO alert_connection (id, settings) VALUES (1, ?) ON CONFLICT (id) DO UPDATE SET settings = excluded.settings`, string(settings))
	return err
}

// SaveLocalState replaces what was sent over this panel's connection. Apart
// from the connection, which the operator may be changing at the same time. A
// state of one that has been cut or replaced since is dropped.
func SaveLocalState(db *sql.DB, st State) error {
	c, _, err := loadRow(db)
	if err != nil || !st.About(c) {
		return err
	}
	state, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE alert_connection SET state = ? WHERE id = 1`, string(state))
	return err
}

// CutLocal disconnects this panel. Nothing stays but Cut.
func CutLocal(db *sql.DB) error {
	old, _, err := loadRow(db)
	if err != nil && !errors.Is(err, ErrUnreadable) {
		return err
	}
	settings, err := json.Marshal(old.Cut())
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE alert_connection SET settings = ?, state = '{}' WHERE id = 1`, string(settings))
	return err
}

// DropLocal forgets that this panel was ever connected: the cluster it is in
// has a connection of its own, and an agent has none.
func DropLocal(db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, err := db.Exec(`DELETE FROM alert_connection`)
	return err
}
