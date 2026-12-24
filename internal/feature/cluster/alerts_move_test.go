package featurecluster

import (
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/config"
	"github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/notify"
)

// The alert connection follows the server into a cluster and out of it. Each
// step that is undone, or that fails, must leave it where it was: lost, it is
// missed only when nothing has arrived for weeks.

var movedAt = time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)

func panelDB(t *testing.T) *sql.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "sfpanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func anAlertConnection(id string) notify.Connection {
	return notify.Connection{ID: id, Kind: notify.ViaTelegram, BotToken: "1:x", ChatID: "-1001", BaseURL: "https://panel.example.com", Lang: "ko", FirstAt: movedAt}
}

func sentOf(node string) notify.Sent {
	return notify.Sent{Key: "disk_full /data", Node: node, Kind: notify.KindDiskFull, Subject: "/data", Since: movedAt, At: movedAt}
}

// connectedAlone is the database of a panel on its own that is connected and
// has sent one thing.
func connectedAlone(t *testing.T) *sql.DB {
	t.Helper()
	database := panelDB(t)
	if err := notify.SaveLocal(database, anAlertConnection("own")); err != nil {
		t.Fatal(err)
	}
	if err := notify.SaveLocalState(database, notify.State{Connection: "own", Sent: []notify.Sent{sentOf("")}}); err != nil {
		t.Fatal(err)
	}
	return database
}

func ownAlerts(t *testing.T, database *sql.DB) (*notify.Connection, notify.State) {
	t.Helper()
	c, st, err := notify.LoadLocal(database)
	if err != nil {
		t.Fatal(err)
	}
	return c, st
}

// standaloneHandler is a panel on its own, on loopback, with its config at
// path.
func standaloneHandler(t *testing.T, database *sql.DB, path string) *Handler {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	raftPort := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Server.Port = 1
	cfg.Cluster = config.ClusterConfig{GRPCPort: raftPort - 1, DataDir: filepath.Join(dir, "raft"), CertDir: filepath.Join(dir, "certs")}
	h := &Handler{Config: cfg, ConfigPath: path, DB: database}
	h.LiveActivate = func(_ *config.Config, _ string, mgr *cluster.Manager) (*cluster.Manager, error) {
		t.Cleanup(mgr.Shutdown)
		return mgr, nil
	}
	return h
}

func postCluster(t *testing.T, call echo.HandlerFunc, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	if err := call(echo.New().NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	return rec.Code, rec.Body.String()
}

func TestInitTakesTheAlertConnectionAlong(t *testing.T) {
	database := connectedAlone(t)
	h := standaloneHandler(t, database, filepath.Join(t.TempDir(), "config.yaml"))
	if code, body := postCluster(t, h.InitCluster, "/api/v1/cluster/init", `{"name":"home","advertise_address":"127.0.0.1"}`); code != http.StatusOK {
		t.Fatalf("init: %d %s", code, body)
	}
	mgr := h.GetManager()
	c, err := mgr.AlertConnection()
	if err != nil || c == nil || c.ID != "own" || c.BotToken != "1:x" {
		t.Fatalf("the cluster has %+v, %v; want the panel's connection", c, err)
	}
	if st, err := mgr.AlertState(); err != nil || len(st.Sent) != 1 || st.Sent[0].Node != mgr.LocalNodeID() {
		t.Fatalf("the cluster has sent %+v, %v; want what the panel had, about this node", st.Sent, err)
	}
	if c, _ := ownAlerts(t, database); c != nil {
		t.Fatalf("the panel's own row stayed: %+v", c)
	}
}

// An init whose config cannot be saved is undone, and the server goes on as
// the panel it was.
func TestAFailedInitKeepsTheAlertConnection(t *testing.T) {
	database := connectedAlone(t)
	h := standaloneHandler(t, database, filepath.Join(t.TempDir(), "no-such-dir", "config.yaml"))
	code, body := postCluster(t, h.InitCluster, "/api/v1/cluster/init", `{"name":"home","advertise_address":"127.0.0.1"}`)
	if code != http.StatusInternalServerError || !strings.Contains(body, "save cluster config") {
		t.Fatalf("an init that cannot save its config: %d %s", code, body)
	}
	if h.GetManager() != nil || h.Config.Cluster.Enabled {
		t.Fatal("the init was not undone")
	}
	if c, st := ownAlerts(t, database); c == nil || c.ID != "own" || len(st.Sent) != 1 {
		t.Fatalf("the panel is left with %+v, %+v; want its connection as it was", c, st)
	}
}

// memberHandler is the one manager of a cluster that is connected and has sent
// something about it and about another server. exited gets a value in place of
// the process ending.
func memberHandler(t *testing.T, tls bool) (h *Handler, exited chan struct{}) {
	t.Helper()
	exited = make(chan struct{}, 1)
	old := exitProcess
	t.Cleanup(func() { exitProcess = old })
	exitProcess = func(int) { exited <- struct{}{} }

	mgr := tokenLeader(t)
	if err := mgr.PutAlertConnection(anAlertConnection("the-clusters")); err != nil {
		t.Fatal(err)
	}
	if err := mgr.PutAlertState(notify.State{Connection: "the-clusters", Sent: []notify.Sent{sentOf(mgr.LocalNodeID()), sentOf("another")}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Server.Port = 3628
	cfg.Server.TLS.Enabled = tls
	cfg.Cluster.Enabled = true
	cfg.Cluster.DataDir = filepath.Join(dir, "data")
	cfg.Cluster.CertDir = filepath.Join(dir, "certs")
	return &Handler{Manager: mgr, Config: cfg, ConfigPath: filepath.Join(dir, "config.yaml"), DB: panelDB(t)}, exited
}

func keptAlerts(t *testing.T, h *Handler, exited chan struct{}, address string) {
	t.Helper()
	select {
	case <-exited:
	case <-time.After(20 * time.Second):
		t.Fatal("the process was not restarted")
	}
	c, st := ownAlerts(t, h.DB)
	if c == nil || c.ID != "the-clusters" || c.BotToken != "1:x" || c.BaseURL != address {
		t.Fatalf("the server is left with %+v, want the cluster's connection with its own address %s", c, address)
	}
	if len(st.Sent) != 1 || st.Sent[0].Node != "" {
		t.Fatalf("left as sent: %+v, want what was about this server alone", st.Sent)
	}
	if h.Config.Cluster.Enabled {
		t.Fatal("the config still names the cluster")
	}
}

func TestALeaveKeepsTheAlertConnection(t *testing.T) {
	h, exited := memberHandler(t, true)
	if code, body := postCluster(t, h.LeaveCluster, "/api/v1/cluster/leave?force=true", ""); code != http.StatusOK {
		t.Fatalf("leave: %d %s", code, body)
	}
	keptAlerts(t, h, exited, "https://127.0.0.1:3628")
}

func TestADisbandKeepsTheAlertConnection(t *testing.T) {
	h, exited := memberHandler(t, false)
	h.performDisband(h.Manager.LocalNodeID())
	keptAlerts(t, h, exited, "http://127.0.0.1:3628")
}
