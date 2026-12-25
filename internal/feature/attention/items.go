package attention

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/svrforum/SFPanel/internal/notify"
)

// How full a disk is, in percent. A row lasts until it is well below what made
// it: around 85 it goes up and down with every log rotation, and what was put
// aside came back each time.
const (
	diskNotice  = 85
	diskProblem = 90
	diskOver    = 80
	diskMore    = 5  // this much more than when it was put aside brings it back
	diskFull    = 99 // and so does this
)

// staleAfter is how old a thing can be when the panel first sees it and still
// be news.
const staleAfter = 24 * time.Hour

// Marks of a row, which tell one occurrence from the next.
const (
	markProblem  = "problem"   // a disk that has passed diskProblem
	markNotStart = "not_start" // a container that could not be started
)

// row is what is kept of an item (attention_items).
type row struct {
	kind, subject  string
	since, seen    time.Time
	mark           string
	dismissed      bool
	dismissedLevel float64
}

type key struct{ kind, subject string }

// keep brings the table up to what was seen, and fills in the answer from both.
func (e *Evaluator) keep(r *notify.Report, now time.Time) error {
	// Not one transaction: what begins by reading and goes on to write is turned
	// away by SQLite when anybody else wrote in between, and work keeps this to
	// one at a time. A write that fails is made good by the next look.
	rows, err := readRows(e.DB)
	if err != nil {
		return err
	}
	muted, err := readMuted(e.DB)
	if err != nil {
		return err
	}
	r.Muted = append(r.Muted, muted...)

	here := map[key]bool{}
	for _, list := range e.seen.found {
		for _, f := range list {
			if f.kind == kindFullest {
				if r.Disk == nil || *f.data.Percent > r.Disk.Percent {
					r.Disk = &notify.DiskUse{Mount: f.subject, Percent: *f.data.Percent}
				}
				continue
			}
			k := key{f.kind, f.subject}
			if here[k] {
				continue // two of one name: the first is the one that is told of
			}
			old, kept := rows[k]
			next, listed := settled(f, old, kept, now)
			if next.kind == "" {
				continue // nothing, or nothing any more
			}
			here[k] = true
			if !kept || next != old {
				if err := next.write(e.DB); err != nil {
					return err
				}
			}
			if !listed || slices.Contains(muted, notify.MutedItem{Kind: f.kind, Subject: f.subject}) {
				continue
			}
			item := notify.Item{ID: notify.ItemID(f.kind, f.subject, next.since), Kind: f.kind, Subject: f.subject,
				Since: next.since, Level: levelOf(f, next), Data: f.data, Stale: next.seen.Sub(next.since) > staleAfter}
			switch {
			case next.dismissed:
				r.Dismissed = append(r.Dismissed, item)
			case isSuggestion(f.kind):
				r.Suggestions = append(r.Suggestions, item)
			default:
				r.Problems = append(r.Problems, item)
			}
		}
	}
	for k := range rows {
		if here[k] {
			continue
		}
		// Over, if whoever can tell has been read. A row that nobody owns is one
		// of a source this server no longer has.
		over := true
		for i, p := range e.Probes {
			if p.owns(k.kind, k.subject) && e.seen.failed[i] {
				over = false
			}
		}
		if over {
			if _, err := e.DB.Exec(`DELETE FROM attention_items WHERE kind = ? AND subject = ?`, k.kind, k.subject); err != nil {
				return err
			}
		}
	}
	for _, list := range [][]notify.Item{r.Problems, r.Suggestions, r.Dismissed} {
		slices.SortFunc(list, byAge)
	}
	return nil
}

// settled is what a row becomes with what is seen now, and whether it is listed.
func settled(f found, old row, kept bool, now time.Time) (next row, listed bool) {
	fresh := row{kind: f.kind, subject: f.subject, since: now, seen: now, mark: markOf(f)}
	if !f.at.IsZero() && f.at.Before(now) {
		fresh.since = f.at
	}
	fresh.since, fresh.seen = fresh.since.Truncate(time.Millisecond), fresh.seen.Truncate(time.Millisecond)
	if f.kind == notify.KindDiskFull {
		return settledDisk(*f.data.Percent, old, kept, fresh)
	}
	switch {
	case !kept:
		return fresh, true
	// What ended again later has failed anew, whatever was said of the first
	// time. So has one that was put aside for how it ended, and that now cannot
	// even be started. A loop and an illness go on instead: the time they are
	// counted from moves as the record behind them is cut.
	case endedAgain(f, fresh.since, old.since), f.kind == notify.KindContainerFailed && fresh.mark == markNotStart && old.mark == "":
		return fresh, true
	}
	old.mark = fresh.mark
	return old, true
}

// endedAgain: a service's time is worked out from how long the host has been up,
// and moves by a second from one look to the next.
func endedAgain(f found, now, before time.Time) bool {
	switch {
	case f.at.IsZero():
		return false
	case f.kind == notify.KindServiceFailed:
		return now.Sub(before) > time.Minute
	}
	return f.kind == notify.KindContainerFailed && now.After(before)
}

func settledDisk(percent float64, old row, kept bool, fresh row) (next row, listed bool) {
	switch {
	case percent < diskNotice && (!kept || percent < diskOver):
		return row{}, false
	case !kept:
		return fresh, true
	case percent < diskNotice:
		old.mark = "" // it has to pass 90 again to be a problem
		return old, false
	case old.mark == "" && fresh.mark == markProblem,
		old.dismissed && (percent >= old.dismissedLevel+diskMore || percent >= diskFull && old.dismissedLevel < diskFull):
		return fresh, true
	}
	return old, true
}

func markOf(f found) string {
	switch {
	case f.kind == notify.KindDiskFull && *f.data.Percent >= diskProblem:
		return markProblem
	case f.kind == notify.KindContainerFailed && f.data.StartFailed:
		return markNotStart
	}
	return ""
}

func levelOf(f found, r row) string {
	switch {
	case isSuggestion(f.kind), f.kind == notify.KindDiskFull && r.mark != markProblem:
		return notify.LevelNotice
	case f.level != "":
		return f.level
	}
	return notify.LevelProblem
}

func isSuggestion(kind string) bool {
	switch kind {
	case notify.KindNoAlerts, notify.KindNo2FA, notify.KindNoBackup, notify.KindUpdates, notify.KindRebootRequired, notify.KindFirewallOff:
		return true
	}
	return false
}

// Dismiss puts an item aside until it happens anew, or for good with always.
func (e *Evaluator) Dismiss(ctx context.Context, id string, always bool) (notify.Report, error) {
	return e.change(ctx, func(r notify.Report) error {
		at := slices.IndexFunc(r.Problems, func(i notify.Item) bool { return i.ID == id })
		list := r.Problems
		if at < 0 {
			list = r.Suggestions
			at = slices.IndexFunc(list, func(i notify.Item) bool { return i.ID == id })
		}
		if at < 0 && always { // from the list of what was put aside
			list = r.Dismissed
			at = slices.IndexFunc(list, func(i notify.Item) bool { return i.ID == id })
		}
		if at < 0 {
			return ErrItemGone
		}
		item := list[at]
		level := 0.0
		if item.Data.Percent != nil {
			level = *item.Data.Percent
		}
		if always {
			if _, err := e.DB.Exec(`INSERT OR IGNORE INTO attention_muted (kind, subject) VALUES (?, ?)`, item.Kind, item.Subject); err != nil {
				return err
			}
		}
		_, err := e.DB.Exec(`UPDATE attention_items SET dismissed_at = ?, dismissed_level = ? WHERE kind = ? AND subject = ?`,
			e.now().UnixMilli(), level, item.Kind, item.Subject)
		return err
	})
}

// Restore brings back what was put aside.
func (e *Evaluator) Restore(ctx context.Context, id string) (notify.Report, error) {
	return e.change(ctx, func(r notify.Report) error {
		at := slices.IndexFunc(r.Dismissed, func(i notify.Item) bool { return i.ID == id })
		if at < 0 {
			return ErrItemGone
		}
		return e.takeBack(r.Dismissed[at].Kind, r.Dismissed[at].Subject)
	})
}

// RestoreMuted brings back what was hidden for good, whether it is there or not.
func (e *Evaluator) RestoreMuted(ctx context.Context, kind, subject string) (notify.Report, error) {
	return e.change(ctx, func(r notify.Report) error {
		if !slices.Contains(r.Muted, notify.MutedItem{Kind: kind, Subject: subject}) {
			return ErrItemGone
		}
		if _, err := e.DB.Exec(`DELETE FROM attention_muted WHERE kind = ? AND subject = ?`, kind, subject); err != nil {
			return err
		}
		return e.takeBack(kind, subject)
	})
}

func (e *Evaluator) takeBack(kind, subject string) error {
	_, err := e.DB.Exec(`UPDATE attention_items SET dismissed_at = 0, dismissed_level = 0 WHERE kind = ? AND subject = ?`, kind, subject)
	return err
}

// change alters what is kept and answers with what comes of it, from what was
// seen last: nothing is read anew for it.
func (e *Evaluator) change(ctx context.Context, do func(notify.Report) error) (notify.Report, error) {
	e.Report(ctx)
	e.work.Lock()
	defer e.work.Unlock()
	e.mu.Lock()
	r, known := e.answer, !e.at.IsZero()
	e.mu.Unlock()
	if !known {
		return notify.NewReport(e.now()), ErrItemGone
	}
	if err := do(r); err != nil {
		return r, err
	}
	e.settle()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.told(), nil
}

func (r row) write(db *sql.DB) error {
	at := int64(0)
	if r.dismissed {
		at = 1
	}
	_, err := db.Exec(`INSERT INTO attention_items (kind, subject, since, seen_at, mark, dismissed_at, dismissed_level) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, subject) DO UPDATE SET since = excluded.since, seen_at = excluded.seen_at, mark = excluded.mark,
			dismissed_at = CASE WHEN excluded.dismissed_at = 0 THEN 0 ELSE attention_items.dismissed_at END, dismissed_level = excluded.dismissed_level`,
		r.kind, r.subject, r.since.UnixMilli(), r.seen.UnixMilli(), r.mark, at, r.dismissedLevel)
	return err
}

func readRows(db *sql.DB) (map[key]row, error) {
	res, err := db.Query(`SELECT kind, subject, since, seen_at, mark, dismissed_at, dismissed_level FROM attention_items`)
	if err != nil {
		return nil, err
	}
	defer res.Close()
	out := map[key]row{}
	for res.Next() {
		var r row
		var since, seen, dismissed int64
		if err := res.Scan(&r.kind, &r.subject, &since, &seen, &r.mark, &dismissed, &r.dismissedLevel); err != nil {
			return nil, err
		}
		r.since, r.seen, r.dismissed = time.UnixMilli(since).UTC(), time.UnixMilli(seen).UTC(), dismissed > 0
		out[key{r.kind, r.subject}] = r
	}
	return out, res.Err()
}

func readMuted(db *sql.DB) ([]notify.MutedItem, error) {
	res, err := db.Query(`SELECT kind, subject FROM attention_muted ORDER BY kind, subject`)
	if err != nil {
		return nil, err
	}
	defer res.Close()
	var out []notify.MutedItem
	for res.Next() {
		var m notify.MutedItem
		if err := res.Scan(&m.Kind, &m.Subject); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, res.Err()
}

// PutAside are the containers, by name, whose trouble somebody has put aside:
// no page shows those in red.
func PutAside(ctx context.Context, db *sql.DB) map[string]bool {
	out := map[string]bool{}
	if db == nil {
		return out
	}
	rows, err := db.QueryContext(ctx, `SELECT subject FROM attention_items WHERE dismissed_at > 0 AND kind LIKE 'container_%'
		UNION SELECT subject FROM attention_muted WHERE kind LIKE 'container_%'`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			out[name] = true
		}
	}
	return out
}
