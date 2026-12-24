package system

import (
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/labstack/echo/v4"
)

// stageBeside puts src's bytes in a temporary file in dst's own directory and
// returns its path, so that the rename into place cannot fail for lying on
// another file system. src is moved when it can be and copied when it cannot.
func stageBeside(src, dst string, mode os.FileMode) (string, error) {
	tmp := dst + ".new"
	if err := os.Rename(src, tmp); err != nil {
		if err := copySynced(src, tmp); err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

func copySynced(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// installBeside writes one file into place whole, making its directory.
func installBeside(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := stageBeside(src, dst, mode)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// swapDatabase puts a new database file in place of the one the panel has open.
//
// The old database's -wal and -shm go with it. The panel keeps writing for the
// two seconds until its restart (the audit row of the restore itself, for one),
// and SQLite, seeing that its file has moved, neither folds that WAL in nor
// deletes it at shutdown: the next boot replayed the old database's pages over
// the restored one, and the panel never started again ("database disk image is
// malformed"). They are removed before the rename, so that no crash in between
// leaves the pair, and once more after it, for a WAL a new connection made
// meanwhile. cmd/sfpanel/watchdog.go does the same after its own swap.
func swapDatabase(newPath, dbPath string) error {
	dropSidecars(dbPath)
	if err := os.Rename(newPath, dbPath); err != nil {
		return err
	}
	dropSidecars(dbPath)
	return nil
}

func dropSidecars(dbPath string) {
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
}

// restoreAnswer is what a restore that went through replies with. saved is the
// backup of the state it replaced, "" when none was asked for.
func restoreAnswer(message, saved string, notRestored []string) map[string]any {
	return map[string]any{"message": message, "saved": saved, "not_restored": notRestored}
}

// recordRestore writes the restore into the audit log of the database that is
// about to go in. The row every request leaves is written to the one in use,
// which is the one being replaced, so the log never told of a restore.
func recordRestore(dbPath string, c echo.Context) {
	err := func() error {
		db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(3000)")
		if err != nil {
			return err
		}
		defer db.Close()
		username, _ := c.Get("username").(string)
		// The columns every version's table has.
		_, err = db.Exec("INSERT INTO audit_logs (username, method, path, status, ip) VALUES (?, ?, ?, ?, ?)",
			username, c.Request().Method, c.Request().URL.Path, http.StatusOK, c.RealIP())
		return err
	}()
	if err != nil {
		slog.Warn("restore: not recorded in the audit log", "component", "system", "error", err)
	}
	// Folded in when the last connection closed; an error may leave them.
	dropSidecars(dbPath)
}
