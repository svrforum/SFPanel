package cluster

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/config"
)

// The cluster a panel joins has its own connection, or none on purpose. One
// that a join left behind would come back the day the server leaves. A join
// that fails leaves the panel as it was.
func TestAJoinDropsThePanelsOwnAlertConnection(t *testing.T) {
	leader, addr, token, pin := realLeader(t)
	database := connectedPanel(t)
	engine := func() *JoinEngine {
		dir := t.TempDir()
		cfg := &config.Config{}
		cfg.Server.Port = 1
		cfg.Cluster.GRPCPort = freePortPair(t)
		cfg.Cluster.CertDir = filepath.Join(dir, "certs")
		return &JoinEngine{Config: cfg, DB: database}
	}
	failing := engine()
	failing.OnActivate = func(*config.Config, string, *Manager) (*Manager, error) { return nil, errors.New("no port") }
	if _, err := failing.Execute(addr, token, "127.0.0.1", pin); err == nil || !strings.Contains(err.Error(), "no port") {
		t.Fatalf("a join whose start fails: %v", err)
	}
	if c, _ := localConnection(t, database); c == nil {
		t.Fatal("a join that failed took the panel's connection")
	}

	tok, err := leader.CreateJoinToken(10*time.Minute, KindManager)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine().Execute(addr, tok.Token, "127.0.0.1", pin); err != nil {
		t.Fatal(err)
	}
	if c, _ := localConnection(t, database); c != nil {
		t.Fatalf("the panel's own connection is still there: %+v", c)
	}
}

// An agent has no alert connection, nor has a server on its way to being one:
// a leave that failed halfway may have left a row, and a conversion that stops
// before the agent starts would end as a panel that sends to it.
func TestAConversionDropsALeftoverAlertConnection(t *testing.T) {
	cfg, path := leftManagerConfig(t)
	database := connectedPanel(t)
	if err := ConvertToAgent(NewManager(&cfg.Cluster), cfg, path, database, "test", ConvertRequest{Manager: closedAddr(t)}); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("a leave with no Raft: %v", err)
	}
	if c, _ := localConnection(t, database); c != nil {
		t.Fatalf("the leftover is still there: %+v", c)
	}
}
