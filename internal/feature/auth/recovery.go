package featureauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/middleware"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/cluster"
)

const recoveryCodeCount = 10

// recoveryCodeAlphabet excludes ambiguous characters (0/o, 1/i/l) so operators
// can read codes off a printout without transcription errors.
const recoveryCodeAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// generateRecoveryCodes returns recoveryCodeCount fresh codes (shown to the
// operator once) plus their hashes (what we store). Each code is two 5-char
// groups joined by a hyphen, ~49 bits of entropy.
func generateRecoveryCodes() (plaintext, hashes []string, err error) {
	plaintext = make([]string, recoveryCodeCount)
	hashes = make([]string, recoveryCodeCount)
	for i := 0; i < recoveryCodeCount; i++ {
		raw := make([]byte, 10)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		var sb strings.Builder
		for j, b := range raw {
			if j == 5 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryCodeAlphabet[int(b)%len(recoveryCodeAlphabet)])
		}
		code := sb.String()
		plaintext[i] = code
		hashes[i] = hashRecoveryCode(code)
	}
	return plaintext, hashes, nil
}

// normalizeRecoveryCode strips formatting so "ABCDE-FGHIJ", "abcde fghij" and
// "abcdefghij" all hash identically.
func normalizeRecoveryCode(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, "-", "")
	code = strings.ReplaceAll(code, " ", "")
	return code
}

// hashRecoveryCode hashes a code for storage. Recovery codes are high-entropy
// (unlike user passwords), so a fast SHA-256 is sufficient and avoids a slow
// bcrypt comparison per code on the login path.
func hashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeRecoveryCode(code)))
	return hex.EncodeToString(sum[:])
}

// loadRecoveryCodes returns the stored hashes and whether the account is
// cluster-replicated (so persistRecoveryCodes writes back to the same store).
func (h *Handler) loadRecoveryCodes(username string) (hashes []string, fromCluster bool, err error) {
	if acct := h.getClusterAccount(username); acct != nil {
		if mgr := h.getClusterMgr(); mgr != nil {
			return mgr.GetRecoveryCodes(username), true, nil
		}
		return nil, true, nil
	}
	var raw sql.NullString
	if err := h.DB.QueryRow("SELECT recovery_codes FROM admin WHERE username = ?", username).Scan(&raw); err != nil {
		return nil, false, err
	}
	if raw.Valid && raw.String != "" {
		_ = json.Unmarshal([]byte(raw.String), &hashes)
	}
	return hashes, false, nil
}

// persistRecoveryCodes writes the hash list back. Cluster accounts replicate via
// Raft (leader-only — followers get ErrNotLeader); local accounts UPDATE the
// admin row.
func (h *Handler) persistRecoveryCodes(username string, hashes []string, fromCluster bool) error {
	if fromCluster {
		mgr := h.getClusterMgr()
		if mgr == nil {
			return errors.New("cluster account requires an active cluster manager")
		}
		return mgr.SetRecoveryCodes(username, hashes)
	}
	var val interface{}
	if len(hashes) > 0 {
		b, err := json.Marshal(hashes)
		if err != nil {
			return err
		}
		val = string(b)
	}
	_, err := h.DB.Exec("UPDATE admin SET recovery_codes = ? WHERE username = ?", val, username)
	return err
}

// recoveryNeedsLeader is why a code could not be taken: only the leader can
// change the list, and it could not be asked.
type recoveryNeedsLeader struct {
	leader string // its name, "" when there is none
	err    error
}

func (e *recoveryNeedsLeader) Error() string { return "recovery code: leader: " + e.err.Error() }
func (e *recoveryNeedsLeader) Unwrap() error { return e.err }

// consumeRecoveryCode takes code out of the account's list and reports whether
// it was there. Of a cluster account the list is the cluster's, which only the
// leader writes: on any other manager the leader takes it out, so that a code
// signs its owner in wherever they are — with the phone gone, and the leader
// moving at every update, "sign in on the leader" was one wall more.
func (h *Handler) consumeRecoveryCode(ctx context.Context, username, code string) (bool, error) {
	target := hashRecoveryCode(code)
	hashes, fromCluster, err := h.loadRecoveryCodes(username)
	if err != nil {
		return false, err
	}
	if indexOfHash(hashes, target) < 0 {
		return false, nil
	}
	taken, err := h.takeRecoveryHash(username, target)
	if fromCluster && errors.Is(err, cluster.ErrNotLeader) {
		return h.recoveryFromLeader(ctx, username, target)
	}
	return taken, err
}

// takeRecoveryHash removes one hash from the list where it is kept. Reading
// and writing the list is one step: two sign-ins with the same code at once
// both found it there.
func (h *Handler) takeRecoveryHash(username, target string) (bool, error) {
	h.recoveryMu.Lock()
	defer h.recoveryMu.Unlock()
	hashes, fromCluster, err := h.loadRecoveryCodes(username)
	if err != nil {
		return false, err
	}
	idx := indexOfHash(hashes, target)
	if idx < 0 {
		return false, nil
	}
	remaining := make([]string, 0, len(hashes)-1)
	remaining = append(remaining, hashes[:idx]...)
	remaining = append(remaining, hashes[idx+1:]...)
	if err := h.persistRecoveryCodes(username, remaining, fromCluster); err != nil {
		return false, err
	}
	return true, nil
}

func indexOfHash(hashes []string, target string) int {
	for i, hh := range hashes {
		if subtle.ConstantTimeCompare([]byte(hh), []byte(target)) == 1 {
			return i
		}
	}
	return -1
}

// recoveryFromLeader has the leader take the code out of the list. It is sent
// the hash, which is what the list holds and signs nobody in.
func (h *Handler) recoveryFromLeader(ctx context.Context, username, hash string) (bool, error) {
	ask := h.askLeaderForCode
	name := ""
	if ask == nil {
		mgr := h.getClusterMgr()
		if mgr == nil {
			return false, &recoveryNeedsLeader{err: cluster.ErrNotLeader}
		}
		leader := mgr.LeaderNode()
		if leader == nil {
			return false, &recoveryNeedsLeader{err: cluster.ErrNotLeader}
		}
		name = leader.Name
		ask = func(ctx context.Context, username, hash string) (bool, error) {
			body, err := json.Marshal(recoveryTake{Username: username, Hash: hash})
			if err != nil {
				return false, err
			}
			status, answer, err := mgr.ProxyToNode(ctx, leader.ID, http.MethodPost, "/api/v1/auth/2fa/recovery/take", body, username)
			if err != nil {
				return false, err
			}
			var out struct {
				Data struct {
					Taken bool `json:"taken"`
				} `json:"data"`
			}
			if status != http.StatusOK {
				return false, fmt.Errorf("the leader answered HTTP %d", status)
			}
			if err := json.Unmarshal(answer, &out); err != nil {
				return false, err
			}
			return out.Data.Taken, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	taken, err := ask(ctx, username, hash)
	if err != nil {
		slog.Warn("the leader could not be asked to take a recovery code", "component", "auth", "username", username, "leader", name, "error", err)
		return false, &recoveryNeedsLeader{leader: name, err: err}
	}
	return taken, nil
}

type recoveryTake struct {
	Username string `json:"username"`
	Hash     string `json:"hash"`
}

// TakeRecoveryCode (POST /auth/2fa/recovery/take) takes a recovery code out of
// the cluster's list for the manager its owner is signing in on. Between
// managers only: what the browser sends is the code, to /auth/login.
func (h *Handler) TakeRecoveryCode(c echo.Context) error {
	if !auth.IsInternalProxyRequest(c.Request()) {
		return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "This address is for the cluster's managers")
	}
	var req recoveryTake
	if err := c.Bind(&req); err != nil || req.Username == "" || req.Hash == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}
	taken, err := h.takeRecoveryHash(req.Username, req.Hash)
	if errors.Is(err, cluster.ErrNotLeader) {
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrRecoveryNeedsLeader, "This manager is not the leader any more")
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Recovery code check failed")
	}
	h.recordSecurityEvent(c, "recovery_code_taken", map[bool]string{true: "success", false: "not_found"}[taken], http.StatusOK)
	return response.OK(c, map[string]bool{"taken": taken})
}

// RegenerateRecoveryCodes generates a fresh set of recovery codes (invalidating
// any previous set), requiring 2FA to be enabled first. Returns the plaintext
// codes once — they are not retrievable afterwards.
// POST /auth/2fa/recovery
func (h *Handler) RegenerateRecoveryCodes(c echo.Context) error {
	// Cluster admin recovery codes replicate via Raft, so only the leader can
	// Apply. Followers forward the whole request to the leader.
	if handled, err := middleware.ProxyToLeader(c, h.getClusterMgr()); handled {
		return err
	}

	username, _ := c.Get("username").(string)
	if username == "" {
		return response.Fail(c, http.StatusUnauthorized, response.ErrMissingToken, "No authenticated user")
	}

	_, totpSecret, fromCluster, err := h.loadAdminAccount(username)
	if errors.Is(err, sql.ErrNoRows) {
		return response.Fail(c, http.StatusNotFound, response.ErrUserNotFound, "User not found")
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	if totpSecret == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest,
			"Enable 2FA before generating recovery codes")
	}

	plaintext, hashes, err := generateRecoveryCodes()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, "Failed to generate codes")
	}
	if err := h.persistRecoveryCodes(username, hashes, fromCluster); err != nil {
		return h.failClusterPersist(c, err)
	}

	h.recordSecurityEvent(c, "2fa_recovery_regenerate", "success", http.StatusOK)
	return response.OK(c, map[string]interface{}{"codes": plaintext})
}

// GetRecoveryStatus reports whether recovery codes exist and how many remain.
// GET /auth/2fa/recovery/status
func (h *Handler) GetRecoveryStatus(c echo.Context) error {
	username, _ := c.Get("username").(string)
	if username == "" {
		return response.Fail(c, http.StatusUnauthorized, response.ErrMissingToken, "No authenticated user")
	}
	hashes, _, err := h.loadRecoveryCodes(username)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	return response.OK(c, map[string]interface{}{
		"generated": len(hashes) > 0,
		"remaining": len(hashes),
	})
}
