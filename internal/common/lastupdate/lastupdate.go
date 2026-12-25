// Package lastupdate keeps what the panel's last update of itself meant to do.
// An update whose new version does not start is put back by a watchdog, which
// has only the journal to say so in: the version running, held against this,
// says it on the page.
package lastupdate

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"time"
)

const key = "last_update"

// Record is one update: the version it left, the one it was for, and when.
type Record struct {
	From string    `json:"from"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
}

// Write keeps the update about to happen. Before the snapshot the watchdog
// restores is taken, so that it is in the database either way.
func Write(db *sql.DB, from, to string) {
	if db == nil {
		return
	}
	raw, err := json.Marshal(Record{From: strings.TrimPrefix(from, "v"), To: strings.TrimPrefix(to, "v"), At: time.Now().UTC()})
	if err == nil {
		_, err = db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(raw))
	}
	if err != nil {
		slog.Warn("the update was not noted", "component", "update", "error", err)
	}
}

// Read answers the last update, nil when none was noted.
func Read(db *sql.DB) *Record {
	if db == nil {
		return nil
	}
	var raw string
	if err := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&raw); err != nil {
		return nil
	}
	var r Record
	if json.Unmarshal([]byte(raw), &r) != nil || r.To == "" {
		return nil
	}
	return &r
}
