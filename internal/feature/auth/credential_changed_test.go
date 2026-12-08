package featureauth

import (
	"errors"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/auth"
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

// The whole path on one node: a token that worked is refused once the
// password behind it changes, and one issued afterwards works.
func TestAnAccessTokenStopsWorkingWhenThePasswordChanges(t *testing.T) {
	h, db := newRefreshHandler(t)
	if _, err := db.Exec(`INSERT INTO admin (username, password) VALUES (?, ?)`, "alice", "old"); err != nil {
		t.Fatal(err)
	}
	const key = "k"
	auth.SetCredentialEpoch(h.CredentialEpoch)
	t.Cleanup(func() { auth.SetCredentialEpoch(nil) })

	stolen, err := auth.GenerateToken("alice", key, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.ParseToken(stolen, key); err != nil {
		t.Fatalf("before any change: %v", err)
	}

	if err := h.persistAdminAccount("alice", "newhash", "", false); err != nil {
		t.Fatal(err)
	}
	// Issued the instant before the change is still before the change:
	// nothing here depends on how old the token is.
	if _, err := auth.ParseToken(stolen, key); !errors.Is(err, auth.ErrTokenPredatesCredential) {
		t.Errorf("after the password change: err = %v, want ErrTokenPredatesCredential", err)
	}
	fresh, _ := auth.GenerateToken("alice", key, time.Hour)
	if _, err := auth.ParseToken(fresh, key); err != nil {
		t.Errorf("a token issued after the change was refused: %v", err)
	}

	// A second change in the same second still moves the epoch.
	first := h.CredentialEpoch("alice")
	if err := h.persistAdminAccount("alice", "newer", "", false); err != nil {
		t.Fatal(err)
	}
	if h.CredentialEpoch("alice") <= first {
		t.Error("a second change did not move the epoch")
	}
	if _, err := auth.ParseToken(fresh, key); !errors.Is(err, auth.ErrTokenPredatesCredential) {
		t.Errorf("after the second change: err = %v, want ErrTokenPredatesCredential", err)
	}

	// A restart forgets the cache, not the change.
	h2 := &Handler{DB: db}
	if h2.CredentialEpoch("alice") != h.CredentialEpoch("alice") {
		t.Error("the epoch was not written to the admin row")
	}
}
