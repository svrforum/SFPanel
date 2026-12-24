package notify

import (
	"bytes"
	"database/sql"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	sfdb "github.com/svrforum/SFPanel/internal/db"
)

func openPanelDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sfdb.Open(filepath.Join(t.TempDir(), "sfpanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

var noon = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

const canaryToken = "1234567890:canary-token-5f1c"

func testConnection() Connection {
	return Connection{
		ID: "c1", Kind: ViaTelegram, BotToken: canaryToken, BotName: "alpha_alerts_bot", ChatID: "-1001", ChatTitle: "Servers",
		BaseURL: "https://panel.example.com", Lang: "ko", Off: []string{KindShareDown}, DoneAfterMin: 10,
		FirstAt: noon, CreatedAt: noon, UpdatedAt: noon, UpdatedBy: "admin",
	}
}

func testState() State {
	missing := noon.Add(5 * time.Minute)
	return State{
		Connection: "c1",
		Sent: []Sent{{
			Key: "disk_full /data", Kind: KindDiskFull, Subject: "/data", NodeName: "alpha-node",
			Since: noon, At: noon.Add(time.Minute), MissingSince: &missing,
		}},
		Over:       []Closed{{Key: "container_failed web", At: noon.Add(2 * time.Minute)}},
		Loud:       []Loud{{At: noon.Add(time.Minute), Nodes: []string{""}, Hushed: true}},
		LastSentAt: noon.Add(time.Minute),
		Failure:    &Failure{Reason: "blocked", Since: noon.Add(3 * time.Minute)},
	}
}

func load(t *testing.T, db *sql.DB) (*Connection, State) {
	t.Helper()
	c, st, err := LoadLocal(db)
	if err != nil {
		t.Fatalf("LoadLocal: %v", err)
	}
	return c, st
}

func TestAPanelKeepsItsConnectionAndWhatWasSent(t *testing.T) {
	db := openPanelDB(t)
	if c, st := load(t, db); c != nil || !reflect.DeepEqual(st, State{}) {
		t.Fatalf("a panel never connected loads %+v, %+v; want none", c, st)
	}
	if err := SaveLocal(db, testConnection()); err != nil {
		t.Fatal(err)
	}
	if err := SaveLocalState(db, testState()); err != nil {
		t.Fatal(err)
	}
	c, st := load(t, db)
	if want := testConnection(); c == nil || !reflect.DeepEqual(*c, want) {
		t.Fatalf("loaded %+v, want %+v", c, want)
	}
	if want := testState(); !reflect.DeepEqual(st, want) {
		t.Fatalf("loaded %+v, want %+v", st, want)
	}

	// A change of the connection leaves what was sent over it.
	changed := testConnection()
	changed.Lang = "en"
	if err := SaveLocal(db, changed); err != nil {
		t.Fatal(err)
	}
	if c, st = load(t, db); c == nil || c.Lang != "en" || !reflect.DeepEqual(st, testState()) {
		t.Fatalf("after a change: %+v, %+v; want the change and the same state", c, st)
	}

	if err := DropLocal(db); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM alert_connection`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d rows after the drop (%v), want none", rows, err)
	}
	if err := DropLocal(db); err != nil {
		t.Fatalf("dropping what is not there: %v", err)
	}
}

// What was sent over one connection says nothing of another: read as its own,
// the new chat would not be told of what is still open.
func TestTheStateOfAnotherConnectionIsNotThisOnes(t *testing.T) {
	db := openPanelDB(t)
	c := testConnection()
	c.ID = "c2"
	if err := SaveLocal(db, c); err != nil {
		t.Fatal(err)
	}
	if err := SaveLocalState(db, testState()); err != nil { // of c1, written late
		t.Fatal(err)
	}
	var stored string
	if err := db.QueryRow(`SELECT state FROM alert_connection`).Scan(&stored); err != nil || stored != "{}" {
		t.Fatalf("c1's state was written beside c2: %s (%v)", stored, err)
	}
	if _, err := db.Exec(`UPDATE alert_connection SET state = '{"connection":"c1","sent":[{"key":"k","kind":"disk_full"}]}'`); err != nil {
		t.Fatal(err)
	}
	if _, st := load(t, db); !reflect.DeepEqual(st, State{Connection: "c2"}) {
		t.Fatalf("the state for c2 is %+v, want an empty one of c2's own", st)
	}
}

// A connection that was cut and made again is not the first: what went wrong
// in between is news, and only FirstAt says so. The token goes with the cut.
func TestTheFirstConnectionStaysTheFirst(t *testing.T) {
	db := openPanelDB(t)
	if err := CutLocal(db); err != nil {
		t.Fatalf("cutting a connection that is not there: %v", err)
	}
	if err := SaveLocal(db, testConnection()); err != nil {
		t.Fatal(err)
	}
	if err := SaveLocalState(db, testState()); err != nil {
		t.Fatal(err)
	}
	if err := CutLocal(db); err != nil {
		t.Fatal(err)
	}
	for _, late := range []State{testState(), {Sent: testState().Sent}} {
		if err := SaveLocalState(db, late); err != nil {
			t.Fatal(err)
		}
	}
	if c, st := load(t, db); c != nil || !reflect.DeepEqual(st, State{}) {
		t.Fatalf("a cut connection loads %+v, %+v; want none", c, st)
	}
	var settings, state string
	if err := db.QueryRow(`SELECT settings, state FROM alert_connection`).Scan(&settings, &state); err != nil {
		t.Fatal(err)
	}
	if left := settings + state; strings.Contains(left, "canary") || strings.Contains(left, "Servers") || strings.Contains(left, "/data") {
		t.Fatalf("a cut connection leaves %s", left)
	}

	again := testConnection()
	again.ID, again.FirstAt, again.CreatedAt = "c2", noon.Add(48*time.Hour), noon.Add(48*time.Hour)
	if err := SaveLocal(db, again); err != nil {
		t.Fatal(err)
	}
	if c, _ := load(t, db); c == nil || c.ID != "c2" || !c.FirstAt.Equal(noon) || !c.CreatedAt.Equal(again.CreatedAt) {
		t.Fatalf("connected again: %+v, want c2 first connected at %v", c, noon)
	}
}

// The decoder's error can quote the value it stopped at, as a time's does.
func TestAnUnreadableConnectionIsNotQuoted(t *testing.T) {
	db := openPanelDB(t)
	if _, err := db.Exec(`INSERT INTO alert_connection (id, settings) VALUES (1, ?)`, `{"first_at":"`+canaryToken+`"}`); err != nil {
		t.Fatal(err)
	}
	c, _, err := LoadLocal(db)
	if err == nil || c != nil {
		t.Fatalf("an unreadable connection loads %+v, %v; want an error, not none", c, err)
	}
	if strings.Contains(err.Error(), "canary") {
		t.Fatalf("the error quotes it: %v", err)
	}
	// It must not stand in the way of a new one, nor of the cut.
	if err := CutLocal(db); err != nil {
		t.Fatalf("cutting it: %v", err)
	}
	if err := SaveLocal(db, testConnection()); err != nil {
		t.Fatalf("replacing it: %v", err)
	}
}

// Unreadable, what was sent counts as nothing sent: telling the operator twice
// is better than never telling again.
func TestAnUnreadableStateIsNone(t *testing.T) {
	db := openPanelDB(t)
	if err := SaveLocal(db, testConnection()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE alert_connection SET state = 'x'`); err != nil {
		t.Fatal(err)
	}
	if c, st := load(t, db); c == nil || !reflect.DeepEqual(st, State{Connection: "c1"}) {
		t.Fatalf("loaded %+v, %+v; want the connection with nothing sent", c, st)
	}
}

// A server has no ID outside a cluster, one in it, and none again when it has
// left. What was sent about it goes with it, so that it is not sent again;
// what was sent about the others does not.
func TestStateMoved(t *testing.T) {
	st := testState()
	in := st.Moved("", "n1", "alpha-node")
	if s := in.Sent; len(s) != 1 || s[0].Node != "n1" || s[0].NodeName != "alpha-node" || s[0].Key != "disk_full /data" || s[0].MissingSince == nil {
		t.Fatalf("sent, in the cluster: %+v, want the same item under n1", s)
	}
	if len(in.Over) != 1 || in.Over[0].Node != "n1" || len(in.Loud) != 1 || !reflect.DeepEqual(in.Loud[0].Nodes, []string{"n1"}) || !in.Loud[0].Hushed {
		t.Fatalf("over %+v and loud %+v, want both under n1", in.Over, in.Loud)
	}
	if in.Connection != "c1" || !in.LastSentAt.Equal(st.LastSentAt) || in.Failure == nil || in.Failure.Reason != "blocked" {
		t.Fatalf("moved to %+v, want the rest as it was", in)
	}

	if in.Keeper != "n1" || in.Moved("n1", "", "").Keeper != "" {
		t.Fatalf("kept by %q in the cluster and by %q out of it, want n1 and nobody", in.Keeper, in.Moved("n1", "", "").Keeper)
	}

	in.Sent = append(in.Sent, Sent{Key: "server_offline ", Node: "n2", Kind: KindServerOffline})
	in.Over = append(in.Over, Closed{Key: "raid_degraded md0", Node: "n2"})
	in.Loud = append(in.Loud, Loud{At: noon, Nodes: []string{"n2"}}, Loud{At: noon, Nodes: []string{"n2", "n1"}})
	out := in.Moved("n1", "", "")
	if len(out.Sent) != 1 || out.Sent[0].Node != "" || out.Sent[0].Kind != KindDiskFull || len(out.Over) != 1 || out.Over[0].Node != "" {
		t.Fatalf("back out: sent %+v, over %+v; want n1's alone, with no ID", out.Sent, out.Over)
	}
	if len(out.Loud) != 2 || !reflect.DeepEqual(out.Loud[1].Nodes, []string{""}) {
		t.Fatalf("back out: loud %+v, want the two that were about n1", out.Loud)
	}
	if in.Sent[0].Node != "n1" || in.Loud[0].Nodes[0] != "n1" {
		t.Fatalf("moving changed what it was moved from: %+v", in)
	}
}

func TestAConnectionIsPrintedWithoutItsSecret(t *testing.T) {
	c := testConnection()
	c.URL = "https://hooks.example.com/canary-path"
	var log bytes.Buffer
	l := slog.New(slog.NewJSONHandler(&log, nil))
	l.Info("m", "connection", c, "pointer", &c)
	printed := log.String() + fmt.Sprintf("%v %+v %v %s", c, c, &c, c)
	if strings.Contains(printed, "canary") {
		t.Fatalf("printed: %s", printed)
	}
	if !strings.Contains(printed, ViaTelegram) || !strings.Contains(printed, "c1") {
		t.Fatalf("printed %s, want its kind and ID", printed)
	}
}
