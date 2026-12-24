package featureauth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/config"
)

// signedIn stores a refresh token of its own family for username and returns
// the cookie's value.
func signedIn(t *testing.T, db *sql.DB, username, family string) string {
	t.Helper()
	token := "token-of-" + family
	sum := sha256.Sum256([]byte(token))
	if _, err := db.Exec(`INSERT INTO refresh_tokens (token_hash, username, family_id, expires_at) VALUES (?, ?, ?, ?)`,
		hex.EncodeToString(sum[:]), username, family, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	return token
}

func families(t *testing.T, db *sql.DB, username string) string {
	t.Helper()
	rows, err := db.Query(`SELECT family_id FROM refresh_tokens WHERE username = ? ORDER BY family_id`, username)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return strings.Join(out, " ")
}

func asking(username, cookie, body string) (echo.Context, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(http.MethodPost, "/auth/change-password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.RefreshCookieName, Value: cookie})
	}
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.Set("username", username)
	return c, rec
}

// Signed in on a manager that is not the leader, the browser that changed the
// password was signed out with everybody else: the change came back through
// replication, which does not say who asked.
func TestTheSessionThatAskedTheLeaderIsKept(t *testing.T) {
	changed := cluster.AdminAccount{Username: "alice", Password: "new"}
	for _, tc := range []struct {
		label  string
		status int // the leader's answer
		before int // changes that arrive while it is on its way
		after  int // and afterwards
		want   string
	}{
		{"the change arrives before the answer", http.StatusOK, 1, 0, "asks"},
		{"the change arrives after the answer", http.StatusOK, 0, 1, "asks"},
		{"somebody else's change comes next", http.StatusOK, 0, 2, ""},
		{"and next, when the first came before the answer", http.StatusOK, 1, 1, ""},
		// A stolen session asking with a wrong password, while the owner
		// changes it somewhere else.
		{"refused, with a change in between", http.StatusUnauthorized, 1, 0, ""},
		{"refused, with a change afterwards", http.StatusUnauthorized, 0, 1, ""},
		{"refused, and nothing changed", http.StatusUnauthorized, 0, 0, "asks other"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			db := openTestDB(t)
			h := &Handler{DB: db}
			cookie := signedIn(t, db, "alice", "asks")
			signedIn(t, db, "alice", "other")
			h.toLeader = func(c echo.Context) (bool, error) {
				for range tc.before {
					h.CredentialChanged(changed)
				}
				return true, c.JSON(tc.status, map[string]string{})
			}

			c, _ := asking("alice", cookie, `{}`)
			if err := h.ChangePassword(c); err != nil {
				t.Fatal(err)
			}
			for range tc.after {
				h.CredentialChanged(changed)
			}
			if got := families(t, db, "alice"); got != tc.want {
				t.Errorf("sessions left = %q, want %q", got, tc.want)
			}
			if tc.want == "" && len(h.asking.list) != 0 {
				t.Errorf("still waiting for a change: %v", h.asking.list)
			}
		})
	}
}

// oneNodeCluster is a cluster this process leads; Init binds only the Raft
// transport, at grpc_port+1.
func oneNodeCluster(t *testing.T) *cluster.Manager {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	raftPort := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	mgr := cluster.NewManager(&config.ClusterConfig{
		DataDir: filepath.Join(dir, "raft"), CertDir: filepath.Join(dir, "certs"),
		AdvertiseAddress: "127.0.0.1", GRPCPort: raftPort - 1, APIPort: 1,
	})
	if err := mgr.Init("accounts"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Shutdown)
	return mgr
}

// On the leader itself the change came back through replication too, and ended
// the session that had just made it.
func TestTheLeaderKeepsTheSessionThatChangedThePassword(t *testing.T) {
	db := openTestDB(t)
	mgr := oneNodeCluster(t)
	h := &Handler{DB: db}
	h.SetClusterMgr(mgr)
	const old, next = "correct horse battery", "staple correct horse"
	hash, err := auth.HashPassword(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetAccount(cluster.AdminAccount{Username: "alice", Password: hash}); err != nil {
		t.Fatal(err)
	}
	cookie := signedIn(t, db, "alice", "asks")
	signedIn(t, db, "alice", "other")

	// Seen by the callback, so that the test does not end before it ran.
	seen := make(chan struct{}, 1)
	mgr.SetOnCredentialChange(func(a cluster.AdminAccount) { h.CredentialChanged(a); seen <- struct{}{} })

	c, rec := asking("alice", cookie, `{"current_password":"`+old+`","new_password":"`+next+`"}`)
	if err := h.ChangePassword(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("change: %d — %s", rec.Code, rec.Body.String())
	}
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("the change never came back")
	}
	if got := families(t, db, "alice"); got != "asks" {
		t.Errorf("sessions left = %q, want only the one that asked", got)
	}
}

// signInternal makes r a request another manager's hop would deliver.
func signInternal(t *testing.T, r *http.Request) {
	t.Helper()
	prev := auth.ClusterProxySecret()
	auth.SetClusterProxySecret("between-managers")
	t.Cleanup(func() { auth.SetClusterProxySecret(prev) })
	r.Header.Set("X-SFPanel-Internal-Proxy-V2", auth.SignProxyRequestV2(r.Method, r.URL.RequestURI()))
}

// A recovery code signs its owner in on every manager: one that is not the
// leader has the leader cross it off.
func TestARecoveryCodeIsTakenByTheLeader(t *testing.T) {
	mgr := oneNodeCluster(t)
	leader := &Handler{DB: openTestDB(t), ClusterMgr: mgr}
	if err := mgr.SetAccount(cluster.AdminAccount{Username: "alice", Password: "x", TOTPSecret: "s"}); err != nil {
		t.Fatal(err)
	}
	codes, hashes, err := generateRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetRecoveryCodes("alice", hashes); err != nil {
		t.Fatal(err)
	}

	// The route between managers takes a code once.
	take := func(h *Handler, hash string, internal bool) (int, bool) {
		body, _ := json.Marshal(recoveryTake{Username: "alice", Hash: hash})
		c, rec := asking("alice", "", string(body))
		if internal {
			signInternal(t, c.Request())
		}
		if err := h.TakeRecoveryCode(c); err != nil {
			t.Fatal(err)
		}
		var out struct {
			Data struct {
				Taken bool `json:"taken"`
			} `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out.Data.Taken
	}
	if code, _ := take(leader, hashes[0], false); code != http.StatusForbidden {
		t.Errorf("a browser's own request: %d, want 403", code)
	}
	if code, taken := take(leader, hashes[0], true); code != http.StatusOK || !taken {
		t.Errorf("a manager's request: %d taken=%v, want 200 true", code, taken)
	}
	if _, taken := take(leader, hashes[0], true); taken {
		t.Error("the same code was taken twice")
	}
	if left := len(mgr.GetRecoveryCodes("alice")); left != recoveryCodeCount-1 {
		t.Errorf("%d codes left, want %d", left, recoveryCodeCount-1)
	}

	// The follower's side: it is sent the hash and believes the answer.
	follower := &Handler{}
	var sent string
	follower.askLeaderForCode = func(_ context.Context, _, hash string) (bool, error) { sent = hash; return true, nil }
	if ok, err := follower.recoveryFromLeader(context.Background(), "alice", hashRecoveryCode(codes[1])); err != nil || !ok {
		t.Errorf("taken by the leader: ok=%v err=%v", ok, err)
	}
	if sent != hashes[1] || strings.Contains(sent, codes[1]) {
		t.Errorf("the leader was sent %q, want the code's hash", sent)
	}
	follower.askLeaderForCode = func(context.Context, string, string) (bool, error) { return false, errors.New("unreachable") }
	_, err = follower.recoveryFromLeader(context.Background(), "alice", hashes[1])
	var needs *recoveryNeedsLeader
	if !errors.As(err, &needs) {
		t.Errorf("an unreachable leader: err = %v, want recoveryNeedsLeader", err)
	}
}
