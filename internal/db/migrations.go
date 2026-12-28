package db

import (
	"database/sql"
	"fmt"
	"log/slog"
)

// migration is one schema change. ID must be stable forever — once a migration
// has shipped, never renumber. The runner records each applied ID in the
// schema_migrations table so re-runs skip already-applied work, which is what
// lets us drop CREATE TABLE IF NOT EXISTS noise from new migrations and trust
// the schema_version log instead.
type migration struct {
	ID  int    // monotonic; never reused
	Up  string // single SQL statement; multi-statement migrations split into separate entries
}

// migrations is append-only. Adding a row at the end of this slice is the only
// supported way to change the schema. Editing or reordering existing entries
// will skip them on hosts that already ran them — DO NOT do that.
var migrations = []migration{
	{ID: 1, Up: `CREATE TABLE IF NOT EXISTS admin (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		username   TEXT NOT NULL UNIQUE,
		password   TEXT NOT NULL,
		totp_secret TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`},
	{ID: 2, Up: `CREATE TABLE IF NOT EXISTS compose_projects (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT NOT NULL UNIQUE,
		yaml_path  TEXT NOT NULL,
		status     TEXT DEFAULT 'stopped',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`},
	// Migration 3 (sessions table) was unused — never referenced outside DDL.
	// Kept registered so existing hosts skip it via schema_migrations and a
	// re-creation isn't attempted; the table itself is left intact on hosts
	// that have it (drop manually if disk space matters).
	{ID: 3, Up: `CREATE TABLE IF NOT EXISTS sessions (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		token_hash TEXT NOT NULL UNIQUE,
		expires_at DATETIME NOT NULL
	)`},
	{ID: 4, Up: `CREATE TABLE IF NOT EXISTS settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`},
	{ID: 5, Up: `CREATE TABLE IF NOT EXISTS custom_log_sources (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		source_id  TEXT NOT NULL UNIQUE,
		name       TEXT NOT NULL,
		path       TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`},
	{ID: 6, Up: `CREATE TABLE IF NOT EXISTS metrics_history (
		time        INTEGER PRIMARY KEY,
		cpu         REAL NOT NULL,
		mem_percent REAL NOT NULL
	)`},
	{ID: 7, Up: `CREATE TABLE IF NOT EXISTS audit_logs (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		username   TEXT NOT NULL DEFAULT '',
		method     TEXT NOT NULL,
		path       TEXT NOT NULL,
		status     INTEGER NOT NULL DEFAULT 0,
		ip         TEXT NOT NULL DEFAULT '',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`},
	{ID: 8, Up: `CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at ON audit_logs(created_at)`},
	// Migration 9 was originally a bare ALTER TABLE ADD COLUMN. The runner
	// guards it via schema_migrations now, so a host that ran the old
	// pre-versioned code just gets the row recorded on first boot under
	// the new system (the column already exists; CREATE-style statements
	// with IF NOT EXISTS handle that, and ALTERs that have already run
	// also skip via columnExists).
	{ID: 9, Up: `ALTER TABLE audit_logs ADD COLUMN node_id TEXT NOT NULL DEFAULT ''`},
	{ID: 10, Up: `CREATE TABLE IF NOT EXISTS alert_channels (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		type TEXT NOT NULL,
		name TEXT NOT NULL,
		config TEXT NOT NULL,
		enabled INTEGER DEFAULT 1,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`},
	{ID: 11, Up: `CREATE TABLE IF NOT EXISTS alert_rules (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		type TEXT NOT NULL,
		condition TEXT NOT NULL,
		channel_ids TEXT NOT NULL DEFAULT '[]',
		severity TEXT DEFAULT 'warning',
		cooldown INTEGER DEFAULT 300,
		node_scope TEXT DEFAULT 'all',
		node_ids TEXT DEFAULT '[]',
		enabled INTEGER DEFAULT 1,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`},
	{ID: 12, Up: `CREATE TABLE IF NOT EXISTS alert_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		rule_id INTEGER,
		rule_name TEXT,
		type TEXT,
		severity TEXT,
		message TEXT,
		node_id TEXT DEFAULT '',
		sent_channels TEXT DEFAULT '[]',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`},
	{ID: 13, Up: `CREATE INDEX IF NOT EXISTS idx_alert_history_created_at ON alert_history(created_at)`},
	// Refresh-token store. token_hash is sha256(token) — the raw token only
	// exists on the wire and in the client's memory; the DB only sees the
	// hash. Rotation deletes the old row and inserts a new one in the same
	// transaction.
	{ID: 14, Up: `CREATE TABLE IF NOT EXISTS refresh_tokens (
		token_hash TEXT PRIMARY KEY,
		username   TEXT NOT NULL,
		expires_at DATETIME NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`},
	{ID: 15, Up: `CREATE INDEX IF NOT EXISTS idx_refresh_tokens_username ON refresh_tokens(username)`},
	{ID: 16, Up: `CREATE TABLE IF NOT EXISTS container_metrics_history (
		container_id   TEXT    NOT NULL,
		container_name TEXT    NOT NULL,
		ts             INTEGER NOT NULL,
		cpu_percent    REAL    NOT NULL,
		mem_percent    REAL    NOT NULL,
		mem_bytes      INTEGER NOT NULL,
		PRIMARY KEY (container_id, ts)
	)`},
	{ID: 17, Up: `CREATE TABLE IF NOT EXISTS container_events (
		id             INTEGER PRIMARY KEY AUTOINCREMENT,
		container_id   TEXT    NOT NULL,
		container_name TEXT    NOT NULL,
		ts             INTEGER NOT NULL,
		event_type     TEXT    NOT NULL,
		exit_code      INTEGER,
		detail         TEXT
	)`},
	{ID: 18, Up: `CREATE INDEX IF NOT EXISTS idx_container_events_container_ts ON container_events(container_id, ts DESC)`},
	{ID: 19, Up: `CREATE INDEX IF NOT EXISTS idx_container_events_ts ON container_events(ts DESC)`},
	{ID: 20, Up: `CREATE TABLE IF NOT EXISTS docker_volume_usage (
		volume_name TEXT PRIMARY KEY,
		size_bytes  INTEGER NOT NULL,
		measured_at INTEGER NOT NULL
	)`},
	{ID: 21, Up: `CREATE TABLE IF NOT EXISTS image_signatures (
		digest           TEXT PRIMARY KEY,
		ref              TEXT NOT NULL,
		status           TEXT NOT NULL,
		identity_subject TEXT,
		identity_issuer  TEXT,
		error_message    TEXT,
		verified_at      INTEGER NOT NULL,
		expires_at       INTEGER NOT NULL
	)`},
	{ID: 22, Up: `CREATE INDEX IF NOT EXISTS idx_image_signatures_ref ON image_signatures(ref)`},
	{ID: 23, Up: `CREATE INDEX IF NOT EXISTS idx_image_signatures_expires ON image_signatures(expires_at)`},
	// family_id ties every refresh token in a login chain together. consumed_at
	// turns a rotated row into a tombstone instead of deleting it outright —
	// if an attacker who captured the pre-rotation token later presents it,
	// the row will still exist with consumed_at != NULL, and the rotation
	// handler can fire OWASP-style "theft detected → revoke entire family"
	// instead of letting the attacker chain into the next access token.
	{ID: 24, Up: `ALTER TABLE refresh_tokens ADD COLUMN family_id TEXT NOT NULL DEFAULT ''`},
	{ID: 25, Up: `ALTER TABLE refresh_tokens ADD COLUMN consumed_at DATETIME`},
	{ID: 26, Up: `CREATE INDEX IF NOT EXISTS idx_refresh_tokens_family ON refresh_tokens(family_id)`},
	// protected marks audit_logs rows that must survive operator-initiated
	// "clear all" — currently only the "audit_log_cleared" tombstone the
	// clear handler inserts before it runs DELETE, so an attacker who wipes
	// their tracks still leaves the wipe itself behind. The clear handler
	// scopes its DELETE to WHERE protected = 0; the retention pruner does
	// likewise so background trimming can't silently erase these either.
	{ID: 27, Up: `ALTER TABLE audit_logs ADD COLUMN protected INTEGER NOT NULL DEFAULT 0`},
	// Hot-path indexes the audit + retention + per-rule alert detail
	// queries hit on every refresh. None of them changes write throughput
	// noticeably — audit_logs and alert_history are append-only and the
	// container_metrics_history rate is 1 row/container/minute. Without
	// these the retention pruners and any non-trivial filter scan the
	// full table once the DB grows past a few thousand rows.
	{ID: 28, Up: `CREATE INDEX IF NOT EXISTS idx_audit_logs_username_created_at ON audit_logs(username, created_at DESC)`},
	{ID: 29, Up: `CREATE INDEX IF NOT EXISTS idx_audit_logs_protected_created_at ON audit_logs(protected, created_at)`},
	{ID: 30, Up: `CREATE INDEX IF NOT EXISTS idx_container_metrics_history_ts ON container_metrics_history(ts)`},
	{ID: 31, Up: `CREATE INDEX IF NOT EXISTS idx_alert_history_rule_id_created_at ON alert_history(rule_id, created_at DESC)`},
	// metrics_history previously stored only cpu + mem_percent; add disk so the
	// dashboard chart can plot root-disk usage over time. Existing rows default
	// to 0 (no disk history before this migration).
	{ID: 32, Up: `ALTER TABLE metrics_history ADD COLUMN disk_percent REAL NOT NULL DEFAULT 0`},
	// Local scheduled-backup configuration. Single row (id=1) holding the
	// operator's schedule: whether it's on, how often, and how many archives to
	// keep. The runner writes timestamped tar.gz files to a local dir and prunes
	// to retention; last_run/last_status/last_error surface the most recent run.
	{ID: 33, Up: `CREATE TABLE IF NOT EXISTS backup_schedule (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		enabled INTEGER NOT NULL DEFAULT 0,
		interval_hours INTEGER NOT NULL DEFAULT 24,
		retention INTEGER NOT NULL DEFAULT 7,
		last_run TIMESTAMP,
		last_status TEXT,
		last_error TEXT
	)`},
	{ID: 34, Up: `INSERT OR IGNORE INTO backup_schedule (id, enabled, interval_hours, retention) VALUES (1, 0, 24, 7)`},
	// 2FA recovery codes for non-cluster (local) accounts: a JSON array of
	// unused code hashes. Cluster accounts store the same list in the Raft FSM
	// (RecoveryCodes map). NULL/empty = no codes generated.
	{ID: 35, Up: `ALTER TABLE admin ADD COLUMN recovery_codes TEXT`},
	{ID: 36, Up: `CREATE TABLE IF NOT EXISTS ai_sessions (
		id               TEXT PRIMARY KEY,
		tool             TEXT NOT NULL,
		title            TEXT NOT NULL,
		run_as           TEXT NOT NULL,
		cwd              TEXT NOT NULL,
		created_at       DATETIME DEFAULT CURRENT_TIMESTAMP,
		last_attached_at DATETIME,
		ended_at         DATETIME
	)`},
	{ID: 37, Up: `ALTER TABLE ai_sessions ADD COLUMN profile TEXT NOT NULL DEFAULT ''`},
	// The launch options the session was created with, as the JSON of
	// ai.LaunchOptions. '' is "the tool starts bare", which every earlier row
	// already means. The choices are stored, never a built argv, so a later
	// change to a flag's spelling cannot turn an old row into an unrunnable
	// command.
	{ID: 38, Up: `ALTER TABLE ai_sessions ADD COLUMN launch TEXT NOT NULL DEFAULT ''`},
	// A node's task jobs: one step of a group-task run, as the leader sent it
	// (spec, the JSON of tasks.JobSpec) and as it ended. Per node, never
	// replicated; the output is a file beside it (feature/taskjob). A row
	// running or rebooting is what keeps the node to one job at a time, a
	// restart included. started_at is UTC with fixed-width nanoseconds, so it
	// sorts as text.
	{ID: 39, Up: `CREATE TABLE IF NOT EXISTS task_jobs (
		id         TEXT PRIMARY KEY,
		run_id     TEXT NOT NULL,
		task       TEXT NOT NULL,
		step       INTEGER NOT NULL,
		kind       TEXT NOT NULL,
		spec       TEXT NOT NULL,
		status     TEXT NOT NULL,
		changed    INTEGER NOT NULL DEFAULT 0,
		exit_code  INTEGER,
		summary    TEXT NOT NULL DEFAULT '',
		unit       TEXT NOT NULL DEFAULT '',
		boot_id    TEXT NOT NULL DEFAULT '',
		username   TEXT NOT NULL DEFAULT '',
		started_at TEXT NOT NULL,
		ended_at   TEXT
	)`},
	// The retention sweep keeps the newest 200 and drops what is past 30
	// days, both by started_at.
	{ID: 40, Up: `CREATE INDEX IF NOT EXISTS idx_task_jobs_started_at ON task_jobs(started_at)`},
	// The terminal page's preferences on this node: the operator's snippets
	// and key rows, each one JSON value under its key (feature/ai prefs.go).
	// Per node, never replicated. Not the settings table: GET /settings
	// answers with every row of that one, and these run to hundreds of KB.
	{ID: 41, Up: `CREATE TABLE IF NOT EXISTS terminal_prefs (
		key        TEXT PRIMARY KEY,
		value      TEXT NOT NULL,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`},
	// The last successful LAN scan of each network, by its CIDR
	// (feature/lanscan): result is the JSON of lanscan.Result, finished_at
	// when it ended, RFC 3339 UTC. A scan that failed, timed out or was
	// cancelled writes nothing, so the earlier result stays. Per node, never
	// replicated.
	{ID: 42, Up: `CREATE TABLE IF NOT EXISTS lan_scans (
		network     TEXT PRIMARY KEY,
		result      TEXT NOT NULL,
		finished_at TEXT NOT NULL
	)`},
	// The LAN devices this node's scans have seen, one row per MAC (lower
	// case), with the label the operator wrote (name, note, kind;
	// labelled_at '' = never written) and the device as last seen. An
	// unlabelled device not seen for 14 days is dropped (feature/lanscan
	// registry.go). Per node, never replicated: the page merges the nodes'.
	{ID: 43, Up: `CREATE TABLE IF NOT EXISTS lan_devices (
		mac         TEXT PRIMARY KEY,
		name        TEXT NOT NULL DEFAULT '',
		note        TEXT NOT NULL DEFAULT '',
		kind        TEXT NOT NULL DEFAULT '',
		labelled_at TEXT NOT NULL DEFAULT '',
		acked       INTEGER NOT NULL DEFAULT 0,
		network     TEXT NOT NULL DEFAULT '',
		ip          TEXT NOT NULL DEFAULT '',
		vendor      TEXT NOT NULL DEFAULT '',
		hostname    TEXT NOT NULL DEFAULT '',
		first_seen  TEXT NOT NULL DEFAULT '',
		last_seen   TEXT NOT NULL DEFAULT ''
	)`},
	// Which MAC answered at which address, from when to when: two MACs
	// holding one address over overlapping periods is an address conflict.
	// Kept 48 hours. Per node, never replicated.
	{ID: 44, Up: `CREATE TABLE IF NOT EXISTS lan_claims (
		network  TEXT NOT NULL,
		ip       TEXT NOT NULL,
		mac      TEXT NOT NULL,
		first_at TEXT NOT NULL,
		last_at  TEXT NOT NULL,
		PRIMARY KEY (network, ip, mac)
	)`},
	// The scheduled scan of each network: every interval_minutes (0 = off),
	// with a port scan once a day when ports_daily. known is the JSON of the
	// cluster's own nodes on that network ([{address, macs}]), which a
	// schedule pauses on when another device answers at one of them.
	// last_run and last_ports_run are when a scheduled scan last started.
	// Per node, never replicated.
	{ID: 45, Up: `CREATE TABLE IF NOT EXISTS lan_schedules (
		network          TEXT PRIMARY KEY,
		interval_minutes INTEGER NOT NULL DEFAULT 0,
		ports_daily      INTEGER NOT NULL DEFAULT 0,
		known            TEXT NOT NULL DEFAULT '[]',
		last_run         TEXT NOT NULL DEFAULT '',
		last_ports_run   TEXT NOT NULL DEFAULT ''
	)`},
	// A registry device the operator watches (0/1): written with its label,
	// and what the lan_device_down alert rule reports on.
	{ID: 46, Up: `ALTER TABLE lan_devices ADD COLUMN watch INTEGER NOT NULL DEFAULT 0`},
	// How many successful scans of the device's network in a row did not find
	// it: 0 when the last one did. A device of another network, or one never
	// seen here, is not counted.
	{ID: 47, Up: `ALTER TABLE lan_devices ADD COLUMN missed INTEGER NOT NULL DEFAULT 0`},
	// The address conflicts this node has already told the alert rules of,
	// one row per network, address and kind (certain 1, suspected 0), with
	// when a scan last saw each. A conflict is news again only after a full
	// day without it; rows older than that are dropped at the network's
	// next scan. Per node, never replicated.
	{ID: 48, Up: `CREATE TABLE IF NOT EXISTS lan_conflict_notes (
		network TEXT NOT NULL,
		ip      TEXT NOT NULL,
		certain INTEGER NOT NULL,
		last_at TEXT NOT NULL,
		PRIMARY KEY (network, ip, certain)
	)`},
	// The racks the operator drew (feature/lanscan racks.go): doc is the
	// JSON of lanscan.RackDoc, updated_at the time the page wrote it (RFC
	// 3339, as sent). A deleted rack stays as a mark ("deleted":true) until
	// a write after it is 30 days old by the node's clock. Per node, never
	// replicated: the page writes one rack to several nodes, and each keeps
	// the newer.
	{ID: 49, Up: `CREATE TABLE IF NOT EXISTS lan_racks (
		id         TEXT PRIMARY KEY,
		doc        TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`},
	// When the account's password or two-factor secret last changed, in unix
	// seconds. An access token issued before it is refused (auth.ParseToken).
	{ID: 50, Up: `ALTER TABLE admin ADD COLUMN credentials_at INTEGER NOT NULL DEFAULT 0`},
	// What a server says needs the operator (internal/feature/attention): a row
	// for each thing that goes on, so that it keeps the moment it began and that
	// somebody put it aside. Times are Unix milliseconds. seen_at is when the
	// panel first saw it; mark is what else tells one occurrence from the next.
	{ID: 51, Up: `CREATE TABLE IF NOT EXISTS attention_items (
		kind            TEXT NOT NULL,
		subject         TEXT NOT NULL,
		since           INTEGER NOT NULL,
		seen_at         INTEGER NOT NULL,
		mark            TEXT NOT NULL DEFAULT '',
		dismissed_at    INTEGER NOT NULL DEFAULT 0,
		dismissed_level REAL NOT NULL DEFAULT 0,
		PRIMARY KEY (kind, subject)
	)`},
	// Where a panel on its own sends its alerts, and what it has sent
	// (internal/notify connection.go): one row, settings the JSON of
	// notify.Connection, its token included, state that of notify.State. A
	// cluster keeps both in the managers' replicated state, and the row goes
	// when the panel enters one. Not the settings table: GET /settings answers
	// with every row of that one.
	{ID: 52, Up: `CREATE TABLE IF NOT EXISTS alert_connection (
		id       INTEGER PRIMARY KEY CHECK (id = 1),
		settings TEXT NOT NULL,
		state    TEXT NOT NULL DEFAULT '{}'
	)`},
	// What the operator has hidden for good, whether it is there or not.
	{ID: 53, Up: `CREATE TABLE IF NOT EXISTS attention_muted (
		kind    TEXT NOT NULL,
		subject TEXT NOT NULL,
		PRIMARY KEY (kind, subject)
	)`},
	// The devices signed in to this manager: one row per login, named by the
	// family its refresh tokens share. ended_at is set when it was signed out
	// from the list, and refuses the access tokens it still holds. Per node,
	// as refresh_tokens is. Times are RFC 3339 UTC; signed_in_at is NULL for
	// a login from before this table.
	{ID: 54, Up: `CREATE TABLE IF NOT EXISTS login_sessions (
		family_id    TEXT PRIMARY KEY,
		username     TEXT NOT NULL,
		user_agent   TEXT NOT NULL DEFAULT '',
		ip           TEXT NOT NULL DEFAULT '',
		signed_in_at TEXT,
		last_seen_at TEXT NOT NULL,
		ended_at     TEXT
	)`},
}

// RunMigrations applies every registered migration that hasn't already been
// recorded in the schema_migrations table. Each migration runs inside its own
// transaction; a partial-apply failure rolls back and the boot aborts.
//
// Concurrency safety rests on the call site, not the pool size (Open() allows
// MaxOpenConns=4 since b4a8e83): RunMigrations runs exactly once at boot,
// inside Open(), before the *sql.DB is handed to any concurrent caller. Two
// separate processes opening the same DB rely on SQLite's WAL locking — the
// second process will block on the first's transaction.
func RunMigrations(db *sql.DB) error {
	// Enforce the append-only, strictly-ascending, unique-ID contract the
	// migration list relies on (CLAUDE.md: never reorder/renumber). The loop
	// below trusts slice order; a hand-edit that duplicates or unsorts an ID
	// would silently skip or misorder a migration. Fail fast at boot instead.
	for i, m := range migrations {
		if i > 0 && m.ID <= migrations[i-1].ID {
			return fmt.Errorf("migration list not strictly ascending/unique at index %d: id %d follows id %d", i, m.ID, migrations[i-1].ID)
		}
	}

	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		id         INTEGER PRIMARY KEY,
		applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	applied, err := loadAppliedMigrations(db)
	if err != nil {
		return fmt.Errorf("load applied migrations: %w", err)
	}

	// On first boot under the new system, mark every CREATE-IF-NOT-EXISTS
	// migration whose object already lives in the schema as "applied" so we
	// don't re-attempt them. This bridges hosts that ran the pre-versioned
	// migration runner.
	if err := backfillAppliedFromSchema(db, applied); err != nil {
		return fmt.Errorf("backfill applied: %w", err)
	}

	for _, m := range migrations {
		if applied[m.ID] {
			continue
		}
		if err := applyOne(db, m); err != nil {
			return fmt.Errorf("migration %d: %w", m.ID, err)
		}
		applied[m.ID] = true
		slog.Info("schema migration applied", "id", m.ID)
	}
	return nil
}

func loadAppliedMigrations(db *sql.DB) (map[int]bool, error) {
	rows, err := db.Query(`SELECT id FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int]bool)
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// backfillAppliedFromSchema marks every CREATE-style migration whose target
// object already exists as applied. Run once per boot before the main loop;
// the cost is tiny (≤ 13 quick PRAGMA queries today). This keeps the upgrade
// from a pre-versioned host idempotent on first run.
func backfillAppliedFromSchema(db *sql.DB, applied map[int]bool) error {
	for _, m := range migrations {
		if applied[m.ID] {
			continue
		}
		obj, kind, ok := extractCreateTarget(m.Up)
		if !ok {
			continue
		}
		exists, err := schemaObjectExists(db, kind, obj)
		if err != nil {
			return err
		}
		if exists {
			if _, err := db.Exec(`INSERT OR IGNORE INTO schema_migrations (id) VALUES (?)`, m.ID); err != nil {
				return err
			}
			applied[m.ID] = true
		}
	}
	// ALTER TABLE ADD COLUMN bridge: same idea but matches at column level.
	for _, m := range migrations {
		if applied[m.ID] {
			continue
		}
		table, column, ok := extractAlterAddColumn(m.Up)
		if !ok {
			continue
		}
		exists, err := columnExists(db, table, column)
		if err != nil {
			return err
		}
		if exists {
			if _, err := db.Exec(`INSERT OR IGNORE INTO schema_migrations (id) VALUES (?)`, m.ID); err != nil {
				return err
			}
			applied[m.ID] = true
		}
	}
	return nil
}

// applyOne runs a single migration inside a transaction. SQLite supports DDL
// inside BEGIN..COMMIT, so a syntax error or constraint violation rolls back
// the schema change cleanly instead of leaving the DB half-migrated.
func applyOne(db *sql.DB, m migration) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	if _, err := tx.Exec(m.Up); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("exec: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO schema_migrations (id) VALUES (?)`, m.ID); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("record applied: %w", err)
	}
	return tx.Commit()
}

// columnExists is unchanged from the pre-versioned runner — kept because the
// backfill bridge still needs it for ALTER ADD COLUMN migrations.
func columnExists(db *sql.DB, table, column string) (bool, error) {
	var n int
	err := db.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?", table, column,
	).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// schemaObjectExists checks sqlite_master for a CREATE TABLE / CREATE INDEX
// target. kind ∈ {"table","index"}.
func schemaObjectExists(db *sql.DB, kind, name string) (bool, error) {
	var n int
	err := db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = ? AND name = ?`,
		kind, name,
	).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
