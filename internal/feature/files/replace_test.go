package files

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
)

// otherGroup is a group this process may give a file to, besides its own.
func otherGroup(t *testing.T) int {
	t.Helper()
	groups, err := os.Getgroups()
	if err != nil {
		t.Skip(err)
	}
	for _, g := range groups {
		if g != os.Getegid() {
			return g
		}
	}
	t.Skip("this user has one group only")
	return 0
}

func ownership(t *testing.T, path string) (gid int, mode os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return int(info.Sys().(*syscall.Stat_t).Gid), info.Mode().Perm()
}

func TestASaveKeepsTheOwnerModeAndTheirOwnBackup(t *testing.T) {
	gid := otherGroup(t)
	path := filepath.Join(t.TempDir(), "app.conf")
	if err := os.WriteFile(path, []byte("one\n"), 0o664); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Chown(path, -1, gid), os.Chmod(path, 0o664), os.WriteFile(path+".bak", []byte("mine\n"), 0o600),
		os.WriteFile(path+".sfpanel.bak", []byte("zero\n"), 0o600)); err != nil { // the copy 0.108.0 left
		t.Fatal(err)
	}

	if rec := callWriteFile(t, &Handler{}, path, "two\n"); rec.Code != http.StatusOK {
		t.Fatalf("answered %d: %s", rec.Code, rec.Body)
	}

	if g, m := ownership(t, path); g != gid || m != 0o664 {
		t.Errorf("after the save: group %d mode %o, want %d 664", g, m, gid)
	}
	hidden := filepath.Join(filepath.Dir(path), ".app.conf.sfpanel.bak")
	for name, want := range map[string]string{path: "two\n", path + ".bak": "mine\n", hidden: "one\n"} {
		if got, _ := os.ReadFile(name); string(got) != want {
			t.Errorf("%s holds %q, want %q", filepath.Base(name), got, want)
		}
	}
	// What a program that reads the whole folder is given: * and *.conf alike.
	if got, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "[^.]*")); len(got) != 2 {
		t.Errorf("the folder shows %q, want the file and their own backup", got)
	}
}

// halfway stands for the disk that fills: some bytes, then an error.
type halfway struct{ sent bool }

func (h *halfway) Read(p []byte) (int, error) {
	if h.sent {
		return 0, syscall.ENOSPC
	}
	h.sent = true
	return copy(p, "half"), nil
}

func TestAReplacementThatFailsLeavesTheOriginal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.txt")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := replaceFile(path, &halfway{}, nil); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("err = %v, want ENOSPC", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "original" {
		t.Errorf("the original holds %q", got)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func get(t *testing.T, h echo.HandlerFunc, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := h(echo.New().NewContext(httptest.NewRequest(http.MethodGet, target, nil), rec)); err != nil {
		t.Fatal(err)
	}
	return rec
}

// EUC-KR past the first 8 KB: opened as text, one save would have written
// U+FFFD over it.
func TestAFileThatIsNotUTF8FurtherDownIsNotOpenedAsText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.conf")
	body := append(bytes.Repeat([]byte("key = value\n"), 1000), 0xc7, 0xd1, 0xb1, 0xdb, '\n')
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	rec := get(t, (&Handler{}).ReadFile, "/files/read?path="+path)
	if rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), response.ErrNotTextFile) {
		t.Errorf("answered %d: %.120s", rec.Code, rec.Body)
	}
}

func TestChmodLeavesSetgidAndStickyAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	if err := errors.Join(os.Mkdir(dir, 0o755), os.Chmod(dir, 0o755|os.ModeSticky)); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(dir)
	if err := chmodKeepingSpecial(dir, info, 0o775); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(dir); after.Mode()&os.ModeSticky == 0 || after.Mode().Perm() != 0o775 {
		t.Errorf("mode is %v", after.Mode())
	}
}

// A writer that takes the headers and then no more, as a disk that fills
// before the archive's closing blocks does.
type fullAfter struct{ left int }

func (f *fullAfter) Write(p []byte) (int, error) {
	if f.left -= len(p); f.left < 0 {
		return 0, syscall.ENOSPC
	}
	return len(p), nil
}

func TestAnArchiveWhoseLastBlocksFailIsAFailure(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, write := range map[string]func(io.Writer, []string) error{"zip": writeZip, "tar.gz": writeTarGz} {
		if err := write(&fullAfter{left: 10}, []string{src}); !errors.Is(err, syscall.ENOSPC) {
			t.Errorf("%s: err = %v, want ENOSPC", name, err)
		}
	}
}

func TestFilesOfOneNameStayApartInAnArchive(t *testing.T) {
	root := t.TempDir()
	var paths []string
	for _, app := range []string{"one", "two"} {
		p := filepath.Join(root, "stacks", app, "docker-compose.yml")
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(app), 0o644)); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	archive := filepath.Join(root, "out.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(writeZip(f, paths), f.Close()); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "dest")
	if _, err := extractZip(archive, dest); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"one", "two"} {
		if got, _ := os.ReadFile(filepath.Join(dest, app, "docker-compose.yml")); string(got) != app {
			t.Errorf("%s came out as %q", app, got)
		}
	}
	if got := commonParent([]string{"/a/b/c", "/a/bc/d"}); got != "/a" {
		t.Errorf("common parent of /a/b/c and /a/bc/d is %q", got)
	}
}

func TestExtractionCountsTheLinksItRefuses(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "links.tar.gz")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := errors.Join(
		tw.WriteHeader(&tar.Header{Name: "current", Typeflag: tar.TypeSymlink, Linkname: "v2", Mode: 0o777}),
		tw.WriteHeader(&tar.Header{Name: "v2", Typeflag: tar.TypeReg, Mode: 0o644}),
		tw.Close(), gz.Close(), os.WriteFile(archive, buf.Bytes(), 0o644),
	); err != nil {
		t.Fatal(err)
	}
	got, err := extractTar(archive, filepath.Join(dir, "dest"))
	if err != nil || got != (extracted{entries: 1, skipped: 1}) {
		t.Errorf("extracted %+v (%v), want 1 written and 1 skipped", got, err)
	}
}

func TestACopyKeepsLinksAsLinks(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "app")
	if err := errors.Join(os.Mkdir(src, 0o755), os.WriteFile(filepath.Join(src, "v2"), []byte("x"), 0o644), os.Symlink("v2", filepath.Join(src, "current"))); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Lstat(src)
	dst := filepath.Join(dir, "copy")
	if err := copyRecursive(src, dst, info, false); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(filepath.Join(dst, "current")); err != nil || to != "v2" {
		t.Errorf("the copied link points to %q (%v)", to, err)
	}
}

func TestTrashNames(t *testing.T) {
	trashRootOverride = t.TempDir()
	t.Cleanup(func() { trashRootOverride = "" })
	id := sanitizeTrashName(strings.Repeat("회의록", 20) + ".txt")
	raw, _ := json.Marshal(id)
	var back string
	if json.Unmarshal(raw, &back) != nil || back != id {
		t.Errorf("the id does not survive the trip to the page and back: %q -> %q", id, back)
	}

	// A deleted file may itself be called *.meta.json.
	doomed := filepath.Join(t.TempDir(), "app.meta.json")
	if err := os.WriteFile(doomed, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := moveToTrash(doomed); !ok || err != nil {
		t.Fatalf("moveToTrash = %v, %v", ok, err)
	}
	rec := get(t, (&Handler{}).ListTrash, "/files/trash")
	if n := strings.Count(rec.Body.String(), `"id"`); n != 1 || !strings.Contains(rec.Body.String(), doomed) {
		t.Errorf("the trash lists %d entries: %s", n, rec.Body)
	}
}

func TestADeadLinkCanBeDeletedAndAFolderLinkSearched(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	link := filepath.Join(dir, "link")
	dead := filepath.Join(dir, "dead")
	if err := errors.Join(os.Mkdir(real, 0o755), os.WriteFile(filepath.Join(real, "needle.txt"), nil, 0o644), os.Symlink(real, link), os.Symlink("/nowhere", dead)); err != nil {
		t.Fatal(err)
	}
	if rec := get(t, (&Handler{}).DeletePath, "/files?permanent=true&path="+dead); rec.Code != http.StatusOK {
		t.Errorf("deleting a dead link answered %d: %s", rec.Code, rec.Body)
	}
	rec := get(t, (&Handler{}).SearchFiles, "/files/search?q=needle&path="+link)
	if !strings.Contains(rec.Body.String(), filepath.Join(link, "needle.txt")) {
		t.Errorf("searching a folder through its link found nothing: %s", rec.Body)
	}
}

// A link to a file could be neither opened nor downloaded: both refuse a link
// itself, and nothing said where it led.
func TestAListingSaysWhichFileALinkLeadsTo(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dir, "real.conf")
	if err := errors.Join(os.WriteFile(real, []byte("12345"), 0o644), os.Symlink("real.conf", filepath.Join(dir, "enabled.conf")), os.Symlink("/nowhere", filepath.Join(dir, "dead"))); err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]string{"list": "/files?path=" + dir, "search": "/files/search?q=enabled&path=" + dir} {
		handler := (&Handler{}).ListDir
		if name == "search" {
			handler = (&Handler{}).SearchFiles
		}
		body := get(t, handler, h).Body.String()
		if !strings.Contains(body, `"linkPath":"`+real+`"`) || !strings.Contains(body, `"linkTarget":"real.conf"`) {
			t.Errorf("%s: %s", name, body)
		}
		if name == "list" && strings.Count(body, "linkPath") != 1 {
			t.Errorf("a dead link leads somewhere: %s", body)
		}
	}
}

// A folder's listing leaves out what may not be read, so that its size and
// time are not given away. A search listed it.
func TestASearchLeavesOutWhatTheFolderDoes(t *testing.T) {
	if _, err := os.Stat("/etc/shadow"); err != nil {
		t.Skip("no /etc/shadow here")
	}
	if body := get(t, (&Handler{}).SearchFiles, "/files/search?q=shadow&path=/etc").Body.String(); strings.Contains(body, `"/etc/shadow"`) {
		t.Errorf("listed: %s", body)
	}
}

func TestASearchFromAboveStaysOutOfTheKernelsFolders(t *testing.T) {
	if _, err := os.Stat("/proc/self/status"); err != nil {
		t.Skip("no /proc here")
	}
	was := kernelDirs
	defer func() { kernelDirs = was }()
	dir := t.TempDir()
	inside := filepath.Join(dir, "proc")
	if err := errors.Join(os.Mkdir(inside, 0o755), os.WriteFile(filepath.Join(inside, "needle"), nil, 0o644), os.WriteFile(filepath.Join(dir, "needle"), nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	kernelDirs = []string{inside}
	search := func(path string) string {
		return get(t, (&Handler{}).SearchFiles, "/files/search?q=needle&path="+path).Body.String()
	}
	if body := search(dir); !strings.Contains(body, `"count":1`) || !strings.Contains(body, `"timed_out":false`) {
		t.Errorf("from above: %s", body)
	}
	if body := search(inside); !strings.Contains(body, `"count":1`) {
		t.Errorf("from inside: %s", body)
	}
}

func TestASaveAnswersTheTimeTheNextOneNeeds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.conf")
	req := httptest.NewRequest(http.MethodPost, "/files/write", strings.NewReader(`{"path":"`+path+`","content":"a"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := (&Handler{}).WriteFile(echo.New().NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	stamp, _ := info.ModTime().MarshalJSON()
	if !strings.Contains(rec.Body.String(), `"modTime":`+string(stamp)) {
		t.Errorf("answered %s, the file is of %s", rec.Body, stamp)
	}
}
