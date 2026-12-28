package disk

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

// addShare posts one SMB share to a host whose fstab, mount table and
// credentials directory are the test's own.
func addShare(t *testing.T, fstab string, mounted []mountEntry, mp, server, password string, mountErr error) (code int, body string, calls []exec.MockCall) {
	t.Helper()
	oldTable, oldFstab := readMountTable, fstabPath
	t.Cleanup(func() { readMountTable, fstabPath = oldTable, oldFstab })
	readMountTable = func() ([]mountEntry, error) { return mounted, nil }
	fstabPath = filepath.Join(t.TempDir(), "fstab")
	if err := os.WriteFile(fstabPath, []byte(fstab), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.NewMockCommander()
	cmd.SetOutput("exists:mount.cifs", "", nil)
	cmd.SetOutput("mount", "mount error(13): Permission denied", mountErr)
	cmd.SetOutput("nsenter", "mount error(13): Permission denied", mountErr)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`{"type":"cifs","server":"`+server+`","share":"photos","mount_point":"`+mp+`","username":"nas","password":"`+password+`"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	if err := (&Handler{Cmd: cmd}).AddNetShare(echo.New().NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	for _, c := range cmd.Calls {
		if !strings.HasPrefix(c.Name, "exists:") {
			calls = append(calls, c)
		}
	}
	return rec.Code, rec.Body.String(), calls
}

func shareFixture(t *testing.T) (mp, cred, fstab string) {
	t.Helper()
	old := smbCredDir
	smbCredDir = t.TempDir()
	t.Cleanup(func() { smbCredDir = old })
	mp = filepath.Join(t.TempDir(), "photos")
	cred = credentialsPathFor(mp)
	if err := os.WriteFile(cred, []byte("username=nas\npassword=first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return mp, cred, netShareMarker + "\n//nas-one/photos " + mp + " cifs credentials=" + cred + ",_netdev,nofail 0 0\n"
}

// The dialog offers /mnt/<share> as the folder, so "photos" on a second NAS
// took the first one's entry and overwrote its password.
func TestASecondNASDoesNotTakeTheFirstOnesFolder(t *testing.T) {
	mp, cred, fstab := shareFixture(t)
	code, body, calls := addShare(t, fstab, nil, mp, "nas-two", "second", nil)
	if code != http.StatusConflict || !strings.Contains(body, "SHARE_EXISTS") || !strings.Contains(body, `"source":"//nas-one/photos"`) {
		t.Errorf("= %d %s, want SHARE_EXISTS naming the share there", code, body)
	}
	if len(calls) != 0 {
		t.Errorf("ran %v", calls)
	}
	if got, _ := os.ReadFile(cred); !strings.Contains(string(got), "password=first") {
		t.Errorf("the first share's password is now %q", got)
	}
}

func TestAFolderSomethingElseIsMountedOnIsNotCovered(t *testing.T) {
	mp, _, _ := shareFixture(t)
	code, body, calls := addShare(t, "", []mountEntry{{"/dev/sdb1", mp, "ext4"}}, mp, "nas-one", "x", nil)
	if code != http.StatusConflict || !strings.Contains(body, "SHARE_EXISTS") || !strings.Contains(body, `"source":"/dev/sdb1"`) || len(calls) != 0 {
		t.Errorf("= %d %s after %v, want SHARE_EXISTS naming /dev/sdb1 and nothing run", code, body, calls)
	}
}

// A wrong password typed for a share that works must not end the share.
func TestAFailedChangeKeepsTheSavedPassword(t *testing.T) {
	mp, cred, fstab := shareFixture(t)
	code, body, calls := addShare(t, fstab, []mountEntry{{"//nas-one/photos", mp, "cifs"}}, mp, "nas-one", "wrong", errors.New("exit status 32"))
	if code != http.StatusBadRequest || !strings.Contains(body, "SHARE_UNREACHABLE") {
		t.Errorf("= %d %s, want SHARE_UNREACHABLE", code, body)
	}
	if got, _ := os.ReadFile(cred); !strings.Contains(string(got), "password=first") {
		t.Errorf("the saved password is now %q", got)
	}
	var ran []string
	for _, c := range calls {
		ran = append(ran, strings.TrimPrefix(c.Name+" "+strings.Join(c.Args, " "), "nsenter --mount=/proc/1/ns/mnt -- "))
	}
	if len(ran) != 3 || ran[0] != "umount "+mp || !strings.HasPrefix(ran[1], "mount -t cifs") || ran[2] != "mount "+mp {
		t.Errorf("ran %q, want it released, tried, and mounted again as saved", ran)
	}
}

func TestTheSameShareAgainChangesItsPassword(t *testing.T) {
	mp, cred, fstab := shareFixture(t)
	code, body, _ := addShare(t, fstab, []mountEntry{{"//nas-one/photos", mp, "cifs"}}, mp, "nas-one", "second", nil)
	if code != http.StatusOK {
		t.Fatalf("= %d %s", code, body)
	}
	if got, _ := os.ReadFile(cred); !strings.Contains(string(got), "password=second") {
		t.Errorf("the password is still %q", got)
	}
	if got, _ := os.ReadFile(fstabPath); strings.Count(string(got), mp+" ") != 1 {
		t.Errorf("fstab = %s", got)
	}
}

// The refusal was written and the handler went on, answering a second time:
// the page got two JSON documents in one and read neither.
func TestARefusedMountPointIsAnsweredOnce(t *testing.T) {
	old := fstabPath
	fstabPath = filepath.Join(t.TempDir(), "fstab")
	t.Cleanup(func() { fstabPath = old })
	if err := os.WriteFile(fstabPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.NewMockCommander()
	h := &Handler{Cmd: cmd}
	for name, handler := range map[string]echo.HandlerFunc{"remove": h.RemoveNetShare, "mount": h.MountNetShare, "unmount": h.UnmountNetShare} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"mount_point":"/etc"}`))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		if err := handler(echo.New().NewContext(req, rec)); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(rec.Body.String(), `"success"`); n != 1 || rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "INVALID_MOUNTPOINT") {
			t.Errorf("%s: %d with %d answers: %s", name, rec.Code, n, rec.Body)
		}
	}
	if len(cmd.Calls) != 0 {
		t.Errorf("ran %v after refusing", cmd.Calls)
	}
}

// mount(8) exits 0 for an entry marked nofail whose server is unreachable, so
// the panel said "mounted" over an empty folder.
func TestMountingAnUnreachableShareIsNotCalledMounted(t *testing.T) {
	mp, _, fstab := shareFixture(t)
	if err := os.MkdirAll(mp, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(mp), "link")
	if err := os.Symlink(mp, link); err != nil {
		t.Fatal(err)
	}
	fstab += "nas:/srv " + link + " nfs _netdev,nofail 0 0\n"
	oldTable, oldFstab := readMountTable, fstabPath
	t.Cleanup(func() { readMountTable, fstabPath = oldTable, oldFstab })
	fstabPath = filepath.Join(t.TempDir(), "fstab")
	if err := os.WriteFile(fstabPath, []byte(fstab), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		ask     string
		mounted []mountEntry
		code    int
		says    string
	}{
		"nothing there":           {mp, nil, http.StatusBadRequest, "could not connect"},
		"mounted":                 {mp, []mountEntry{{source: "//nas-one/photos", mountPoint: mp}}, http.StatusOK, "mounted"},
		"mounted through a link":  {link, []mountEntry{{source: "nas:/srv", mountPoint: mp}}, http.StatusOK, "mounted"},
		"nothing behind the link": {link, nil, http.StatusBadRequest, "could not connect"},
	} {
		readMountTable = func() ([]mountEntry, error) { return tc.mounted, nil }
		cmd := exec.NewMockCommander()
		cmd.SetOutput("mount", "mount error(111): could not connect to nas-one", nil)
		cmd.SetOutput("nsenter", "mount error(111): could not connect to nas-one", nil)
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"mount_point":"`+tc.ask+`"}`))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		if err := (&Handler{Cmd: cmd}).MountNetShare(echo.New().NewContext(req, rec)); err != nil {
			t.Fatal(err)
		}
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.says) {
			t.Errorf("%s: %d %s, want %d saying %q", name, rec.Code, rec.Body.String(), tc.code, tc.says)
		}
	}
}
