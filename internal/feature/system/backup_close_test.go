package system

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fullDisk takes the gzip header and then has no room.
type fullDisk struct{ n int }

func (w *fullDisk) Write(p []byte) (int, error) {
	if w.n >= 10 {
		return 0, errors.New("no space left on device")
	}
	w.n += len(p)
	return len(p), nil
}

// The archive's last blocks are written when it is closed. A failure there
// was dropped and the cut-off file was recorded as a good backup.
func TestBackupArchiveReportsAFailedFinalWrite(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "sfpanel.db")
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(db, make([]byte, 64*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("server:\n  port: 3628\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeBackupArchive(&fullDisk{}, db, cfg, ""); err == nil {
		t.Fatal("every write after the header failed and the archive was reported written")
	}
}
