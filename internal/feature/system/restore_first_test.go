package system

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	sfdb "github.com/svrforum/SFPanel/internal/db"
)

func restoreWith(t *testing.T, h *Handler, archive []byte, query string) (int, string, map[string]string, map[string]any) {
	t.Helper()
	req := newRestoreRequest(t, archive)
	req.URL.RawQuery = query
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.Set("username", "alice")
	if err := h.RestoreBackup(c); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Data  map[string]any `json:"data"`
		Error struct {
			Code    string            `json:"code"`
			Details map[string]string `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return rec.Code, out.Error.Code, out.Error.Details, out.Data
}

// fromArchive is one entry of a backup file, "" when it has none.
func fromArchive(t *testing.T, path, name string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	for tr := tar.NewReader(gz); ; {
		hdr, err := tr.Next()
		if err == io.EOF {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Name == name {
			data, _ := io.ReadAll(tr)
			return string(data)
		}
	}
}

// A restore writes over every stack's compose file and .env. What was there
// had no copy, and the question did not say so.
func TestARestoreFirstKeepsWhatItReplaces(t *testing.T) {
	h, _ := restoreHandler(t)
	env := filepath.Join(h.ComposePath, "app", ".env")
	if err := os.MkdirAll(filepath.Dir(env), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{".env": "TAG=1\n", "docker-compose.yml": "services: {}\n"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(env), name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	archive := liveArchive(t, h)
	if err := os.WriteFile(env, []byte("TAG=2 edited since\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	status, _, _, data := restoreWith(t, h, archive, "")
	if status != http.StatusOK {
		t.Fatalf("restore answered %d: %v", status, data)
	}
	if got, _ := os.ReadFile(env); string(got) != "TAG=1\n" {
		t.Fatalf(".env = %q, want the archive's", got)
	}
	saved, _ := data["saved"].(string)
	if !backupFileRe.MatchString(saved) {
		t.Fatalf("saved = %q, want the name of a backup the page lists", saved)
	}
	if got := fromArchive(t, filepath.Join(h.backupDir(), saved), "compose/app/.env"); got != "TAG=2 edited since\n" {
		t.Errorf("the backup made first has .env %q, want what was there before the restore", got)
	}

	// And the restore is in the log of the database that is there now.
	h.DB.Close()
	db, err := sfdb.Open(h.DBPath)
	if err != nil {
		t.Fatalf("the next boot cannot open the database: %v", err)
	}
	defer db.Close()
	var user, path string
	if err := db.QueryRow("SELECT username, path FROM audit_logs ORDER BY id DESC LIMIT 1").Scan(&user, &path); err != nil {
		t.Fatalf("no audit row for the restore: %v", err)
	}
	if user != "alice" || path != "/api/v1/system/restore" {
		t.Errorf("audit row = %s %s", user, path)
	}
}

// With no room for the copy, or with a database too broken to be copied, the
// restore stops before anything is touched and goes on only when told to.
func TestARestoreStopsWhenThePresentStateCannotBeKept(t *testing.T) {
	h, _ := restoreHandler(t)
	archive := liveArchive(t, h)
	// A file where the backups' folder belongs.
	if err := os.WriteFile(h.backupDir(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(h.ConfigPath)
	if err := os.WriteFile(h.ConfigPath, append(before, []byte("# now\n")...), 0o600); err != nil {
		t.Fatal(err)
	}

	status, code, details, _ := restoreWith(t, h, archive, "")
	if status != http.StatusConflict || code != response.ErrRestoreSaveFirstFailed || details["reason"] == "" {
		t.Fatalf("answered %d %s %v, want 409 %s with a reason", status, code, details, response.ErrRestoreSaveFirstFailed)
	}
	if got, _ := os.ReadFile(h.ConfigPath); !bytes.Contains(got, []byte("# now")) {
		t.Error("the config was replaced although the restore stopped")
	}

	if status, code, _, _ := restoreWith(t, h, archive, "save_first=0"); status != http.StatusOK {
		t.Fatalf("told to go on: %d %s", status, code)
	}
	if got, _ := os.ReadFile(h.ConfigPath); bytes.Contains(got, []byte("# now")) {
		t.Error("told to go on, the restore did not replace the config")
	}
}

// Every download is called sfpanel-backup-<date>: one manager's, restored on
// another, gave that one its ID, name and address at the next start.
func TestAnotherManagersBackupIsRefused(t *testing.T) {
	archive := func(config string) []byte {
		return buildTarGz(t, []tarEntry{
			{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
			{name: "config.yaml", typeflag: tar.TypeReg, body: []byte(config)},
		})
	}
	own := strings.Replace(strings.Replace(managerArchiveConfig, "node_id: m1", "node_id: m2", 1), "node_name: manager", "node_name: beta-node", 1)
	for _, tc := range []struct {
		label, live, archived string
		refused               bool
	}{
		{"another manager's", own, managerArchiveConfig, true},
		{"its own", own, own, false},
		// How a lost manager is brought back: on a server that is in no cluster.
		{"a manager's, on a server in no cluster", "server:\n  port: 3628\n", managerArchiveConfig, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			h, _ := restoreHandler(t)
			if err := os.WriteFile(h.ConfigPath, []byte(tc.live), 0o600); err != nil {
				t.Fatal(err)
			}
			status, code, details, _ := restoreWith(t, h, archive(tc.archived), "")
			if tc.refused {
				if status != http.StatusBadRequest || code != response.ErrRestoreOtherServersBackup || details["name"] != "manager" {
					t.Errorf("answered %d %s %v, want 400 %s naming it", status, code, details, response.ErrRestoreOtherServersBackup)
				}
				if got, _ := os.ReadFile(h.ConfigPath); string(got) != tc.live {
					t.Error("the live config was replaced")
				}
				if _, err := os.Stat(h.backupDir()); err == nil {
					t.Error("a refused restore left a backup behind")
				}
				return
			}
			if status != http.StatusOK {
				t.Errorf("answered %d %s, want it restored", status, code)
			}
		})
	}
}

// Docker makes a folder where a bind-mounted file is missing. One of those
// named docker-compose.yml made every backup fail, the first step of a restore
// included.
func TestABackupPassesOverAFolderNamedLikeAComposeFile(t *testing.T) {
	h, _ := restoreHandler(t)
	if err := os.MkdirAll(filepath.Join(h.ComposePath, "odd", "docker-compose.yml", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h.ComposePath, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.ComposePath, "app", "compose.yaml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := createBackupFile(nil, h.backupDir(), h.DBPath, h.ConfigPath, h.ComposePath)
	if err != nil {
		t.Fatalf("the backup failed: %v", err)
	}
	if got := fromArchive(t, filepath.Join(h.backupDir(), name), "compose/app/compose.yaml"); got != "services: {}\n" {
		t.Errorf("the other stack's file = %q", got)
	}
}
