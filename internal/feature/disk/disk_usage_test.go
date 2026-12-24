package disk

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	commonExec "github.com/svrforum/SFPanel/internal/common/exec"
)

func usage(t *testing.T, cmd commonExec.Commander, path string) (*httptest.ResponseRecorder, []DiskUsageEntry) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"path": path, "depth": 1})
	req := httptest.NewRequest(http.MethodPost, "/disks/usage", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := (&Handler{Cmd: cmd}).GetDiskUsage(echo.New().NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Data []DiskUsageEntry `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	return rec, got.Data
}

// With the host's own du: a folder by any name, sizes as the disk has them, and
// the folder asked for as the one entry with the rest inside it.
func TestDiskUsageOfFoldersByAnyName(t *testing.T) {
	root := filepath.Join(t.TempDir(), "my files")
	for _, name := range []string{"내 문서", "two\nlines", "plain"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "plain", "data"), make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	sparse, err := os.Create(filepath.Join(root, "내 문서", "disk.img"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sparse.Truncate(1 << 40); err != nil {
		t.Skipf("no sparse file here: %v", err)
	}
	_ = sparse.Close()

	rec, got := usage(t, commonExec.NewCommander(), root+"/")
	if rec.Code != http.StatusOK || len(got) != 1 {
		t.Fatalf("status %d, %d entries — body=%s", rec.Code, len(got), rec.Body.String())
	}
	if got[0].Path != root {
		t.Errorf("entry is %q, want the folder asked for, %q", got[0].Path, root)
	}
	sizes := map[string]int64{}
	for _, c := range got[0].Children {
		sizes[filepath.Base(c.Path)] = c.Size
	}
	if len(sizes) != 3 {
		t.Fatalf("children = %v, want the three folders", sizes)
	}
	if sizes["plain"] < 1<<20 {
		t.Errorf("plain = %d, want at least the megabyte in it", sizes["plain"])
	}
	if sizes["내 문서"] >= 1<<30 {
		t.Errorf("a file of a terabyte with nothing in it counts as %d", sizes["내 문서"])
	}
}

func TestDiskUsageRefusesARelativePath(t *testing.T) {
	m := &commonExec.MockCommander{}
	rec, _ := usage(t, m, "data")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "INVALID_PATH") {
		t.Errorf("status %d — body=%s, want 400 INVALID_PATH", rec.Code, rec.Body.String())
	}
	if len(m.Calls) != 0 {
		t.Errorf("ran %v for a path it refused", m.Calls)
	}
}

func TestParseDuOutputKeepsEveryLevel(t *testing.T) {
	got := parseDuOutput("1\t/a/b/c\x003\t/a/b\x006\t/a\x00", "/a")
	if len(got) != 1 || len(got[0].Children) != 1 || len(got[0].Children[0].Children) != 1 {
		t.Fatalf("tree = %+v, want /a with /a/b with /a/b/c", got)
	}
	if c := got[0].Children[0].Children[0]; c.Path != "/a/b/c" || c.Size != 1 {
		t.Errorf("innermost = %+v", c)
	}
}
