package featureauth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/common/safe"
	"github.com/svrforum/SFPanel/internal/config"
	sfdb "github.com/svrforum/SFPanel/internal/db"
)

type loginAttempt struct {
	mu           sync.Mutex
	count        int
	firstAt      time.Time
	blockedUntil time.Time
}

var loginAttempts sync.Map

var setupLimiter = struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}{attempts: make(map[string][]time.Time)}

const (
	rateLimitMaxAttempts   = 5
	rateLimitWindow        = 60 * time.Second
	rateLimitBlockDuration = 5 * time.Minute
)

type Handler struct {
	DB     *sql.DB
	Config *config.Config
	// refreshMu serializes refresh-token rotations. The rotation reads the
	// token row then writes (tombstone + new row); under WAL with multiple
	// open connections two concurrent rotations of the same token can both
	// read the un-consumed row then collide on the write with
	// SQLITE_BUSY_SNAPSHOT (which busy_timeout cannot resolve), surfacing a
	// spurious 500. The rotation is a sub-millisecond, low-frequency path, so
	// a process-wide mutex serializes it cleanly: the loser then observes the
	// tombstone and takes the normal token-reuse path instead of deadlocking.
	refreshMu sync.Mutex
	// ownCredential is, by username, the credential this node last proposed
	// to the cluster. See CredentialChanged.
	ownCredential sync.Map
	// asking holds the sessions that are asking the leader for a credential
	// change; toLeader is middleware.ProxyToLeader, a seam for tests.
	asking   askingSessions
	toLeader func(echo.Context) (bool, error)
	// recoveryMu makes taking a recovery code out of the list one step.
	recoveryMu sync.Mutex
	// askLeaderForCode is a seam for tests; see recoveryFromLeader.
	askLeaderForCode func(ctx context.Context, username, hash string) (taken bool, err error)
	// localEpoch caches, by username, the admin row's credentials_at: every
	// token issued or checked asks for it. See CredentialEpoch.
	localEpoch sync.Map
	// ended holds the logins signed out here, seen when each was last written
	// down as used. See devices.go.
	ended, seen sync.Map
	endedOnce   sync.Once
	clusterMu   sync.RWMutex
	ClusterMgr  *cluster.Manager // nil when cluster not active
	// AuditWriter serializes security-event INSERTs onto the shared
	// background drain. Nil-safe: insertSecurityAuditRow falls back to a
	// direct synchronous INSERT (preserving today's behavior) so tests
	// that construct Handler{} bare don't deadlock waiting for an async
	// drain that was never started.
	AuditWriter *sfdb.AsyncWriter
	// ClusterAccountsFn is a test-only seam for clusterHasAdmin: tests inject
	// a stub here so they can simulate "FSM holds an admin" without spinning
	// up Raft. Production code MUST NOT set this — the real path consults the
	// cluster manager.
	ClusterAccountsFn func() map[string]*cluster.AdminAccount
}

// SetClusterMgr updates the cluster manager reference at runtime.
// Called when a node joins or initializes a cluster while the server is running.
func (h *Handler) SetClusterMgr(m *cluster.Manager) {
	h.clusterMu.Lock()
	defer h.clusterMu.Unlock()
	h.ClusterMgr = m
	m.SetOnCredentialChange(h.CredentialChanged)
}

func (h *Handler) getClusterMgr() *cluster.Manager {
	h.clusterMu.RLock()
	defer h.clusterMu.RUnlock()
	return h.ClusterMgr
}

// clusterHasAdmin reports whether the cluster FSM already holds at least one
// admin account. Used by /auth/setup to refuse a bootstrap attempt on a node
// that joined an existing cluster (its local admin table is empty but the
// cluster's authoritative state is not). Returns false when cluster mode is
// disabled or the manager has no raft yet — single-node installs take this
// branch on every call.
func (h *Handler) clusterHasAdmin() bool {
	if h.ClusterAccountsFn != nil {
		return len(h.ClusterAccountsFn()) > 0
	}
	mgr := h.getClusterMgr()
	if mgr == nil {
		return false
	}
	return len(mgr.GetAccounts()) > 0
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	TOTPCode string `json:"totp_code"`
	// RecoveryCode, when set, is used in place of TOTPCode: a one-time 2FA
	// recovery code for operators who lost their authenticator. Consumed on use.
	RecoveryCode string `json:"recovery_code"`
}

type setup2FAResponse struct {
	Secret string `json:"secret"`
	URL    string `json:"url"`
}

type verify2FARequest struct {
	Secret string `json:"secret"`
	Code   string `json:"code"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type setupAdminRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *Handler) Login(c echo.Context) error {
	ip := c.RealIP()

	var req loginRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if req.Username == "" || req.Password == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Username and password are required")
	}
	// Bound the size of credential fields so a multi-megabyte payload can't
	// stretch the bcrypt verifier or exhaust memory before the rate limit
	// even fires. Bcrypt itself caps at 72 bytes; longer passwords are
	// silently truncated, which is fine.
	if !validCredentialBounds(req.Username, req.Password, req.TOTPCode) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Credential field exceeds bounds")
	}

	// Atomically check rate limit and pre-increment before expensive bcrypt check.
	// This prevents concurrent requests from bypassing the limiter.
	if blocked := preRecordLoginAttempt(ip); blocked {
		return response.Fail(c, http.StatusTooManyRequests, response.ErrRateLimited, "Too many login attempts. Try again later.")
	}

	var passwordHash string
	var totpSecretStr string

	// Try cluster FSM first, fallback to local DB
	if acct := h.getClusterAccount(req.Username); acct != nil {
		passwordHash = acct.Password
		totpSecretStr = acct.TOTPSecret
	} else {
		var totpSecret sql.NullString
		err := h.DB.QueryRow(
			"SELECT id, password, totp_secret FROM admin WHERE username = ?",
			req.Username,
		).Scan(new(int), &passwordHash, &totpSecret)
		if err == sql.ErrNoRows {
			// Record the failure so credential-spray / username-enumeration
			// against nonexistent accounts leaves an audit trail too (the
			// invalid-password branch already records one). Only the username
			// is stored, never the password.
			h.recordLoginEvent(req.Username, ip, http.StatusUnauthorized, "unknown_user")
			return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidCredentials, "Invalid username or password")
		}
		if err != nil {
			return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
		}
		if totpSecret.Valid {
			totpSecretStr = totpSecret.String
		}
	}

	if !auth.CheckPassword(req.Password, passwordHash) {
		h.recordLoginEvent(req.Username, ip, http.StatusUnauthorized, "invalid_password")
		return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidCredentials, "Invalid username or password")
	}

	if totpSecretStr != "" {
		switch {
		case req.RecoveryCode != "":
			// Recovery-code path for a lost authenticator. Bound the input so a
			// huge body can't reach the hash/consume path.
			if len(req.RecoveryCode) > 64 {
				h.recordLoginEvent(req.Username, ip, http.StatusUnauthorized, "invalid_recovery")
				return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidTOTP, "Invalid recovery code")
			}
			ok, cErr := h.consumeRecoveryCode(c.Request().Context(), req.Username, req.RecoveryCode)
			if cErr != nil {
				var needs *recoveryNeedsLeader
				if errors.As(cErr, &needs) {
					// Only the leader can take the code out of the list, and it did
					// not answer or is too old to be asked. Letting the code through
					// without that would let it be used again.
					return response.FailWith(c, http.StatusServiceUnavailable, response.ErrRecoveryNeedsLeader,
						"The recovery code can only be used on the cluster's leader right now", map[string]string{"name": needs.leader})
				}
				return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Recovery code check failed")
			}
			if !ok {
				h.recordLoginEvent(req.Username, ip, http.StatusUnauthorized, "invalid_recovery")
				return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidTOTP, "Invalid recovery code")
			}
			// Consumed — fall through to token issuance.
		case req.TOTPCode == "":
			return response.Fail(c, http.StatusBadRequest, response.ErrTOTPRequired, "2FA code is required")
		case !auth.ValidateCode(totpSecretStr, req.TOTPCode):
			// preRecordLoginAttempt already counted this attempt; no additional recordFailedLogin
			// to avoid double-counting (which would lock out after ~3 TOTP fumbles instead of 5)
			h.recordLoginEvent(req.Username, ip, http.StatusUnauthorized, "invalid_totp")
			return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidTOTP, "Invalid 2FA code")
		}
	}

	expiry, err := time.ParseDuration(h.Config.Auth.TokenExpiry)
	if err != nil {
		expiry = 24 * time.Hour
	}

	// Issue a refresh token alongside the access JWT. Failure here only
	// disables silent re-auth — the access token still works, so the user
	// just has to log in again when it expires. Logged for diagnostics.
	refreshTok, session, refreshErr := h.startSession(c, req.Username)
	if refreshErr != nil {
		slog.Warn("refresh token issuance failed", "username", req.Username, "error", refreshErr)
	}

	token, err := auth.GenerateSessionToken(req.Username, session, auth.JWTSecret(), expiry)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrTokenError, "Failed to generate token")
	}

	// Plant the refresh token in an httpOnly+SameSite=Strict cookie so XSS
	// can't reach it from JS. Also issue a CSRF token (JS-readable cookie)
	// that the client must echo via X-CSRF-Token on state-changing requests.
	h.writeAuthCookies(c, refreshTok)

	loginAttempts.Delete(ip)
	h.recordLoginEvent(req.Username, ip, http.StatusOK, "success")
	return response.OK(c, map[string]interface{}{
		"token":         token,
		"refresh_token": refreshTok,
		"expires_in":    int(expiry.Seconds()),
	})
}

// writeAuthCookies sets the refresh + CSRF cookies on the response. Centralised
// so Login, Setup, and Refresh produce identical cookies. Secure flag is
// derived from the request scheme (works on both plain HTTP and TLS-fronted
// deployments).
func (h *Handler) writeAuthCookies(c echo.Context, refreshTok string) {
	if refreshTok == "" {
		return
	}
	secure := auth.IsSecureRequest(c.Request())
	w := c.Response().Writer
	auth.SetRefreshCookie(w, refreshTok, 7*24*time.Hour, secure)
	if csrf := auth.GenerateCSRFToken(); csrf != "" {
		auth.SetCSRFCookie(w, csrf, 7*24*time.Hour, secure)
	}
}

// Logout clears the refresh + CSRF cookies and revokes the refresh token in
// the DB so a captured cookie can't be replayed even if the browser ignores
// the Max-Age=-1.
func (h *Handler) Logout(c echo.Context) error {
	// The login itself first: its access token and what it holds open.
	username, _ := c.Get("username").(string)
	if session := h.currentSession(c, username); session != "" {
		if _, err := h.endSessions(username, []string{session}); err != nil {
			slog.Warn("logout: could not end the login", "component", "auth", "username", username, "error", err)
		}
	}
	if cookie, err := c.Request().Cookie(auth.RefreshCookieName); err == nil && cookie.Value != "" {
		// Hash the cookie value and delete the matching row. Best-effort —
		// if the token isn't in the DB (already rotated, expired, etc.)
		// nothing to do.
		hashed := sha256Hex(cookie.Value)
		_, _ = h.DB.Exec(`DELETE FROM refresh_tokens WHERE token_hash = ?`, hashed)
	}
	auth.ClearAuthCookies(c.Response().Writer, auth.IsSecureRequest(c.Request()))
	return response.OK(c, map[string]string{"message": "logged out"})
}

// sha256Hex hashes the input and returns hex — same algorithm refresh.go
// uses on storage so the lookup matches the persisted row.
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// recordLoginEvent appends a row to audit_logs for login outcomes. The audit
// middleware skips /auth/login to avoid logging passwords, so this is the
// only path that produces a login trail; never include the password here.
// The `reason` goes into the path column so breach investigations can filter
// by success/invalid_password/invalid_totp without a schema change.
//
// Thin wrapper over insertSecurityAuditRow so the original signature stays
// stable for the Login handler while the richer recordSecurityEvent below
// covers the post-auth handlers.
func (h *Handler) recordLoginEvent(username, ip string, status int, reason string) {
	// Login never auto-forwards (the login endpoint is in the CSRF bootstrap
	// list and runs on whichever node the user actually hit), so origin node
	// is just the local node and we leave it empty for the row.
	h.insertSecurityAuditRow(username, ip, "login", reason, "POST", status, "")
}

// recordSecurityEvent appends a row to audit_logs annotating a security-
// relevant state change (password rotation, 2FA enable/disable, 2FA verify).
// Mirrors recordLoginEvent's path format — /api/v1/auth/<action>#<reason> —
// so a single audit query can filter every auth-flow outcome by reason.
//
// The audit middleware skips /api/v1/auth/2fa and /api/v1/auth/change-password
// so the row this writes is the canonical record for the request; without
// that skip there'd be two rows per call (one plain, one reasoned).
//
// Username and IP come from the echo context so callers don't have to
// thread them through. Status is passed explicitly because it must match
// what response.Fail / response.OK returns, not whatever Echo has set on
// the writer when this function fires (the goroutine may race the writer).
func (h *Handler) recordSecurityEvent(c echo.Context, action, reason string, status int) {
	username, _ := c.Get("username").(string)
	ip := c.RealIP()
	method := "POST"
	if c.Request() != nil && c.Request().Method != "" {
		method = c.Request().Method
	}
	// Origin node is set by the follower's proxyToNodeGRPC when an admin
	// action was auto-forwarded; lets a forensic reviewer attribute the
	// row to the node where the user actually authenticated, not the
	// leader where the action landed. Empty when the request ran locally.
	originNode := ""
	if c.Request() != nil {
		originNode = c.Request().Header.Get("X-SFPanel-Original-Node")
	}
	h.insertSecurityAuditRow(username, ip, action, reason, method, status, originNode)
}

// insertSecurityAuditRow is the shared write path. Stays internal so both
// public helpers produce identical row shapes. nodeID stamps the cluster
// node where the user initiated the action (empty for non-cluster or
// locally-handled requests); callers pull it from the X-SFPanel-Original-Node
// header that the follower-side auto-forward sets in proxyToNodeGRPC.
func (h *Handler) insertSecurityAuditRow(username, ip, action, reason, method string, status int, nodeID string) {
	if h.DB == nil {
		return
	}
	path := "/api/v1/auth/" + action + "#" + reason
	insert := func(db *sql.DB) {
		if _, err := db.Exec(
			"INSERT INTO audit_logs (username, method, path, status, ip, node_id) VALUES (?, ?, ?, ?, ?, ?)",
			username, method, path, status, ip, nodeID,
		); err != nil {
			slog.Warn("security audit insert failed", "component", "auth", "action", action, "reason", reason, "error", err)
		}
	}
	if h.AuditWriter != nil {
		if h.AuditWriter.Submit(insert) {
			return
		}
		// Queue full means sustained overload; spawning unbounded goroutines
		// that all contend on the 4-connection pool would amplify it. Drop with
		// a loud log instead — standard backpressure.
		slog.Warn("security audit queue full, dropping event", "component", "auth", "action", action, "reason", reason)
		return
	}
	// No AuditWriter wired (tests construct Handler{} bare): a short-lived
	// goroutine preserves the non-blocking behavior callers expect.
	go insert(h.DB)
}

// StartLoginAttemptRetention prunes loginAttempts entries that have been
// idle past the rate-limit window AND any block has expired. Without
// this the sync.Map grows linearly with the count of distinct IPs that
// ever hit /auth/login — a public-facing panel with a few months of
// uptime accumulates tens of thousands of stale entries, each holding
// a small struct + mutex.
//
// Runs at 1h tick; entries idle for >2x rateLimitWindow AND past
// blockedUntil are eligible.
func StartLoginAttemptRetention(ctx context.Context) {
	safe.Go("auth-loginattempts-retention", func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruneLoginAttempts()
			}
		}
	})
}

func pruneLoginAttempts() {
	now := time.Now()
	idleCutoff := 2 * rateLimitWindow
	loginAttempts.Range(func(k, v any) bool {
		attempt, ok := v.(*loginAttempt)
		if !ok {
			loginAttempts.Delete(k)
			return true
		}
		attempt.mu.Lock()
		eligible := now.Sub(attempt.firstAt) > idleCutoff &&
			now.After(attempt.blockedUntil)
		attempt.mu.Unlock()
		if eligible {
			loginAttempts.Delete(k)
		}
		return true
	})
}

// preRecordLoginAttempt atomically checks the rate limit and pre-increments the
// attempt counter. Returns true if the IP is currently blocked. This must be
// called before the expensive bcrypt comparison so that concurrent requests
// cannot bypass the limiter.
func preRecordLoginAttempt(ip string) (blocked bool) {
	now := time.Now()
	newAttempt := &loginAttempt{count: 1, firstAt: now}
	val, loaded := loginAttempts.LoadOrStore(ip, newAttempt)
	if !loaded {
		return false
	}
	attempt := val.(*loginAttempt)
	attempt.mu.Lock()
	defer attempt.mu.Unlock()
	if now.Before(attempt.blockedUntil) {
		return true
	}
	if now.Sub(attempt.firstAt) > rateLimitWindow {
		attempt.count = 1
		attempt.firstAt = now
		attempt.blockedUntil = time.Time{}
		return false
	}
	attempt.count++
	if attempt.count >= rateLimitMaxAttempts {
		attempt.blockedUntil = now.Add(rateLimitBlockDuration)
	}
	return false
}

func (h *Handler) Setup2FA(c echo.Context) error {
	username, _ := c.Get("username").(string)
	if username == "" {
		return response.Fail(c, http.StatusUnauthorized, response.ErrNoUser, "No authenticated user")
	}

	key, err := auth.GenerateSecret(username)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrTOTPError, "Failed to generate 2FA secret")
	}

	h.recordSecurityEvent(c, "2fa_setup", "success", http.StatusOK)
	return response.OK(c, setup2FAResponse{
		Secret: key.Secret(),
		URL:    key.URL(),
	})
}

func (h *Handler) Verify2FA(c echo.Context) error {
	// Cluster admin row is replicated via Raft FSM, so only the leader can
	// Apply the change. Followers transparently forward the request to the
	// leader instead of surfacing ErrNotLeader to the operator.
	if handled, err := h.changeOnLeader(c); handled {
		return err
	}

	username, _ := c.Get("username").(string)
	if username == "" {
		return response.Fail(c, http.StatusUnauthorized, response.ErrNoUser, "No authenticated user")
	}

	var req verify2FARequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if req.Secret == "" || req.Code == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Secret and code are required")
	}

	if !auth.ValidateCode(req.Secret, req.Code) {
		h.recordSecurityEvent(c, "2fa_verify", "invalid_code", http.StatusBadRequest)
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidTOTP, "Invalid 2FA code")
	}

	passwordHash, _, fromCluster, err := h.loadAdminAccount(username)
	if errors.Is(err, sql.ErrNoRows) {
		h.recordSecurityEvent(c, "2fa_verify", "user_not_found", http.StatusNotFound)
		return response.Fail(c, http.StatusNotFound, response.ErrUserNotFound, "User not found")
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}

	if err := h.persistAdminAccount(username, passwordHash, req.Secret, fromCluster); err != nil {
		return h.failClusterPersist(c, err)
	}

	// 2FA was just enforced — sessions established before it must not keep
	// silently refreshing around the new factor. Caller's chain survives.
	revokeOtherSessions(c, h.DB, username)

	h.recordSecurityEvent(c, "2fa_verify", "success", http.StatusOK)
	return response.OK(c, map[string]string{"message": "2FA enabled successfully"})
}

func (h *Handler) Get2FAStatus(c echo.Context) error {
	username, _ := c.Get("username").(string)
	if username == "" {
		return response.Fail(c, http.StatusUnauthorized, response.ErrNoUser, "No authenticated user")
	}

	_, totpSecret, _, err := h.loadAdminAccount(username)
	if errors.Is(err, sql.ErrNoRows) {
		return response.OK(c, map[string]bool{"enabled": false})
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}

	return response.OK(c, map[string]bool{"enabled": totpSecret != ""})
}

func (h *Handler) Disable2FA(c echo.Context) error {
	// Followers forward to the leader before doing local work — the FSM
	// SetAccount call below would otherwise return ErrNotLeader and the
	// rate-limit ledger on the follower would still tick for a request
	// that ultimately ran on the leader.
	if handled, err := h.changeOnLeader(c); handled {
		return err
	}

	// Gate behind the per-IP rate limiter so the bcrypt compare below
	// can't be used as a CPU DoS by a session-hijacked attacker.
	ip := c.RealIP()
	if preRecordLoginAttempt(ip) {
		return response.Fail(c, http.StatusTooManyRequests, response.ErrRateLimited, "Too many attempts, try again later")
	}

	username, _ := c.Get("username").(string)
	if username == "" {
		return response.Fail(c, http.StatusUnauthorized, response.ErrNoUser, "No authenticated user")
	}

	var req struct {
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}
	if req.Password == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Password is required")
	}

	passwordHash, totpSecret, fromCluster, err := h.loadAdminAccount(username)
	if errors.Is(err, sql.ErrNoRows) {
		return response.Fail(c, http.StatusNotFound, response.ErrUserNotFound, "User not found")
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}

	if !auth.CheckPassword(req.Password, passwordHash) {
		h.recordSecurityEvent(c, "2fa_disable", "invalid_password", http.StatusUnauthorized)
		return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidPassword, "Invalid password")
	}

	// If 2FA is currently active, require a valid current TOTP code. This
	// prevents a session-only attacker (stolen JWT + stolen password but
	// no physical device) from downgrading the account to password-only.
	if totpSecret != "" {
		if req.TOTPCode == "" {
			h.recordSecurityEvent(c, "2fa_disable", "totp_required", http.StatusBadRequest)
			return response.Fail(c, http.StatusBadRequest, response.ErrTOTPRequired, "Current 2FA code is required to disable 2FA")
		}
		if !auth.ValidateCode(totpSecret, req.TOTPCode) {
			h.recordSecurityEvent(c, "2fa_disable", "invalid_totp", http.StatusUnauthorized)
			return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidTOTP, "Invalid 2FA code")
		}
	}

	if err := h.persistAdminAccount(username, passwordHash, "", fromCluster); err != nil {
		return h.failClusterPersist(c, err)
	}

	// Recovery codes only function while 2FA is on; clear them so they don't
	// linger as inert state (and so re-enabling 2FA starts from a clean slate).
	// Best-effort: a failure here doesn't undo the 2FA disable above.
	if err := h.persistRecoveryCodes(username, nil, fromCluster); err != nil {
		slog.Warn("failed to clear recovery codes on 2FA disable", "username", username, "error", err)
	}

	// 2FA downgrade is a credential change: revoke every other refresh chain
	// so a hijacked session can't keep refreshing past it.
	revokeOtherSessions(c, h.DB, username)

	// Clear the limiter on success so the legitimate user isn't locked out.
	loginAttempts.Delete(ip)
	h.recordSecurityEvent(c, "2fa_disable", "success", http.StatusOK)
	return response.OK(c, map[string]string{"message": "2FA disabled successfully"})
}

func (h *Handler) ChangePassword(c echo.Context) error {
	// Followers forward to the leader. The admin row replicates via Raft
	// FSM and only the leader can Apply; without this hop the operator
	// would see "must run on leader node" no matter which node they happen
	// to be logged into.
	if handled, err := h.changeOnLeader(c); handled {
		return err
	}

	// Rate-limit per-IP to prevent the bcrypt verify below being used for
	// sustained CPU DoS against an admin session.
	ip := c.RealIP()
	if preRecordLoginAttempt(ip) {
		return response.Fail(c, http.StatusTooManyRequests, response.ErrRateLimited, "Too many attempts, try again later")
	}

	var req changePasswordRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if req.CurrentPassword == "" || req.NewPassword == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Current password and new password are required")
	}

	if msg, ok := validatePassword(req.NewPassword); !ok {
		return response.Fail(c, http.StatusBadRequest, response.ErrWeakPassword, msg)
	}

	username, _ := c.Get("username").(string)
	if username == "" {
		return response.Fail(c, http.StatusUnauthorized, response.ErrNoUser, "No authenticated user")
	}

	passwordHash, totpSecret, fromCluster, err := h.loadAdminAccount(username)
	if errors.Is(err, sql.ErrNoRows) {
		return response.Fail(c, http.StatusNotFound, response.ErrUserNotFound, "User not found")
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}

	if !auth.CheckPassword(req.CurrentPassword, passwordHash) {
		h.recordSecurityEvent(c, "password_change", "invalid_password", http.StatusUnauthorized)
		return response.Fail(c, http.StatusUnauthorized, response.ErrInvalidPassword, "Current password is incorrect")
	}

	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrHashError, "Failed to hash new password")
	}

	if err := h.persistAdminAccount(username, newHash, totpSecret, fromCluster); err != nil {
		return h.failClusterPersist(c, err)
	}

	// Kill every other refresh chain so a stolen refresh token doesn't
	// survive the password rotation. See revokeOtherSessions for the access-
	// JWT and cluster per-node caveats.
	revokeOtherSessions(c, h.DB, username)

	// Successful change — clear rate-limit counter for this IP.
	loginAttempts.Delete(ip)
	h.recordSecurityEvent(c, "password_change", "success", http.StatusOK)
	return response.OK(c, map[string]string{"message": "Password changed successfully"})
}

// VerifyStepUp checks the operator's password again before an action that
// gives host root — an advanced app install, here or, through this manager,
// on an agent. The account is read as a login reads it, the cluster's first:
// a password change updates that one, and the local row keeps what the node
// held when it joined. Each attempt counts against the login limit of the
// caller's address, and a success clears it as a login's does: an operator
// re-enters the password on every retry of a refused compose file, and five
// of those within a minute shut their next login out for five minutes.
func (h *Handler) VerifyStepUp(c echo.Context, password string) error {
	username, _ := c.Get("username").(string)
	if username == "" {
		return &auth.StepUpError{Status: http.StatusForbidden, Code: response.ErrInvalidCredentials, Message: "Re-authentication required for advanced install"}
	}
	if password == "" {
		return &auth.StepUpError{Status: http.StatusBadRequest, Code: response.ErrMissingFields, Message: "Password is required for advanced install"}
	}
	ip := c.RealIP()
	if preRecordLoginAttempt(ip) {
		return &auth.StepUpError{Status: http.StatusTooManyRequests, Code: response.ErrRateLimited, Message: "Too many attempts, try again later"}
	}
	hash, _, _, err := h.loadAdminAccount(username)
	if err != nil {
		slog.Warn("step-up: no account", "component", "auth", "username", username, "error", err)
		return &auth.StepUpError{Status: http.StatusForbidden, Code: response.ErrInvalidCredentials, Message: "Re-authentication required for advanced install"}
	}
	if !auth.CheckPassword(password, hash) {
		slog.Warn("step-up: bad password", "component", "auth", "username", username, "remote_ip", ip)
		return &auth.StepUpError{Status: http.StatusForbidden, Code: response.ErrInvalidPassword, Message: "Incorrect password"}
	}
	loginAttempts.Delete(ip)
	return nil
}

// isLoopbackOrPrivate reports whether ipStr is a loopback or RFC1918/ULA/
// link-local address. First-run admin setup is restricted to such sources so a
// fresh install bound to 0.0.0.0 on a public host cannot be claimed by a remote
// attacker in the window before the operator creates the admin. Operators on a
// public host run setup over an SSH tunnel (127.0.0.1) or from the LAN.
func isLoopbackOrPrivate(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func (h *Handler) GetSetupStatus(c echo.Context) error {
	// setup_allowed_from_here lets the UI explain WHY setup is blocked from a
	// public source IP (see SetupAdmin's gate) instead of failing on submit.
	allowed := isLoopbackOrPrivate(c.RealIP())
	// Cluster mode: FSM is the source of truth for admin presence. A node
	// that joined an existing cluster has an empty local admin table but
	// the cluster already has an admin in the FSM; setup must NOT be
	// required for that node, otherwise a bootstrap attacker could plant
	// a second admin that the next leadership term would replicate.
	if h.clusterHasAdmin() {
		return response.OK(c, map[string]bool{"setup_required": false, "setup_allowed_from_here": allowed})
	}
	var count int
	if err := h.DB.QueryRow("SELECT COUNT(*) FROM admin").Scan(&count); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	return response.OK(c, map[string]bool{"setup_required": count == 0, "setup_allowed_from_here": allowed})
}

const minPasswordLen = 12

// commonPasswords blocks the most-guessed passwords a length check alone would
// pass. It is a small embedded denylist (no network egress, no HIBP) — the goal
// is to stop the worst offenders for the single root-equivalent account, not to
// be exhaustive. Strong-password enforcement is what actually makes online
// guessing infeasible behind the per-IP rate limiter.
var commonPasswords = map[string]bool{
	"password": true, "password1": true, "password123": true, "passw0rd": true,
	"passw0rd123": true, "p@ssw0rd": true, "p@ssword1": true, "12345678": true,
	"123456789": true, "1234567890": true, "qwertyuiop": true, "qwerty123": true,
	"admin123": true, "administrator": true, "letmein123": true, "welcome123": true,
	"iloveyou1": true, "sunshine1": true, "princess1": true, "changeme123": true,
	"baseball1": true, "football1": true, "superman1": true, "abcd1234": true,
	"abc123456": true, "1q2w3e4r5t": true, "zaq12wsx": true, "qazwsxedc": true,
	"1qaz2wsx3edc": true, "trustno1!": true, "sfpanel123": true,
}

// validatePassword enforces the account password policy. Returns a user-facing
// message and false when the password is rejected.
func validatePassword(pw string) (string, bool) {
	if len(pw) < minPasswordLen {
		return "Password must be at least 12 characters.", false
	}
	// bcrypt refuses more; past this the hash fails and the caller would
	// answer a server error for what is a password too long.
	if len(pw) > maxHashablePasswordBytes {
		return "Password must be at most 72 bytes.", false
	}
	if commonPasswords[strings.ToLower(pw)] {
		return "Password is too common — choose something less guessable.", false
	}
	return "", true
}

func (h *Handler) SetupAdmin(c echo.Context) error {
	ip := c.RealIP()
	// First-run land-grab guard: a fresh install bound to 0.0.0.0 has no admin
	// and this route is public, so without this any host that can reach the
	// port could claim the admin of a root-power panel before the operator
	// does. Restrict setup to loopback/LAN; public-host operators set up over
	// an SSH tunnel (127.0.0.1) or from a trusted LAN address.
	if !isLoopbackOrPrivate(ip) {
		return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied,
			"First-run setup is restricted to local/private networks. Connect from the LAN or over an SSH tunnel.")
	}
	now := time.Now()
	setupLimiter.mu.Lock()
	// Garbage collect stale entries for all IPs
	for k, timestamps := range setupLimiter.attempts {
		var valid []time.Time
		for _, t := range timestamps {
			if now.Sub(t) < time.Minute {
				valid = append(valid, t)
			}
		}
		if len(valid) == 0 {
			delete(setupLimiter.attempts, k)
		} else {
			setupLimiter.attempts[k] = valid
		}
	}
	attempts := setupLimiter.attempts[ip]
	if len(attempts) >= 5 {
		setupLimiter.mu.Unlock()
		return response.Fail(c, http.StatusTooManyRequests, response.ErrRateLimited, "Too many setup attempts. Try again later.")
	}
	setupLimiter.attempts[ip] = append(attempts, now)
	setupLimiter.mu.Unlock()

	var req setupAdminRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if req.Username == "" || req.Password == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Username and password are required")
	}
	if !validCredentialBounds(req.Username, req.Password, "") {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Username or password exceeds bounds")
	}
	// The sfpanel command signs its own requests under this name; an
	// account carrying it would pass for the command.
	if req.Username == auth.CLIUsername {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "The username "+auth.CLIUsername+" is reserved")
	}

	if msg, ok := validatePassword(req.Password); !ok {
		return response.Fail(c, http.StatusBadRequest, response.ErrWeakPassword, msg)
	}

	// Cluster mode: refuse to bootstrap when the FSM already holds an admin.
	// The local admin table is empty on a freshly-joined node but the cluster
	// is already configured — accepting a new admin row here would let the
	// next leadership term replicate attacker-controlled credentials over
	// the real account.
	if h.clusterHasAdmin() {
		return response.Fail(c, http.StatusConflict, response.ErrAlreadySetup,
			"Cluster admin already configured; this node cannot bootstrap a separate admin")
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrHashError, "Failed to hash password")
	}

	tx, err := h.DB.Begin()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	defer tx.Rollback()

	var count int
	if err := tx.QueryRow("SELECT COUNT(*) FROM admin").Scan(&count); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	if count > 0 {
		return response.Fail(c, http.StatusConflict, response.ErrAlreadySetup, "Admin account already exists")
	}

	if _, err := tx.Exec("INSERT INTO admin (username, password) VALUES (?, ?)", req.Username, hash); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Failed to create admin account")
	}

	// A new panel backs itself up daily: the first-hour step nobody has to
	// take, which the setup page says. One that ever ran a backup has had its
	// schedule set by somebody.
	if _, err := tx.Exec("UPDATE backup_schedule SET enabled = 1 WHERE id = 1 AND last_run IS NULL"); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Failed to create admin account")
	}

	if err := tx.Commit(); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Failed to create admin account")
	}

	// Sync new account to cluster
	h.syncAccountToCluster(req.Username)

	expiry, err := time.ParseDuration(h.Config.Auth.TokenExpiry)
	if err != nil {
		expiry = 24 * time.Hour
	}

	refreshTok, session, refreshErr := h.startSession(c, req.Username)
	if refreshErr != nil {
		slog.Warn("refresh token issuance failed (setup)", "username", req.Username, "error", refreshErr)
	}

	token, err := auth.GenerateSessionToken(req.Username, session, auth.JWTSecret(), expiry)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrTokenError, "Admin created but failed to generate token")
	}

	h.writeAuthCookies(c, refreshTok)

	return response.OK(c, map[string]interface{}{
		"token":         token,
		"refresh_token": refreshTok,
		"expires_in":    int(expiry.Seconds()),
	})
}

// getClusterAccount returns an account from the cluster FSM, or nil if cluster is not active.
func (h *Handler) getClusterAccount(username string) *cluster.AdminAccount {
	mgr := h.getClusterMgr()
	if mgr == nil {
		return nil
	}
	return mgr.GetAccount(username)
}

// syncAccountToCluster reads the account from local DB and proposes it to Raft.
// Best-effort: logs errors but does not fail the parent operation.
func (h *Handler) syncAccountToCluster(username string) {
	mgr := h.getClusterMgr()
	if mgr == nil {
		return
	}

	var passwordHash string
	var totpSecret sql.NullString
	var credentialsAt int64
	err := h.DB.QueryRow("SELECT password, totp_secret, credentials_at FROM admin WHERE username = ?", username).Scan(&passwordHash, &totpSecret, &credentialsAt)
	if err != nil {
		slog.Warn("failed to read account for cluster sync", "username", username, "error", err)
		return
	}

	totp := ""
	if totpSecret.Valid {
		totp = totpSecret.String
	}

	// This node has already ended the sessions it should: it kept the one
	// that made the change. Its own proposal coming back must not end that
	// one too.
	h.ownCredential.Store(username, passwordHash+"\x00"+totp)
	// The epoch counts for an account the cluster has not seen yet; for one
	// it has, the FSM works out its own.
	if err := mgr.SetAccount(cluster.AdminAccount{Username: username, Password: passwordHash, TOTPSecret: totp, CredentialsAt: credentialsAt}); err != nil {
		slog.Warn("failed to sync account to cluster", "username", username, "error", err)
	}
}

// loadAdminAccount returns an account's current state and indicates whether
// it came from the cluster FSM. Mirrors Login's lookup order (FSM first,
// local DB fallback) so handlers that mutate the account stay consistent
// with how Login authenticated it.
//
// Returns (sql.ErrNoRows-compatible) error when the username exists in
// neither store.
func (h *Handler) loadAdminAccount(username string) (passwordHash, totpSecret string, fromCluster bool, err error) {
	if acct := h.getClusterAccount(username); acct != nil {
		return acct.Password, acct.TOTPSecret, true, nil
	}
	var ts sql.NullString
	err = h.DB.QueryRow("SELECT password, totp_secret FROM admin WHERE username = ?", username).Scan(&passwordHash, &ts)
	if err != nil {
		return "", "", false, err
	}
	if ts.Valid {
		totpSecret = ts.String
	}
	return passwordHash, totpSecret, false, nil
}

// persistAdminAccount writes the desired account state back to whichever
// store the account came from. Cluster-only accounts go through Raft
// (leader-only); local accounts UPDATE the admin table and best-effort
// sync to the cluster afterwards.
//
// Returns cluster.ErrNotLeader when called on a follower for a cluster-only
// account — caller is responsible for translating that to a user-facing
// hint about switching to the leader node.
func (h *Handler) persistAdminAccount(username, passwordHash, totpSecret string, fromCluster bool) error {
	if fromCluster {
		mgr := h.getClusterMgr()
		if mgr == nil {
			// Account claimed it came from FSM but manager is gone — refuse
			// rather than silently corrupting state by falling back to a
			// local INSERT.
			return errors.New("cluster account requires an active cluster manager")
		}
		// Its own proposal comes back through CredentialChanged, which would end
		// the very session that asked; see syncAccountToCluster.
		h.ownCredential.Store(username, passwordHash+"\x00"+totpSecret)
		return mgr.SetAccount(cluster.AdminAccount{
			Username:   username,
			Password:   passwordHash,
			TOTPSecret: totpSecret,
		})
	}
	var totp interface{}
	if totpSecret != "" {
		totp = totpSecret
	}
	changedAt := max(h.localCredentialEpoch(username)+1, time.Now().Unix())
	if _, err := h.DB.Exec(
		"UPDATE admin SET password = ?, totp_secret = ?, credentials_at = ? WHERE username = ?",
		passwordHash, totp, changedAt, username,
	); err != nil {
		return err
	}
	h.localEpoch.Store(username, changedAt)
	h.syncAccountToCluster(username)
	return nil
}

// failClusterPersist maps persistAdminAccount errors to a useful HTTP
// response. ErrNotLeader gets a 503 + leader hint so the user can switch
// to the leader node in the UI.
func (h *Handler) failClusterPersist(c echo.Context, err error) error {
	if errors.Is(err, cluster.ErrNotLeader) {
		hint := "Account changes for cluster admins must run on the leader node."
		if mgr := h.getClusterMgr(); mgr != nil {
			if raft := mgr.GetRaft(); raft != nil {
				if leaderID := raft.LeaderID(); leaderID != "" {
					hint += " Switch to node " + leaderID + " and retry."
				}
			}
		}
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrInternalError, hint)
	}
	return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Failed to persist account changes")
}
