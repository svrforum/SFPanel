// Package notify is what a server says needs the operator, and what becomes of
// it: pure types and rules, with no network, no HTTP and no SQL.
package notify

import "time"

// SessionItem is one terminal session that waits for the operator. Nothing in
// it is taken from the session itself but the reason: no prompt, no answer, no
// command.
type SessionItem struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Tool     string     `json:"tool"`
	Reason   string     `json:"reason"` // permission question error attention done stalled
	Since    time.Time  `json:"since"`
	WorkedS  int        `json:"worked_s"`
	ViewedAt *time.Time `json:"viewed_at,omitempty"`
}
