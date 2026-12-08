package system

import (
	"archive/tar"
	"database/sql"
	"net/http"
	"path/filepath"
	"testing"

	sfdb "github.com/svrforum/SFPanel/internal/db"
)

// A restore refused for its config.yaml had already swapped the database in.
// The running panel kept writing to the old, unlinked file, so whatever it
// saved between the refusal and the next restart was lost.
func TestRefusedRestoreLeavesTheLiveDatabaseInPlace(t *testing.T) {
	dir := t.TempDir()
	h, _ := restoreHandler(t)
	h.DBPath = filepath.Join(dir, "live.db")
	live, err := sfdb.Open(h.DBPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	h.DB = live

	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
		// Port 0 is refused by validateStagedConfig.
		{name: "config.yaml", typeflag: tar.TypeReg, body: []byte("server:\n  port: 0\n")},
	})
	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want the 400 refusal, got %d %s", rec.Code, rec.Body.String())
	}

	// The panel keeps serving: an operator saves a setting.
	if _, err := live.Exec(`INSERT INTO settings (key, value) VALUES ('after-refusal', '1')`); err != nil {
		t.Fatalf("write after refusal: %v", err)
	}
	live.Close()

	// Restart.
	re, err := sql.Open("sqlite", h.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer re.Close()
	var n int
	if err := re.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'after-refusal'`).Scan(&n); err != nil {
		t.Fatalf("read after restart: %v", err)
	}
	if n != 1 {
		t.Error("the setting saved after a refused restore is gone after a restart")
	}
}
