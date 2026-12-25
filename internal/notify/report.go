// Package notify is what a server says needs the operator, and what becomes of
// it: pure types and rules, with no network, no HTTP, and no SQL but that of the
// one table in connection.go.
package notify

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Levels of an Item. Only problems are sent.
const (
	LevelProblem = "problem"
	LevelNotice  = "notice"
)

// Kinds of an Item. The web's twin is lib/attention.ts; a page and a leader
// both meet kinds of a newer server that they do not know.
const (
	KindServerOffline       = "server_offline" // made by the leader
	KindServerUnread        = "server_unread"  // made by the leader, sent without a sound
	KindContainerFailed     = "container_failed"
	KindContainerRestarting = "container_restarting"
	KindContainerUnhealthy  = "container_unhealthy"
	KindServiceFailed       = "service_failed"
	KindDiskFull            = "disk_full"
	KindRAIDDegraded        = "raid_degraded"
	KindShareDown           = "share_down"
	KindBackupFailed        = "backup_failed"
	KindCertExpiring        = "cert_expiring"
	KindAlertsFailing       = "alerts_failing" // a manager's, and never sent: nothing goes out

	// Suggestions, which are never sent either.
	KindNoAlerts       = "no_alerts"
	KindNo2FA          = "no_2fa"
	KindNoBackup       = "no_backup"
	KindUpdates        = "updates"
	KindRebootRequired = "reboot_required"
	KindFirewallOff    = "firewall_off"
)

// Kinds of session messages, which can be switched off beside the problems.
const (
	KindSessionAsks = "session_asks" // permission, question, error, attention
	KindSessionDone = "session_done" // done
)

// Sources a server can fail to read, as Report.Unread names them. What comes of
// one is then not known, rather than over.
const (
	SourceContainers  = "containers"
	SourceServices    = "services"
	SourceFilesystems = "filesystems"
	SourceRAID        = "raid"
	SourceBackup      = "backup"
	SourceCertificate = "certificate"
	SourceUpdates     = "updates"
	SourceSessions    = "sessions"
)

// Report is what one server says needs the operator. Its times are by the
// server's own clock, which is why it carries Now.
type Report struct {
	Now         time.Time     `json:"now"`
	Problems    []Item        `json:"problems"`
	Suggestions []Item        `json:"suggestions"`
	Dismissed   []Item        `json:"dismissed"`
	Sessions    []SessionItem `json:"sessions"` // those that wait and nobody has seen
	Working     int           `json:"working"`
	Guessing    int           `json:"guessing"`
	Muted       []MutedItem   `json:"muted"`          // hidden for good, there or not
	Disk        *DiskUse      `json:"disk,omitempty"` // the fullest one
	Unread      []string      `json:"unread"`
}

// NewReport is one with nothing in it. Its lists are empty, not nil: the pages
// count what is in them without asking whether they are there.
func NewReport(now time.Time) Report {
	return Report{Now: now, Problems: []Item{}, Suggestions: []Item{}, Dismissed: []Item{}, Sessions: []SessionItem{}, Muted: []MutedItem{}, Unread: []string{}}
}

// Item is one thing that needs the operator.
type Item struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Subject string    `json:"subject"`
	Since   time.Time `json:"since"`
	Level   string    `json:"level"`
	Data    Data      `json:"data"`
	// Stale: it was more than a day old when this server first saw it, which is
	// no news to send.
	Stale bool `json:"stale,omitempty"`
}

// Data is what there is to say of an Item beside its kind and subject. It has
// no field for free text, so nothing a program printed can leave with one.
type Data struct {
	Container    string     `json:"container,omitempty"`    // its id
	Stack        string     `json:"stack,omitempty"`        // the compose project a container belongs to
	Code         *int       `json:"code,omitempty"`         // what it ended with
	State        string     `json:"state,omitempty"`        // "dead"; a share: "unmounted" "silent"; a pool: its health in lower case
	OOM          bool       `json:"oom,omitempty"`          // the kernel ended it for want of memory
	StartFailed  bool       `json:"start_failed,omitempty"` // it could not be started
	Percent      *float64   `json:"percent,omitempty"`
	Count        int        `json:"count,omitempty"`
	Security     int        `json:"security,omitempty"` // of Count
	NotAfter     *time.Time `json:"not_after,omitempty"`
	RestartPanel bool       `json:"restart_panel,omitempty"` // the certificate is renewed; the panel still serves the old one
	Pool         bool       `json:"pool,omitempty"`          // the subject is a ZFS pool, not a mount or an md array
}

// MutedItem is a kind and subject hidden for good.
type MutedItem struct {
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
}

// DiskUse is how full a filesystem is.
type DiskUse struct {
	Mount   string  `json:"mount"`
	Percent float64 `json:"percent"`
}

// SessionItem is one terminal session that waits for the operator. Nothing in
// it is taken from the session itself but the reason: no prompt, no answer, no
// command.
type SessionItem struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Tool     string     `json:"tool"`
	Reason   string     `json:"reason"`             // permission question error attention done
	Trailing bool       `json:"trailing,omitempty"` // done, with a shell still running behind it
	Since    time.Time  `json:"since"`
	WorkedS  int        `json:"worked_s"`
	ViewedAt *time.Time `json:"viewed_at,omitempty"`
}

// SessionsSeen is what a server knows of its terminal sessions.
type SessionsSeen struct {
	Items   []SessionItem
	Working int
	// Guessing is how many are only guessed at, and would tell of themselves
	// if their tool were started again.
	Guessing int
}

// ItemID names an Item for as long as it lasts: the same thing gone and back is
// another one, so that what was said of the first cannot be done to the second.
func ItemID(kind, subject string, since time.Time) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{kind, subject, strconv.FormatInt(since.UnixMilli(), 10)}, "\x00")))
	return hex.EncodeToString(sum[:8])
}
