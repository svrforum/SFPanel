package system

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	sfdb "github.com/svrforum/SFPanel/internal/db"
)

// liveArchive opens a real database for h, puts one setting in it and returns
// an archive of that state.
func liveArchive(t *testing.T, h *Handler) []byte {
	t.Helper()
	_ = os.Remove(h.DBPath)
	live, err := sfdb.Open(h.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { live.Close() })
	h.DB = live
	if err := os.WriteFile(h.ConfigPath, []byte("server:\n  port: 3628\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := live.Exec("INSERT INTO settings (key, value) VALUES ('at_backup', '1')"); err != nil {
		t.Fatal(err)
	}
	snap, clean, err := snapshotDBForBackup(live, h.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	var buf bytes.Buffer
	if err := writeBackupArchive(&buf, snap, h.ConfigPath, h.ComposePath); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func settingCount(t *testing.T, dbPath, key string) int {
	t.Helper()
	db, err := sfdb.Open(dbPath)
	if err != nil {
		t.Fatalf("the next boot cannot open the database: %v", err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM settings WHERE key = ?", key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The panel writes on for two seconds after the swap (the audit row of the
// restore itself), into the WAL of the database that is no longer there. Left
// behind, that WAL was replayed over the restored database at the next boot,
// which then failed for good: "database disk image is malformed".
func TestARestoredDatabaseOpensAtTheNextBoot(t *testing.T) {
	h, _ := restoreHandler(t)
	archive := liveArchive(t, h)
	if _, err := h.DB.Exec("INSERT INTO settings (key, value) VALUES ('after_backup', '1')"); err != nil {
		t.Fatal(err)
	}

	if rec := runRestore(t, h, archive); rec.Code != http.StatusOK {
		t.Fatalf("restore answered %d: %s", rec.Code, rec.Body)
	}
	if _, err := h.DB.Exec("INSERT INTO audit_logs (username, method, path, status) VALUES ('admin', 'POST', '/api/v1/system/restore', 200)"); err != nil {
		t.Logf("late write refused: %v", err)
	}
	sfdb.OptimizeOnShutdown(h.DB)
	h.DB.Close()

	if got := settingCount(t, h.DBPath, "at_backup"); got != 1 {
		t.Errorf("the backup's setting is there %d times, want 1", got)
	}
	if got := settingCount(t, h.DBPath, "after_backup"); got != 0 {
		t.Errorf("a setting saved after the backup survived the restore")
	}
	if got := settingCount(t, h.DBPath+".bak", "after_backup"); got != 1 {
		t.Errorf("the copy kept of the replaced database lacks its latest setting")
	}
}

// /var on its own partition, or stacks on a data disk: a rename from beside
// the database cannot reach either. The config's failed the restore after the
// database had been swapped; the stacks' was skipped without a word.
func TestARestoreReachesOtherFileSystems(t *testing.T) {
	other, err := os.MkdirTemp("/dev/shm", "sfpanel-restore-test-*")
	if err != nil {
		t.Skipf("no second file system to restore onto: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(other) })
	h, dir := restoreHandler(t)
	var here, there syscall.Stat_t
	if syscall.Stat(dir, &here) != nil || syscall.Stat(other, &there) != nil || here.Dev == there.Dev {
		t.Skip("/dev/shm is the test's own file system")
	}
	h.ConfigPath = filepath.Join(other, "config.yaml")
	h.ComposePath = filepath.Join(other, "stacks")
	stack := filepath.Join(h.ComposePath, "app", "docker-compose.yml")
	if err := os.MkdirAll(filepath.Dir(stack), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stack, []byte("services: {good: {}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := liveArchive(t, h)
	os.WriteFile(stack, []byte("broken since\n"), 0o644)
	os.WriteFile(h.ConfigPath, []byte("server:\n  port: 1\n"), 0o600)

	if rec := runRestore(t, h, archive); rec.Code != http.StatusOK {
		t.Fatalf("restore answered %d: %s", rec.Code, rec.Body)
	}
	if got, _ := os.ReadFile(h.ConfigPath); !bytes.Contains(got, []byte("3628")) {
		t.Errorf("config not restored: %q", got)
	}
	if got, _ := os.ReadFile(stack); !bytes.Contains(got, []byte("good")) {
		t.Errorf("stack file not restored: %q", got)
	}
}

func TestARestoreNamesTheStackFilesItCouldNotWrite(t *testing.T) {
	h, _ := restoreHandler(t)
	// A directory where the file belongs: nothing renames over it.
	if err := os.MkdirAll(filepath.Join(h.ComposePath, "app", "docker-compose.yml", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec := runRestore(t, h, buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
		{name: "compose/app/docker-compose.yml", typeflag: tar.TypeReg, body: []byte("services: {}\n")},
	}))
	var body struct {
		Data struct {
			NotRestored []string `json:"not_restored"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.NotRestored) != 1 || body.Data.NotRestored[0] != "app/docker-compose.yml" {
		t.Errorf("not_restored = %v", body.Data.NotRestored)
	}
}

// The schedule records a backup of any size as good; the restore refused a
// database over 100 MB, which a few months of metrics reach.
func TestARestoreTakesADatabaseOver100MB(t *testing.T) {
	h, _ := restoreHandler(t)
	_ = os.Remove(h.DBPath)
	live, err := sfdb.Open(h.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.Exec("INSERT INTO settings (key, value) VALUES ('big', zeroblob(110*1024*1024))"); err != nil {
		t.Fatal(err)
	}
	live.Close()
	archive := liveArchiveOf(t, h.DBPath)
	if rec := runRestore(t, h, archive); rec.Code != http.StatusOK {
		t.Fatalf("restore answered %d: %s", rec.Code, rec.Body)
	}
}

func liveArchiveOf(t *testing.T, dbPath string) []byte {
	t.Helper()
	body, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	return buildTarGz(t, []tarEntry{{name: "sfpanel.db", typeflag: tar.TypeReg, body: body}})
}
