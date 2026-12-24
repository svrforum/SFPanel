package cluster

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/notify"
)

const canaryBotToken = "1234567890:canary-token-5f1c"

var alertNoon = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func testAlertConnection() notify.Connection {
	return notify.Connection{
		ID: "c1", Kind: notify.ViaTelegram, BotToken: canaryBotToken, BotName: "alpha_alerts_bot", ChatID: "-1001", ChatTitle: "Servers",
		BaseURL: "https://192.0.2.99:3628", Lang: "ko", DoneAfterMin: 10,
		FirstAt: alertNoon, CreatedAt: alertNoon, UpdatedAt: alertNoon, UpdatedBy: "admin",
	}
}

// connectedLater is what the operator connects two days after the first.
func connectedLater() notify.Connection {
	c := testAlertConnection()
	c.ID, c.FirstAt = "c2", alertNoon.Add(48*time.Hour)
	return c
}

// wantTheFirstDate fails unless c is connectedLater's connection, and knows
// that it was not the first.
func wantTheFirstDate(t *testing.T, c *notify.Connection) {
	t.Helper()
	if c == nil || c.ID != "c2" {
		t.Fatalf("connected again: %+v, want c2", c)
	}
	if !c.FirstAt.Equal(alertNoon) {
		t.Fatalf("connected again, the first time was %v, want %v: that does not change", c.FirstAt, alertNoon)
	}
}

func sentAbout(node, subject string) notify.Sent {
	return notify.Sent{Key: notify.KindDiskFull + " " + subject, Node: node, NodeName: node, Kind: notify.KindDiskFull, Subject: subject, Since: alertNoon, At: alertNoon}
}

func openPanelDB(t *testing.T) *sql.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "sfpanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

// connectedPanel is the database of a panel connected on its own, with one
// thing sent.
func connectedPanel(t *testing.T) *sql.DB {
	t.Helper()
	database := openPanelDB(t)
	if err := notify.SaveLocal(database, testAlertConnection()); err != nil {
		t.Fatal(err)
	}
	if err := notify.SaveLocalState(database, notify.State{Connection: "c1", Sent: []notify.Sent{sentAbout("", "/data")}}); err != nil {
		t.Fatal(err)
	}
	return database
}

func localConnection(t *testing.T, database *sql.DB) (*notify.Connection, notify.State) {
	t.Helper()
	c, st, err := notify.LoadLocal(database)
	if err != nil {
		t.Fatal(err)
	}
	return c, st
}

func TestTheAlertConnectionIsWrittenByTheLeaderAndReadEverywhere(t *testing.T) {
	mgrs := inmemManagers(t, 2)
	var leader, follower *Manager
	waitFor(t, "a leader", func() bool {
		for i, m := range mgrs {
			if m.raft.IsLeader() {
				leader, follower = m, mgrs[1-i]
				return true
			}
		}
		return false
	})
	if c, err := leader.AlertConnection(); err != nil || c != nil {
		t.Fatalf("a cluster never connected has %+v, %v; want none", c, err)
	}
	if st, err := leader.AlertState(); err != nil || !reflect.DeepEqual(st, notify.State{}) {
		t.Fatalf("a cluster never connected has sent %+v, %v; want nothing", st, err)
	}
	want, sent := testAlertConnection(), notify.State{Connection: "c1", Sent: []notify.Sent{sentAbout("m1", "/data")}, LastSentAt: alertNoon}
	if err := leader.PutAlertConnection(want); err != nil {
		t.Fatal(err)
	}
	if err := leader.PutAlertState(sent); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the follower to read both", func() bool {
		c, err := follower.AlertConnection()
		st, serr := follower.AlertState()
		return err == nil && serr == nil && c != nil && reflect.DeepEqual(*c, want) && reflect.DeepEqual(st, sent)
	})
	if keys := slices.Sorted(maps.Keys(leader.raft.GetFSM().ConfigWithPrefix("alerts"))); !slices.Equal(keys, []string{"alerts/connection", "alerts/state"}) {
		t.Fatalf("replicated keys: %v", keys)
	}

	for name, m := range map[string]*Manager{"a follower": follower, "a node with no Raft": {}} {
		for what, err := range map[string]error{
			"PutAlertConnection":    m.PutAlertConnection(want),
			"DeleteAlertConnection": m.DeleteAlertConnection(),
			"PutAlertState":         m.PutAlertState(sent),
			"UpdateAlertState":      m.UpdateAlertState(func(*notify.State) {}),
		} {
			if !errors.Is(err, ErrNotLeader) {
				t.Errorf("%s on %s: %v, want ErrNotLeader", what, name, err)
			}
		}
	}
	if _, err := (&Manager{}).AlertConnection(); !errors.Is(err, ErrNotInitialized) {
		t.Errorf("AlertConnection with no Raft: %v, want ErrNotInitialized", err)
	}
	if _, err := (&Manager{}).AlertState(); !errors.Is(err, ErrNotInitialized) {
		t.Errorf("AlertState with no Raft: %v, want ErrNotInitialized", err)
	}
}

// A cut leaves neither the token nor what was sent in the replicated state,
// only when it all began. A state that is written after it, by a leader that
// was just sending, is of a connection that is not there.
func TestADisconnectedClusterKeepsNoToken(t *testing.T) {
	m := taskLeader(t)
	if err := m.DeleteAlertConnection(); err != nil {
		t.Fatalf("cutting a connection that is not there: %v", err)
	}
	if err := m.PutAlertConnection(testAlertConnection()); err != nil {
		t.Fatal(err)
	}
	sent := notify.State{Connection: "c1", Sent: []notify.Sent{sentAbout("m1", "/data")}}
	if err := m.PutAlertState(sent); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteAlertConnection(); err != nil {
		t.Fatal(err)
	}
	if c, err := m.AlertConnection(); err != nil || c != nil {
		t.Fatalf("a cut connection reads %+v, %v; want none", c, err)
	}
	if left := fmt.Sprint(m.raft.GetFSM().ConfigWithPrefix("")); strings.Contains(left, "canary") || strings.Contains(left, "/data") {
		t.Fatalf("the replicated state still holds %s", left)
	}
	for what, err := range map[string]error{
		"the state of the one that was cut": m.PutAlertState(sent),
		"a state of nothing":                m.PutAlertState(notify.State{Sent: sent.Sent}),
		"a change of it":                    m.UpdateAlertState(func(st *notify.State) { st.Sent = sent.Sent }),
	} {
		if v, ok := m.raft.GetFSM().GetConfigValue(configKeyAlertState); ok || err != nil {
			t.Fatalf("%s was written: %s, %v", what, v, err)
		}
	}

	if err := m.PutAlertConnection(connectedLater()); err != nil {
		t.Fatal(err)
	}
	c, err := m.AlertConnection()
	if err != nil {
		t.Fatal(err)
	}
	wantTheFirstDate(t, c)
	// What a crash between the two writes of a new connection leaves.
	if err := m.putAlertValue(configKeyAlertState, sent); err != nil {
		t.Fatal(err)
	}
	if st, err := m.AlertState(); err != nil || !reflect.DeepEqual(st, notify.State{Connection: "c2"}) {
		t.Fatalf("c2 has sent %+v, %v; want nothing: that was c1", st, err)
	}
}

// Read as none, an unreadable connection would say that nobody connected one.
// Neither the error nor the log may quote it, and it can be replaced and cut.
func TestAnUnreadableAlertConnectionIsNotQuoted(t *testing.T) {
	logs := captureLogs(t)
	m := taskLeader(t)
	broken := func() {
		t.Helper()
		if err := m.SetConfig(configKeyAlertConnection, `{"first_at":"`+canaryBotToken+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	broken()
	c, err := m.AlertConnection()
	if err == nil || c != nil {
		t.Fatalf("an unreadable connection reads %+v, %v; want an error", c, err)
	}
	if _, serr := m.AlertState(); serr == nil {
		t.Fatal("the state beside an unreadable connection reads as one")
	}
	if said := err.Error() + logs.String(); strings.Contains(said, "canary") {
		t.Fatalf("it is quoted: %s", said)
	}
	if err := m.DeleteAlertConnection(); err != nil {
		t.Fatalf("cutting it: %v", err)
	}
	if c, err := m.AlertConnection(); err != nil || c != nil {
		t.Fatalf("after the cut: %+v, %v", c, err)
	}
	broken()
	if err := m.PutAlertConnection(testAlertConnection()); err != nil {
		t.Fatalf("replacing it: %v", err)
	}
	if c, err := m.AlertConnection(); err != nil || c == nil {
		t.Fatalf("after it was replaced: %+v, %v", c, err)
	}
}

// The routes write when the last message went out while the leader's loop
// writes what it has sent: one that overwrote the other's would send it again.
func TestUpdatesOfTheAlertStateDoNotOverwriteEachOther(t *testing.T) {
	m := taskLeader(t)
	if err := m.PutAlertConnection(testAlertConnection()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if err := m.UpdateAlertState(func(st *notify.State) {
				st.Sent = append(st.Sent, sentAbout("m1", fmt.Sprintf("/data%d", i)))
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if st, err := m.AlertState(); err != nil || st.Connection != "c1" || len(st.Sent) != 20 {
		t.Fatalf("%d of 20 updates are there (%v)", len(st.Sent), err)
	}
}

func TestTheAlertSenderIsTheLeader(t *testing.T) {
	m := soleLeader(t, "m2", "m3")
	addTestNode(t, m.raft.GetFSM(), Node{ID: "a1", Name: "a1", Kind: KindAgent})
	addTestNode(t, m.raft.GetFSM(), Node{ID: m.nodeID, Name: "alpha-node", Kind: KindManager, Role: RoleVoter})
	if id, name, managers := m.AlertSender(); id != m.nodeID || name != "alpha-node" || managers != 3 {
		t.Fatalf("sender %q (%s) of %d managers, want this leader and 3: an agent is none", name, id, managers)
	}
	none := &Manager{raft: &RaftNode{fsm: m.raft.GetFSM()}, nodeID: "m2"}
	if id, name, managers := none.AlertSender(); id != "" || name != "" || managers != 3 {
		t.Fatalf("without a leader: %q (%s) of %d managers, want nobody of 3", name, id, managers)
	}
	if id, name, managers := (&Manager{}).AlertSender(); id != "" || name != "" || managers != 0 {
		t.Fatalf("with no Raft: %q (%s), %d", name, id, managers)
	}
}

// A panel that makes a cluster brings its connection, and what it has sent
// under the ID it has from now on. Its own row is the caller's to drop, once
// the cluster is certain.
func TestANewClusterTakesThePanelsAlertConnection(t *testing.T) {
	m := taskLeader(t)
	m.nodeName = "alpha-node"
	database := connectedPanel(t)
	if err := m.SeedAlertsFromDB(database); err != nil {
		t.Fatal(err)
	}
	if c, err := m.AlertConnection(); err != nil || c == nil || !reflect.DeepEqual(*c, testAlertConnection()) {
		t.Fatalf("the cluster has %+v, %v; want the panel's", c, err)
	}
	st, err := m.AlertState()
	if err != nil || len(st.Sent) != 1 || st.Sent[0].Node != m.nodeID || st.Sent[0].NodeName != "alpha-node" || st.Sent[0].Subject != "/data" {
		t.Fatalf("the cluster has sent %+v, %v; want what the panel had, about %s", st.Sent, err, m.nodeID)
	}
	if c, _ := localConnection(t, database); c == nil {
		t.Fatal("the panel's own row is gone before the cluster is certain")
	}

	fresh := taskLeader(t)
	for _, database := range []*sql.DB{openPanelDB(t), nil} {
		if err := fresh.SeedAlertsFromDB(database); err != nil {
			t.Fatal(err)
		}
	}
	if keys := fresh.raft.GetFSM().ConfigWithPrefix("alerts"); len(keys) != 0 {
		t.Fatalf("a panel with no connection wrote %v", keys)
	}
}

// A panel that was disconnected before it makes a cluster has been connected
// all the same: what broke since the cut is news to whatever is connected
// next. When that was is all that goes along.
func TestANewClusterKnowsWhenItsPanelWasFirstConnected(t *testing.T) {
	database := connectedPanel(t)
	if err := notify.CutLocal(database); err != nil {
		t.Fatal(err)
	}
	m := taskLeader(t)
	if err := m.SeedAlertsFromDB(database); err != nil {
		t.Fatal(err)
	}
	if c, err := m.AlertConnection(); err != nil || c != nil {
		t.Fatalf("the cluster has %+v, %v; want none: the panel's was cut", c, err)
	}
	if got, want := m.raft.GetFSM().ConfigWithPrefix("alerts"), map[string]string{"alerts/connection": `{"first_at":"2026-12-25T12:00:00Z"}`}; !maps.Equal(got, want) {
		t.Fatalf("the cluster took %v, want %v", got, want)
	}
	if err := m.PutAlertConnection(connectedLater()); err != nil {
		t.Fatal(err)
	}
	c, err := m.AlertConnection()
	if err != nil {
		t.Fatal(err)
	}
	wantTheFirstDate(t, c)
}

// The other way round, a server that leaves a cluster that was disconnected.
// Nothing stays of what it had itself before the cluster, nor when the cluster
// was never connected.
func TestAServerThatLeavesKnowsWhenItsClusterWasFirstConnected(t *testing.T) {
	const own = "https://192.0.2.10:3628"
	m := taskLeader(t)
	if err := m.PutAlertConnection(testAlertConnection()); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteAlertConnection(); err != nil {
		t.Fatal(err)
	}
	database := connectedPanel(t)
	if err := m.KeepAlertsInDB(database, own); err != nil {
		t.Fatal(err)
	}
	if c, _ := localConnection(t, database); c != nil {
		t.Fatalf("the server has %+v, want none: the cluster's was cut", c)
	}
	var settings, state string
	if err := database.QueryRow(`SELECT settings, state FROM alert_connection`).Scan(&settings, &state); err != nil || settings != `{"first_at":"2026-12-25T12:00:00Z"}` || state != "{}" {
		t.Fatalf("the server is left with %s, %s (%v); want when the cluster was first connected and nothing else", settings, state, err)
	}
	if err := notify.SaveLocal(database, connectedLater()); err != nil {
		t.Fatal(err)
	}
	c, _ := localConnection(t, database)
	wantTheFirstDate(t, c)

	never, rows := connectedPanel(t), 0
	if err := taskLeader(t).KeepAlertsInDB(never, own); err != nil {
		t.Fatal(err)
	}
	if err := never.QueryRow(`SELECT COUNT(*) FROM alert_connection`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d rows (%v) left by a cluster that was never connected, want none", rows, err)
	}
}

// A server that leaves goes on being told of itself, over the same connection:
// what was sent about it is not sent again, the others are none of its
// business, and its links open its own panel.
func TestAServerThatLeavesKeepsTheAlertConnection(t *testing.T) {
	m := soleLeader(t, "m2")
	addTestNode(t, m.raft.GetFSM(), Node{ID: m.nodeID, Name: "alpha-node", Kind: KindManager, Role: RoleVoter,
		GRPCAddress: "192.0.2.10:3629", Addresses: []string{"192.0.2.10", "198.51.100.7"}})
	const own = "https://192.0.2.10:3628"
	put := func(base string) {
		t.Helper()
		c := testAlertConnection()
		c.BaseURL = base
		if err := m.PutAlertConnection(c); err != nil {
			t.Fatal(err)
		}
		if err := m.PutAlertState(notify.State{Connection: "c1", Sent: []notify.Sent{sentAbout(m.nodeID, "/data"), sentAbout("m2", "/srv")}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ had, want, why string }{
		{"https://192.0.2.99:3628", own, "another server's address"},
		{"https://panel.example.com", own, "a name nobody can tell the server of"},
		{"https://198.51.100.7:3628", "https://198.51.100.7:3628", "another address of its own, which the operator chose"},
		{"https://192.0.2.10", "https://192.0.2.10", "its own, behind a proxy"},
		{"", "", "no links were wanted"},
	} {
		put(tc.had)
		database := openPanelDB(t)
		if err := m.KeepAlertsInDB(database, own); err != nil {
			t.Fatal(err)
		}
		c, st := localConnection(t, database)
		if c == nil || c.BotToken != canaryBotToken || c.ChatID != "-1001" || c.BaseURL != tc.want {
			t.Fatalf("%s: kept %+v, want the connection with the address %q (%s)", tc.had, c, tc.want, tc.why)
		}
		if len(st.Sent) != 1 || st.Sent[0].Node != "" || st.Sent[0].Subject != "/data" {
			t.Fatalf("kept as sent %+v, want what was about this server, with no ID", st.Sent)
		}
	}

	// The cluster's word counts, also when it is that there is none.
	if err := m.DeleteAlertConnection(); err != nil {
		t.Fatal(err)
	}
	database := connectedPanel(t)
	if err := m.KeepAlertsInDB(database, own); err != nil {
		t.Fatal(err)
	}
	if c, _ := localConnection(t, database); c != nil {
		t.Fatalf("an old connection of the server's own came back: %+v", c)
	}
	if err := m.KeepAlertsInDB(nil, own); err != nil {
		t.Fatalf("without a database: %v", err)
	}
}
