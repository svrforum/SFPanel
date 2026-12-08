package featureauth

import (
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/cluster"
)

// A password changed through one manager left the sessions held on every
// other manager alive: each node only ever deleted its own refresh tokens.
func TestACredentialChangedElsewhereEndsThatUsersSessionsHere(t *testing.T) {
	db := openTestDB(t)
	exp := time.Now().Add(time.Hour).Unix()
	if _, err := db.Exec(`INSERT INTO refresh_tokens (token_hash, username, family_id, expires_at) VALUES ('a', 'alice', 'f1', ?), ('b', 'alice', 'f2', ?), ('c', 'bob', 'f3', ?)`, exp, exp, exp); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	count := func(user string) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT COUNT(*) FROM refresh_tokens WHERE username = ?`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// This node's own proposal coming back: it revoked already, and kept the
	// session that asked.
	h.ownCredential.Store("alice", "hash-2\x00")
	h.CredentialChanged(cluster.AdminAccount{Username: "alice", Password: "hash-2"})
	if got := count("alice"); got != 2 {
		t.Fatalf("its own change ended %d of alice's 2 sessions", 2-got)
	}

	// A change served by another node.
	h.CredentialChanged(cluster.AdminAccount{Username: "alice", Password: "hash-3"})
	if got := count("alice"); got != 0 {
		t.Errorf("alice keeps %d sessions after her password changed elsewhere", got)
	}
	if got := count("bob"); got != 1 {
		t.Errorf("bob has %d sessions, want his 1 untouched", got)
	}
}
