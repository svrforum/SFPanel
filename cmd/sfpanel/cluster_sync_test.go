package main

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/config"
	"github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/notify"
)

// freeRaftPorts returns a gRPC port whose Raft neighbour (port+1) is also free
// on loopback, since Manager.Init binds Raft at GRPCPort+1.
func freeRaftPorts(t *testing.T) int {
	t.Helper()
	for i := 0; i < 20; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if next, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port+1)); err == nil {
			next.Close()
			return port
		}
	}
	t.Fatal("no free port pair on loopback")
	return 0
}

// singleNodeLeader initialises a real one-node cluster on loopback: the only
// way to reach the leader branch of syncBootstrapState.
func singleNodeLeader(t *testing.T) *cluster.Manager {
	t.Helper()
	dir := t.TempDir()
	mgr := cluster.NewManager(&config.ClusterConfig{
		NodeID:           "boot-test",
		NodeName:         "boot-test",
		AdvertiseAddress: "127.0.0.1",
		GRPCPort:         freeRaftPorts(t),
		APIPort:          3628,
		DataDir:          filepath.Join(dir, "data"),
		CertDir:          filepath.Join(dir, "certs"),
	})
	if err := mgr.Init("boot-test"); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(mgr.Shutdown)
	return mgr
}

func openAdminDB(t *testing.T, username, passHash string) *sql.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "sfpanel.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if _, err := database.Exec("INSERT INTO admin (username, password, totp_secret) VALUES (?, ?, NULL)", username, passHash); err != nil {
		t.Fatalf("seed admin row: %v", err)
	}
	return database
}

// While clustered, password and 2FA changes are written to the FSM only, so
// this node's local admin row is whatever it was at join time. A node that
// wins an election inside the boot window used to push that row back and
// overwrite the cluster account: the password reverted and 2FA switched off on
// every node.
func TestSyncBootstrapState_LeaderKeepsTheClusterAccount(t *testing.T) {
	mgr := singleNodeLeader(t)
	if err := mgr.SetAccount(cluster.AdminAccount{Username: "admin", Password: "hash-changed-later", TOTPSecret: "TOTPSECRET"}); err != nil {
		t.Fatalf("SetAccount: %v", err)
	}
	if err := mgr.SetConfig("jwt_secret", "cluster-secret"); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	database := openAdminDB(t, "admin", "hash-at-join-time")

	syncBootstrapState(context.Background(), mgr, database, "stale-local-secret", 5*time.Second)

	acct := mgr.GetAccount("admin")
	if acct == nil || acct.Password != "hash-changed-later" || acct.TOTPSecret != "TOTPSECRET" {
		t.Fatalf("cluster account was overwritten by the local row: %+v", acct)
	}
	if js, _, _, _ := mgr.GetJWTAndAdminFull(); js != "cluster-secret" {
		t.Fatalf("cluster jwt_secret = %q, want the replicated value kept", js)
	}
}

// A local admin under another name must not become a second cluster admin.
func TestSyncBootstrapState_LeaderAddsNoSecondAdmin(t *testing.T) {
	mgr := singleNodeLeader(t)
	if err := mgr.SetAccount(cluster.AdminAccount{Username: "admin", Password: "cluster-hash"}); err != nil {
		t.Fatalf("SetAccount: %v", err)
	}
	database := openAdminDB(t, "ops", "local-hash")

	syncBootstrapState(context.Background(), mgr, database, "", 5*time.Second)

	if accts := mgr.GetAccounts(); len(accts) != 1 || accts["admin"] == nil {
		t.Fatalf("cluster accounts = %v, want only admin", accts)
	}
}

// The seed itself still has to happen: a cluster whose FSM holds no account
// yet (the CLI init path, or a panel upgrading into account replication) takes
// the local admin and secret — and the admin's 2FA recovery codes, which were
// left behind: once the account lived in the FSM, login read the FSM's empty
// list and every code the operator had saved stopped working.
func TestSyncBootstrapState_LeaderSeedsAnEmptyCluster(t *testing.T) {
	mgr := singleNodeLeader(t)
	database := openAdminDB(t, "admin", "local-hash")
	if _, err := database.Exec(`UPDATE admin SET recovery_codes = ? WHERE username = 'admin'`, `["hash-one","hash-two"]`); err != nil {
		t.Fatalf("seed recovery codes: %v", err)
	}

	syncBootstrapState(context.Background(), mgr, database, "local-secret", 5*time.Second)

	if acct := mgr.GetAccount("admin"); acct == nil || acct.Password != "local-hash" {
		t.Fatalf("empty cluster was not seeded from the local admin: %+v", acct)
	}
	if codes := mgr.GetRecoveryCodes("admin"); len(codes) != 2 || codes[0] != "hash-one" || codes[1] != "hash-two" {
		t.Fatalf("recovery codes in the cluster = %v, want the two saved locally", codes)
	}
	if js, _, _, _ := mgr.GetJWTAndAdminFull(); js != "local-secret" {
		t.Fatalf("cluster jwt_secret = %q, want the local secret seeded", js)
	}
}

// connectAlone gives database the alert connection of a panel on its own.
func connectAlone(t *testing.T, database *sql.DB) {
	t.Helper()
	c := notify.Connection{ID: "own", Kind: notify.ViaTelegram, BotToken: "1:x", ChatID: "-1001", Lang: "en"}
	if err := notify.SaveLocal(database, c); err != nil {
		t.Fatal(err)
	}
}

func ownAlertConnection(t *testing.T, database *sql.DB) *notify.Connection {
	t.Helper()
	c, _, err := notify.LoadLocal(database)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// syncBootstrapState runs at every boot of every manager. A row a server still
// has from before the cluster must not bring back a connection the operator
// has cut since.
func TestABootDoesNotBringBackAnAlertConnection(t *testing.T) {
	mgr := singleNodeLeader(t)
	database := openAdminDB(t, "admin", "local-hash")
	connectAlone(t, database)

	syncBootstrapState(context.Background(), mgr, database, "local-secret", 5*time.Second)

	if mgr.GetAccount("admin") == nil {
		t.Fatal("the sync did not run")
	}
	if c, err := mgr.AlertConnection(); err != nil || c != nil {
		t.Fatalf("after a boot the cluster has the alert connection %+v, %v; want none", c, err)
	}
}

// 'cluster init' with the panel stopped takes its alert connection into the
// cluster, as an init through the running panel does. The panel's row goes
// only once the config names the cluster: without that the server starts again
// as the panel it was.
func TestInitFromTheCommandLineTakesTheAlertConnectionAlong(t *testing.T) {
	database := openAdminDB(t, "admin", "local-hash")
	connectAlone(t, database)
	mgr := singleNodeLeader(t)
	takeAlertsAlong(mgr, database, false)
	if c, err := mgr.AlertConnection(); err != nil || c == nil || c.ID != "own" {
		t.Fatalf("the cluster has %+v, %v; want the panel's connection", c, err)
	}
	if ownAlertConnection(t, database) == nil {
		t.Fatal("the panel lost its connection to a cluster its config does not name")
	}

	// The command itself, from its flags to the files it leaves.
	dir := t.TempDir()
	l, err := net.Listen("tcp", "127.0.0.1:0") // a panel port nobody answers at
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cfg := &config.Config{}
	cfg.Server.Port = port
	cfg.Database.Path = filepath.Join(dir, "sfpanel.db")
	cfg.Auth.JWTSecret = strings.Repeat("c", 64)
	cfg.Cluster = config.ClusterConfig{GRPCPort: freeRaftPorts(t), DataDir: filepath.Join(dir, "data"), CertDir: filepath.Join(dir, "certs")}
	path := filepath.Join(dir, "config.yaml")
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	stopped, err := db.Open(cfg.Database.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopped.Close() })
	connectAlone(t, stopped)

	clusterInit([]string{"--config", path, "--advertise", "127.0.0.1", "--name", "home"})

	if c := ownAlertConnection(t, stopped); c != nil {
		t.Fatalf("the panel's own row stayed: %+v", c)
	}
	saved, err := config.Load(path)
	if err != nil || !saved.Cluster.Enabled {
		t.Fatalf("the config after init: %+v, %v", saved, err)
	}
	saved.Cluster.APIPort = saved.Server.Port
	booted := cluster.NewManager(&saved.Cluster)
	if err := booted.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(booted.Shutdown)
	for deadline := time.Now().Add(20 * time.Second); !booted.CaughtUpLeader(time.Second); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the new cluster has no leader")
		}
	}
	if c, err := booted.AlertConnection(); err != nil || c == nil || c.ID != "own" || c.BotToken != "1:x" {
		t.Fatalf("started again, the cluster has %+v, %v; want the panel's connection", c, err)
	}
}
