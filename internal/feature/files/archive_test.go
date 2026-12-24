package files

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
)

// safeJoin is the Zip Slip defence and the whole reason extraction needs care:
// an entry named ../../etc/cron.d/x writes outside the directory the operator
// chose, and an absolute name does the same.
func TestSafeJoinRefusesEscapes(t *testing.T) {
	dest := "/tmp/extract-here"
	escapes := []string{
		"../evil",
		"../../etc/cron.d/backdoor",
		"a/../../../etc/passwd",
		"./../sneaky",
		"",
	}
	for _, name := range escapes {
		if got, err := safeJoin(dest, name); err == nil {
			t.Errorf("safeJoin(%q) allowed a write to %q", name, got)
		}
	}

	// A sibling directory whose name merely starts with the destination is not
	// inside it — the separator in the prefix check is what stops this.
	if _, err := safeJoin("/tmp/dest", "../dest-evil/x"); err == nil {
		t.Error("safeJoin allowed /tmp/dest-evil to pass as a child of /tmp/dest")
	}
}

// An absolute entry name is contained rather than refused: filepath.Join makes
// "/etc/passwd" land at "<dest>/etc/passwd", which is inside the directory the
// operator chose. That is what GNU tar does when it says "removing leading /
// from member names", and it is the safe outcome — the entry is written where
// the extraction was asked to write, not where the archive asked for.
func TestSafeJoinContainsAbsoluteEntryNames(t *testing.T) {
	dest := "/tmp/extract-here"
	for _, name := range []string{"/etc/passwd", "/absolute/anywhere", "/etc/sfpanel/config.yaml"} {
		got, err := safeJoin(dest, name)
		if err != nil {
			t.Errorf("safeJoin(%q) errored: %v", name, err)
			continue
		}
		if !strings.HasPrefix(got, dest+"/") {
			t.Errorf("safeJoin(%q) = %q, which escapes %q", name, got, dest)
		}
	}
}

func TestSafeJoinAllowsOrdinaryEntries(t *testing.T) {
	dest := "/tmp/extract-here"
	for _, name := range []string{"file.txt", "dir/file.txt", "a/b/c/deep.txt", "./file.txt"} {
		got, err := safeJoin(dest, name)
		if err != nil {
			t.Errorf("safeJoin(%q) refused an ordinary entry: %v", name, err)
			continue
		}
		if !strings.HasPrefix(got, dest) {
			t.Errorf("safeJoin(%q) = %q, which is outside %q", name, got, dest)
		}
	}
}

func writeTarball(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{
			Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
}

// The end-to-end version: a real archive carrying a traversal entry must not
// write outside the destination, whatever safeJoin does in isolation.
func TestExtractTarRefusesTraversalEntry(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "evil.tar.gz")
	dest := filepath.Join(dir, "dest")
	writeTarball(t, archive, map[string]string{"../escaped.txt": "pwned"})

	if _, err := extractTar(archive, dest); err == nil {
		t.Fatal("extraction of a traversal entry succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, "escaped.txt")); err == nil {
		t.Error("a file was written outside the destination directory")
	}
}

func TestExtractTarRoundTrip(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "ok.tar.gz")
	dest := filepath.Join(dir, "dest")
	writeTarball(t, archive, map[string]string{
		"compose.yml":   "services:\n",
		"conf/app.conf": "key = value\n",
	})

	count, err := extractTar(archive, dest)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if count.entries != 2 || count.skipped != 0 {
		t.Errorf("extracted %+v, want 2 entries and none skipped", count)
	}
	got, err := os.ReadFile(filepath.Join(dest, "conf", "app.conf"))
	if err != nil {
		t.Fatalf("nested entry missing: %v", err)
	}
	if string(got) != "key = value\n" {
		t.Errorf("content = %q", got)
	}
}

func TestExtractZipRefusesTraversalEntry(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "evil.zip")
	dest := filepath.Join(dir, "dest")

	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../escaped.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("pwned")); err != nil {
		t.Fatal(err)
	}
	zw.Close()
	f.Close()

	if _, err := extractZip(archive, dest); err == nil {
		t.Fatal("extraction of a traversal entry succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, "escaped.txt")); err == nil {
		t.Error("a file was written outside the destination directory")
	}
}

// A zip bomb is a few kilobytes that expands to gigabytes. Without a ceiling
// the first one to arrive fills the filesystem the panel itself runs on.
func TestWriteExtractedRespectsTheBudget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "big.bin")

	if _, err := writeExtracted(target, strings.NewReader(strings.Repeat("a", 100)), 0o644, 0); err == nil {
		t.Error("an exhausted budget still wrote")
	}
	if _, err := writeExtracted(target, strings.NewReader(strings.Repeat("a", 100)), 0o644, 50); err == nil {
		t.Error("content larger than the remaining budget was accepted")
	}

	n, err := writeExtracted(target, strings.NewReader("small"), 0o644, 1000)
	if err != nil {
		t.Fatalf("a file inside the budget was refused: %v", err)
	}
	if n != 5 {
		t.Errorf("wrote %d bytes, want 5", n)
	}
}

// The symlink variant of Zip Slip, which the containment check alone does not
// stop and which an earlier revision of this file was exploitable to.
//
// An archive holds two entries:
//
//	evil              -> /somewhere/outside   (symlink)
//	evil/planted.txt                          (regular file)
//
// Both are lexically inside the destination, so safeJoin passes both. Writing
// the second follows the first and lands outside. The fix refuses to create
// link entries at all; this proves the bytes stay put.
func TestExtractRefusesSymlinkTraversal(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "dest")
	archive := filepath.Join(dir, "evil.tar.gz")

	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "evil", Typeflag: tar.TypeSymlink, Linkname: outside, Mode: 0o777}); err != nil {
		t.Fatal(err)
	}
	body := "PWNED"
	if err := tw.WriteHeader(&tar.Header{Name: "evil/planted.txt", Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	f.Close()

	if _, err := extractTar(archive, dest); err != nil {
		t.Logf("extraction reported: %v", err)
	}
	if data, rerr := os.ReadFile(filepath.Join(outside, "planted.txt")); rerr == nil {
		t.Fatalf("escaped the destination: wrote %q outside it", data)
	}
	// The link entry must have been ignored rather than created. What is at
	// that name afterwards is an ordinary directory, made on the way to the
	// second entry — which is the safe outcome: the file lands inside the
	// destination instead of following a link out of it.
	if info, lerr := os.Lstat(filepath.Join(dest, "evil")); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		t.Error("a symlink entry was created; link entries are refused")
	}
	if data, rerr := os.ReadFile(filepath.Join(dest, "evil", "planted.txt")); rerr != nil || string(data) != "PWNED" {
		t.Errorf("the file should have landed inside the destination; got %q, %v", data, rerr)
	}
}

// The archive can no longer create a link, but one may already be there —
// left by an earlier extraction or by anything else on the box. os.MkdirAll
// follows an existing symlink component without comment.
func TestExtractRefusesPreExistingSymlinkInPath(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dest, "evil")); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(dir, "ordinary.tar.gz")
	writeTarball(t, archive, map[string]string{"evil/planted.txt": "PWNED"})

	if _, err := extractTar(archive, dest); err == nil {
		t.Error("extraction through a pre-existing symlink was allowed")
	}
	if data, rerr := os.ReadFile(filepath.Join(outside, "planted.txt")); rerr == nil {
		t.Fatalf("escaped through a pre-existing symlink: wrote %q outside dest", data)
	}
}

// Extraction removes what stands at a name before it writes there, and nothing
// keeps it. It used to do so without a word, into whatever folder was named.
func TestExtractionAsksBeforeItReplaces(t *testing.T) {
	files := map[string]string{"compose.yml": "new\n", "conf/app.conf": "new\n", "conf/other.conf": "new\n", "readme.md": "new\n"}
	for _, kind := range []string{"a.tar.gz", "a.zip"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			archive, dest := filepath.Join(dir, kind), filepath.Join(dir, "app")
			if strings.HasSuffix(kind, ".zip") {
				zipFrom(t, archive, files)
			} else {
				writeTarball(t, archive, files)
			}
			if err := errors.Join(os.MkdirAll(filepath.Join(dest, "conf"), 0o755),
				os.WriteFile(filepath.Join(dest, "compose.yml"), []byte("mine\n"), 0o644),
				os.Symlink("elsewhere", filepath.Join(dest, "conf", "app.conf"))); err != nil {
				t.Fatal(err)
			}

			rec := callExtract(t, archive, dest, false)
			var body struct {
				Error struct {
					Code    string            `json:"code"`
					Details map[string]string `json:"details"`
				} `json:"error"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			named := strings.Split(body.Error.Details["names"], "\n")
			slices.Sort(named)
			if rec.Code != http.StatusConflict || body.Error.Code != response.ErrDestinationExists ||
				body.Error.Details["count"] != "2" || !slices.Equal(named, []string{"compose.yml", "conf/app.conf"}) {
				t.Fatalf("answered %d %s, want 409 %s naming the two files there", rec.Code, rec.Body, response.ErrDestinationExists)
			}
			if got, _ := os.ReadFile(filepath.Join(dest, "compose.yml")); string(got) != "mine\n" {
				t.Errorf("compose.yml holds %q though nobody agreed", got)
			}
			if _, err := os.Stat(filepath.Join(dest, "readme.md")); err == nil {
				t.Error("part of the archive was written before the question")
			}

			if rec := callExtract(t, archive, dest, true); rec.Code != http.StatusOK {
				t.Fatalf("told to go ahead it answered %d %s", rec.Code, rec.Body)
			}
			for name, want := range files {
				if got, _ := os.ReadFile(filepath.Join(dest, name)); string(got) != want {
					t.Errorf("%s holds %q", name, got)
				}
			}
		})
	}
}

// Into a folder that is new, empty, or holds other things there is no question.
func TestExtractionWithNothingInTheWay(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.tar.gz")
	writeTarball(t, archive, map[string]string{"compose.yml": "new\n", "conf/app.conf": "new\n"})
	busy := filepath.Join(dir, "busy")
	if err := errors.Join(os.MkdirAll(filepath.Join(busy, "conf"), 0o755), os.WriteFile(filepath.Join(busy, "notes.txt"), nil, 0o644), os.Mkdir(filepath.Join(dir, "empty"), 0o755)); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{filepath.Join(dir, "new"), filepath.Join(dir, "empty"), busy} {
		if rec := callExtract(t, archive, dest, false); rec.Code != http.StatusOK {
			t.Errorf("into %s it answered %d %s", filepath.Base(dest), rec.Code, rec.Body)
		}
	}
}

func callExtract(t *testing.T, archive, dest string, overwrite bool) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"path": archive, "dest": dest, "overwrite": overwrite})
	req := httptest.NewRequest(http.MethodPost, "/files/extract", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := (&Handler{}).ExtractArchive(echo.New().NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	return rec
}

func zipFrom(t *testing.T, path string, files map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(zw.Close(), os.WriteFile(path, buf.Bytes(), 0o644)); err != nil {
		t.Fatal(err)
	}
}
