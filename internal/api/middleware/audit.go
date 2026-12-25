package middleware

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/common/safe"
	sfdb "github.com/svrforum/SFPanel/internal/db"
)

const auditMaxRows = 50000

// AuditMiddleware logs all state-changing API requests (POST, PUT, DELETE)
// to the audit_logs table after the handler has executed successfully.
//
// writer is the shared *db.AsyncWriter that drains audit rows on a single
// background goroutine. Each request used to spawn its own `go func()` for
// the INSERT, which under a burst (CI rerun, deploy, mass restart) created
// hundreds of goroutines competing for the (MaxOpenConns=1) writer
// connection. The bounded queue caps that fan-out and lets shutdown drain
// pending rows.
//
// localNodeIDFn returns the cluster node ID this row should be stamped with.
// Resolved per-request (not captured at boot) so that cluster
// initialisation-at-runtime takes effect — a node that started standalone
// and later joined a cluster starts emitting non-empty node_ids without a
// restart. Pass nil or a function returning "" for non-cluster deployments;
// the column then stays empty as before.
func AuditMiddleware(writer *sfdb.AsyncWriter, localNodeIDFn func() string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			err := next(c)

			method := c.Request().Method
			if method == "GET" || method == "HEAD" || method == "OPTIONS" {
				return err
			}

			path := c.Request().URL.Path
			// Skip auth endpoints. The login / setup endpoints handle bodies that
			// contain passwords; the post-auth security flows (change-password,
			// reset-password, 2fa enable/verify/disable) write their own enriched audit rows via
			// recordSecurityEvent — without this skip the same request would
			// produce two rows (plain + reasoned) and dilute filterable audit data.
			if strings.HasPrefix(path, "/api/v1/auth/login") ||
				strings.HasPrefix(path, "/api/v1/auth/setup") ||
				strings.HasPrefix(path, "/api/v1/auth/change-password") ||
				strings.HasPrefix(path, "/api/v1/auth/reset-password") ||
				strings.HasPrefix(path, "/api/v1/auth/2fa") {
				return err
			}

			status := answeredStatus(c, err)
			// The alerts page looks for the operator's chat every few seconds,
			// which changes nothing: forty rows of it would push what did off
			// the first page. One that is refused stays.
			if path == "/api/v1/alerts/connection/telegram" && err == nil && status < 400 {
				return err
			}
			// Nor is a socket's ticket one: each is asked for before the socket,
			// which has a row of its own where it opens a shell. They were half
			// the log, and pushed sign-ins out of its limit.
			if path == "/api/v1/auth/ws-ticket" && err == nil && status < 400 {
				return err
			}
			username, _ := c.Get("username").(string)
			ip := c.RealIP()
			// Stamp the row with the LOCAL node that processed the request.
			// The previous read from `c.QueryParam("node")` was always empty
			// because the cluster proxy middleware strips `?node=` before the
			// handler chain proceeds. Forensic reviewers were unable to tell
			// which cluster node served a given write.
			nodeID := ""
			if localNodeIDFn != nil {
				nodeID = localNodeIDFn()
			}

			writer.Submit(func(db *sql.DB) {
				if _, dbErr := db.Exec(
					"INSERT INTO audit_logs (username, method, path, status, ip, node_id) VALUES (?, ?, ?, ?, ?, ?)",
					username, method, path, status, ip, nodeID,
				); dbErr != nil {
					slog.Error("audit log write failed", "error", dbErr)
				}
			})

			return err
		}
	}
}

// answeredStatus is the status a request ends with. A handler, or a middleware
// after this one, may return an error instead of writing its answer, which
// Echo writes from the error once this middleware is done: until then the
// response says 200, and a body over its limit was in the log as taken.
func answeredStatus(c echo.Context, err error) int {
	if err == nil || c.Response().Committed {
		return c.Response().Status
	}
	var he *echo.HTTPError
	if errors.As(err, &he) {
		return he.Code
	}
	return http.StatusInternalServerError
}

// StartAuditRetention runs a background goroutine that prunes audit_logs
// down to auditMaxRows every 5 minutes. The previous design piggybacked on
// inserts via a CAS — if the panel was idle for hours, nothing pruned and
// the table grew unbounded after a bursty period.
//
// Returns when ctx is cancelled. Caller is expected to wire ctx to the
// shared bgCtx from main.go so retention stops cleanly on shutdown.
func StartAuditRetention(ctx context.Context, db *sql.DB) {
	safe.Go("audit-retention", func() {
		// Run once on startup so a host that was offline for a long time
		// catches up before waiting another 5 minutes.
		pruneAuditLogs(db)
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruneAuditLogs(db)
			}
		}
	})
}

func pruneAuditLogs(db *sql.DB) {
	// Ordered by created_at, not id: the (protected, created_at) index then
	// serves both the filter and the order, where ordering by id made SQLite
	// sort the whole unprotected set through a temporary B-tree — every five
	// minutes, over the full 50k rows once the table reaches its cap. The
	// two orders agree: the table is append-only and both columns rise with
	// every insert.
	//
	// Only consider unprotected rows for the row-count cap. Protected rows
	// (audit_log_cleared tombstones, today) are excluded both from the cap
	// and from the deletion target, so a flood of normal traffic can't
	// silently push old clear-events past the retention window.
	if _, err := db.Exec(
		`DELETE FROM audit_logs
		   WHERE protected = 0
		     AND id IN (
		         SELECT id FROM audit_logs
		           WHERE protected = 0
		           ORDER BY created_at DESC
		           LIMIT -1 OFFSET ?
		     )`,
		auditMaxRows,
	); err != nil {
		slog.Warn("audit log retention prune failed", "error", err)
	}
}
