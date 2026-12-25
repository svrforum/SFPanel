package packages

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

func TestPendingUpdatesFetchesNothingAndSaysWhatIsOwed(t *testing.T) {
	old := rebootRequiredFile
	t.Cleanup(func() { rebootRequiredFile = old })
	rebootRequiredFile = filepath.Join(t.TempDir(), "reboot-required")
	cmd := exec.NewMockCommander()
	cmd.SetOutput("apt", "Listing...\ncurl/noble-updates 8.5-2 amd64 [upgradable from: 8.5-1]\nopenssl/noble-updates,noble-security 3.0-2 amd64 [upgradable from: 3.0-1]\n", nil)
	ask := func() string {
		rec := httptest.NewRecorder()
		if err := (&Handler{Cmd: cmd}).PendingUpdates(echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)); err != nil || rec.Code != 200 {
			t.Fatal(err, rec.Body)
		}
		return rec.Body.String()
	}
	got := ask()
	if !strings.Contains(got, `"total":2`) || !strings.Contains(got, `"security":1`) || strings.Contains(got, "reboot_required_since") {
		t.Errorf("%s", got)
	}
	if err := os.WriteFile(rebootRequiredFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ask(); !strings.Contains(got, "reboot_required_since") {
		t.Errorf("a restart is owed: %s", got)
	}
	for _, c := range cmd.Calls {
		if c.Name != "apt" || c.Args[0] != "list" {
			t.Errorf("ran %s %v", c.Name, c.Args)
		}
	}
}

func TestTheTypedPackageComesFirst(t *testing.T) {
	got := rankSearch(parseSearchResults("a-lib - client for redis\nphp-redis - x\nredis-tools - y\nredis - the store\n"), "Redis")
	names := []string{}
	for _, p := range got {
		names = append(names, p.Name)
	}
	if strings.Join(names, " ") != "redis redis-tools php-redis a-lib" {
		t.Errorf("%v", names)
	}
}
