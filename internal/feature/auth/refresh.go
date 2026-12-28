package featureauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"github.com/svrforum/SFPanel/internal/cluster"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/common/safe"
)

// refreshTokenLifetime is how long a refresh token is valid before it must
// be re-issued by re-authenticating. 7 days is the conventional balance —
// long enough to keep "stay signed in" feeling stable, short enough that a
// stolen token isn't permanent.
const refreshTokenLifetime = 7 * 24 * time.Hour

// refreshTokenBytes is the entropy of the opaque token before hex-encoding.
// 32 bytes (256 bits) matches the sha256 hash size.
const refreshTokenBytes = 32

// generateAccessToken is the seam Refresh uses to mint the access JWT. A
// package var (instead of calling auth.GenerateSessionToken directly) so tests can
// inject a forced failure and exercise the rotation rollback path. The only
// input GenerateToken refuses is an empty key (auth.ErrEmptyJWTKey), and that
// key is process-wide (auth.SetJWTSecret), so the seam is the narrower way to
// make signing alone fail.
var generateAccessToken = auth.GenerateSessionToken

// issueRefreshToken creates a new opaque refresh token, persists its hash
// against the username with a fresh family_id, and returns the raw token to
// the client, with that family. Each login starts a new family — rotations within that family
// share the family_id so theft detection can revoke the whole chain.
func issueRefreshToken(db *sql.DB, username string) (token, family string, err error) {
	raw := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	tok := hex.EncodeToString(raw)
	hash := sha256.Sum256([]byte(tok))
	hashHex := hex.EncodeToString(hash[:])

	familyID, err := newFamilyID()
	if err != nil {
		return "", "", err
	}

	_, err = db.Exec(
		`INSERT INTO refresh_tokens (token_hash, username, family_id, expires_at) VALUES (?, ?, ?, ?)`,
		hashHex, username, familyID, time.Now().Add(refreshTokenLifetime).UTC().Format(time.RFC3339),
	)
	if err != nil {
		return "", "", fmt.Errorf("persist refresh token: %w", err)
	}
	return tok, familyID, nil
}

// newFamilyID returns a 32-hex-char random identifier used to group all
// refresh tokens issued from a single login chain.
func newFamilyID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate family id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// rotateRefreshToken validates a refresh token, deletes it, and issues a
// fresh pair (access JWT + new refresh token). Atomic via tx so a partial
// failure doesn't leave the user holding an unusable token.
//
// Returns ErrInvalidRefreshToken when the token doesn't exist or is expired.
func (h *Handler) Refresh(c echo.Context) error {
	// Prefer the httpOnly cookie. Fall back to the JSON body for older
	// clients that haven't picked up the cookie-based flow yet.
	var refreshTokenRaw string
	if cookie, err := c.Request().Cookie(auth.RefreshCookieName); err == nil && cookie.Value != "" {
		refreshTokenRaw = cookie.Value
	} else {
		var req struct {
			RefreshToken string `json:"refresh_token"`
		}
		if err := c.Bind(&req); err == nil {
			refreshTokenRaw = req.RefreshToken
		}
	}
	if refreshTokenRaw == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Missing refresh_token")
	}

	hash := sha256.Sum256([]byte(refreshTokenRaw))
	hashHex := hex.EncodeToString(hash[:])

	// Serialize rotations so concurrent refreshes of the same token can't
	// read-then-write-collide under WAL (see Handler.refreshMu).
	h.refreshMu.Lock()
	defer h.refreshMu.Unlock()

	tx, err := h.DB.Begin()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	defer tx.Rollback()

	var username, expiresStr, familyID string
	var consumedAt sql.NullString
	err = tx.QueryRow(
		`SELECT username, expires_at, family_id, consumed_at FROM refresh_tokens WHERE token_hash = ?`,
		hashHex,
	).Scan(&username, &expiresStr, &familyID, &consumedAt)
	if err == sql.ErrNoRows {
		return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidToken, "Invalid refresh token")
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}

	// OWASP token-reuse detection: a refresh attempt against a tombstone
	// (already-consumed) row means somebody is replaying a token that the
	// legitimate client has already rotated away from. Treat this as theft
	// and revoke every token in the family so the attacker's chain dies.
	if consumedAt.Valid {
		if familyID != "" {
			if _, dbErr := tx.Exec(`DELETE FROM refresh_tokens WHERE family_id = ?`, familyID); dbErr != nil {
				slog.Error("refresh token reuse detected but family revoke DELETE failed",
					"username", username, "family_id", familyID, "error", dbErr)
			}
		} else {
			if _, dbErr := tx.Exec(`DELETE FROM refresh_tokens WHERE username = ?`, username); dbErr != nil {
				slog.Error("refresh token reuse detected but per-user revoke DELETE failed",
					"username", username, "error", dbErr)
			}
		}
		if commitErr := tx.Commit(); commitErr != nil {
			// Critical: revoke didn't persist. Surface a 500 so the attacker
			// doesn't see "Session revoked" while their stolen token chain
			// stays alive in the DB. Operator can rotate the secret manually.
			slog.Error("refresh token reuse detected but commit failed",
				"username", username, "family_id", familyID, "error", commitErr)
			return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
		}
		slog.Warn("refresh token reuse detected — revoked family",
			"username", username, "family_id", familyID)
		return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidToken, "Session revoked")
	}

	expiresAt, parseErr := time.Parse(time.RFC3339, expiresStr)
	if parseErr != nil || time.Now().After(expiresAt) {
		// Expired — drop and reject. Commit failure here is not security-
		// critical (the row would still expire on the retention pass) but
		// is worth logging so a chronic DB outage doesn't go unnoticed.
		if _, dbErr := tx.Exec(`DELETE FROM refresh_tokens WHERE token_hash = ?`, hashHex); dbErr != nil {
			slog.Warn("expired refresh token DELETE failed", "username", username, "error", dbErr)
		}
		if commitErr := tx.Commit(); commitErr != nil {
			slog.Warn("expired refresh token commit failed", "username", username, "error", commitErr)
		}
		return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidToken, "Refresh token expired")
	}

	// Verify the user still exists. If the admin account was deleted (rare
	// but possible during cluster account ops), the refresh chain dies.
	// Match the Login path's lookup order: cluster FSM first (cluster-only
	// accounts live there and never reach the local admin table), then local
	// DB. Without the FSM fallback, every refresh on a cluster-only admin
	// hits "User no longer exists" and bricks the session.
	if h.getClusterAccount(username) == nil {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM admin WHERE username = ?`, username).Scan(&exists); err != nil || exists == 0 {
			if _, dbErr := tx.Exec(`DELETE FROM refresh_tokens WHERE token_hash = ?`, hashHex); dbErr != nil {
				slog.Warn("user-missing refresh DELETE failed", "username", username, "error", dbErr)
			}
			if commitErr := tx.Commit(); commitErr != nil {
				slog.Warn("user-missing refresh commit failed", "username", username, "error", commitErr)
			}
			return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidToken, "User no longer exists")
		}
	}

	// Backward-compat: rows created before migration 24 carry family_id=''.
	// Treat them as their own family by allocating one on first rotation.
	if familyID == "" {
		fid, fErr := newFamilyID()
		if fErr != nil {
			return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, "rand failed")
		}
		familyID = fid
	}

	// Issue access JWT BEFORE the rotation writes. Doing this first means a
	// signer failure rolls back automatically (no UPDATE/INSERT has run, the
	// deferred tx.Rollback() handles cleanup), so the old refresh token
	// stays valid for a client retry instead of being consumed and tripping
	// the family-revoke path above on the next request.
	accessExpiry := h.tokenExpiry()
	accessTok, err := generateAccessToken(username, familyID, auth.JWTSecret(), accessExpiry)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, "Failed to issue access token")
	}

	// Rotate: tombstone the consumed token (so a later replay triggers theft
	// detection above) and mint a fresh one in the same family.
	if _, err := tx.Exec(
		`UPDATE refresh_tokens SET consumed_at = ? WHERE token_hash = ?`,
		time.Now().UTC().Format(time.RFC3339), hashHex,
	); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}

	// Mint new refresh token within the tx so a Commit failure doesn't leave
	// the new token persisted while the old one is gone.
	newRaw := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(newRaw); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, "rand failed")
	}
	newTok := hex.EncodeToString(newRaw)
	newHash := sha256.Sum256([]byte(newTok))
	newHashHex := hex.EncodeToString(newHash[:])
	if _, err := tx.Exec(
		`INSERT INTO refresh_tokens (token_hash, username, family_id, expires_at) VALUES (?, ?, ?, ?)`,
		newHashHex, username, familyID, time.Now().Add(refreshTokenLifetime).UTC().Format(time.RFC3339),
	); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}

	if err := tx.Commit(); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}

	h.sessionRefreshed(c, username, familyID)

	// Refresh the cookies on rotation so the cookie always carries the
	// latest refresh token; older cookie-based clients otherwise keep
	// presenting the now-consumed value and would trigger theft detection
	// on next call.
	h.writeAuthCookies(c, newTok)

	return response.OK(c, map[string]interface{}{
		"token":         accessTok,
		"refresh_token": newTok,
		"expires_in":    int(accessExpiry.Seconds()),
	})
}

// revokeOtherSessions deletes every refresh-token row for username on THIS
// node except the rotation family of the refresh token presented in the
// current request's cookie — a browser operator who just rotated a credential
// keeps their own session (the SPA does not force re-login after a password
// change), while every other, possibly stolen, chain dies immediately.
//
// Three deliberate limitations:
//   - Access JWTs already issued are refused from the change on, on every
//     node (CredentialEpoch). The session that asked gets a new one from its
//     kept refresh token on its next request.
//   - In cluster mode refresh tokens are per-node local state, so only this
//     node's rows are cleared here (when a follower proxied the credential
//     change to the leader, "this node" is the leader). The other nodes
//     clear theirs when the change reaches them: see CredentialChanged.
//   - The Tauri desktop client authenticates Bearer-only with no cookies
//     (its webview can't read the API-origin cookie), so it hits the
//     fail-secure branch below and ALL of its sessions — including the
//     current one — are revoked. The user is forced to re-login once the
//     access JWT expires. This is acceptable (revoking every session on a
//     password change is a defensible security posture) but is an asymmetry
//     vs the browser path; seamless desktop session retention would require
//     the client to present its refresh token on the credential-change call.
//
// Best-effort: the credential change has already persisted by the time this
// runs, so a failure here is logged rather than turned into an error response.
func revokeOtherSessions(c echo.Context, db *sql.DB, username string) {
	keepHash, keepFamily := "", ""
	if cookie, err := c.Request().Cookie(auth.RefreshCookieName); err == nil && cookie.Value != "" {
		sum := sha256.Sum256([]byte(cookie.Value))
		keepHash = hex.EncodeToString(sum[:])
		var fid string
		if err := db.QueryRow(
			`SELECT family_id FROM refresh_tokens WHERE token_hash = ? AND username = ?`,
			keepHash, username,
		).Scan(&fid); err == nil {
			keepFamily = fid
		} else {
			// Cookie token unknown on this node (proxied request, stale
			// cookie, DB error) — fail secure and revoke everything.
			keepHash = ""
		}
	}

	endLiveExcept(username, keepFamily)
	var res sql.Result
	var err error
	switch {
	case keepFamily != "":
		res, err = db.Exec(`DELETE FROM refresh_tokens WHERE username = ? AND family_id != ?`, username, keepFamily)
	case keepHash != "":
		// Pre-migration-24 legacy row (family_id=''): spare just the
		// presented token instead of the empty family.
		res, err = db.Exec(`DELETE FROM refresh_tokens WHERE username = ? AND token_hash != ?`, username, keepHash)
	default:
		res, err = db.Exec(`DELETE FROM refresh_tokens WHERE username = ?`, username)
	}
	if err != nil {
		slog.Error("refresh session revocation after credential change failed",
			"username", username, "error", err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		slog.Info("revoked refresh sessions after credential change",
			"username", username, "revoked", n, "kept_own_session", keepHash != "" || keepFamily != "")
	}
}

// MintWSTicket issues a single-use 60s ticket for the calling user. The JS
// client trades the long-lived JWT for a ticket right before opening a
// WebSocket so the JWT itself never appears in the URL — that would land it
// in browser history, Referer headers, and reverse-proxy access logs.
func (h *Handler) MintWSTicket(c echo.Context) error {
	username, _ := c.Get("username").(string)
	if username == "" {
		return response.Fail(c, http.StatusUnauthorized, response.ErrMissingToken, "no username in context")
	}
	session, _ := c.Get("session").(string)
	ticket := auth.MintWSTicket(username, session)
	if ticket == "" {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, "Failed to issue ticket")
	}
	return response.OK(c, map[string]interface{}{
		"ticket":     ticket,
		"expires_in": 60,
	})
}

// tokenExpiry parses cfg.Auth.TokenExpiry, defaulting to 24h on parse error
// (matching the Login handler's behavior).
func (h *Handler) tokenExpiry() time.Duration {
	const defaultExpiry = 24 * time.Hour
	if h.Config == nil || h.Config.Auth.TokenExpiry == "" {
		return defaultExpiry
	}
	d, err := time.ParseDuration(h.Config.Auth.TokenExpiry)
	if err != nil || d <= 0 {
		return defaultExpiry
	}
	return d
}

// StartRefreshTokenRetention prunes expired refresh tokens on a 1h tick.
// Same shape as the audit/alert retention starters in the cmd/sfpanel
// boot sequence.
func StartRefreshTokenRetention(ctx context.Context, db *sql.DB) {
	safe.Go("auth-refresh-retention", func() {
		pruneRefreshTokens(db)
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruneRefreshTokens(db)
			}
		}
	})
}

func pruneRefreshTokens(db *sql.DB) {
	// Drop expired tokens AND consumed tombstones older than the rotation
	// grace window. The 24h tombstone retention is long enough to catch a
	// realistic replay (browser tab put to sleep, then resumed) without
	// growing the table indefinitely.
	cutoff := time.Now().UTC()
	if _, err := db.Exec(
		`DELETE FROM refresh_tokens WHERE expires_at < ? OR (consumed_at IS NOT NULL AND consumed_at < ?)`,
		cutoff.Format(time.RFC3339),
		cutoff.Add(-24*time.Hour).Format(time.RFC3339),
	); err != nil {
		slog.Warn("refresh token retention prune failed", "error", err)
	}
	if _, err := db.Exec(`DELETE FROM login_sessions WHERE COALESCE(ended_at, last_seen_at) < ? AND family_id NOT IN (SELECT family_id FROM refresh_tokens)`,
		stamp(cutoff.Add(-endedKept))); err != nil {
		slog.Warn("login retention prune failed", "component", "auth", "error", err)
	}
}

// CredentialChanged ends username's sessions on this node when the account's
// password or 2FA secret was changed through another node. Refresh tokens are
// rows in each node's own database: the node that served the change revoked
// its own, and without this a session held on any other manager — a stolen
// one included, which is why the password was changed — went on refreshing
// for as long as its token lived.
//
// The node that served the change gets its own proposal back as well. It has
// already revoked, keeping the session that asked, so that one is skipped.
// A browser that asked for the change through this node, for the leader to
// serve, keeps its session too (asking_session.go). Every other one signs in
// again: this node cannot tell it from a stolen one.
func (h *Handler) CredentialChanged(acct cluster.AdminAccount) {
	if own, ok := h.ownCredential.Load(acct.Username); ok && own == acct.Password+"\x00"+acct.TOTPSecret {
		return
	}
	if h.DB == nil {
		return
	}
	h.refreshMu.Lock()
	defer h.refreshMu.Unlock()
	keep := h.asking.keep(acct.Username, time.Now())
	endLiveExcept(acct.Username, keep...)
	except, args := notIn(keep)
	res, err := h.DB.Exec(`DELETE FROM refresh_tokens WHERE username = ?`+except, append([]any{acct.Username}, args...)...)
	if err != nil {
		slog.Error("refresh session revocation after a credential change on another node failed",
			"component", "auth", "username", acct.Username, "error", err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		slog.Info("revoked refresh sessions after a credential change on another node",
			"component", "auth", "username", acct.Username, "count", n)
	}
}

// CredentialEpoch is username's credential epoch (auth.SetCredentialEpoch): a
// number that grows with every change of the password or the two-factor
// secret. An account the cluster holds takes the cluster's, the same on every
// node; otherwise it is this node's own row.
func (h *Handler) CredentialEpoch(username string) int64 {
	if acct := h.getClusterAccount(username); acct != nil {
		return acct.CredentialsAt
	}
	return h.localCredentialEpoch(username)
}

func (h *Handler) localCredentialEpoch(username string) int64 {
	if at, ok := h.localEpoch.Load(username); ok {
		return at.(int64)
	}
	if h.DB == nil {
		return 0
	}
	var v int64
	// A username with no row (the CLI's own) is remembered as 0 too.
	_ = h.DB.QueryRow("SELECT credentials_at FROM admin WHERE username = ?", username).Scan(&v)
	at, _ := h.localEpoch.LoadOrStore(username, v)
	return at.(int64)
}
