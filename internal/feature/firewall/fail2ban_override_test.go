package firewall

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func jailHandler(t *testing.T, status string) (*Handler, *exec.MockCommander, string) {
	t.Helper()
	dir := t.TempDir()
	prev := fail2banJailDir
	fail2banJailDir = dir
	t.Cleanup(func() { fail2banJailDir = prev })
	cmd := exec.NewMockCommander()
	cmd.SetOutput("exists:fail2ban-client", "", nil)
	cmd.SetOutput("fail2ban-client", status, nil)
	return &Handler{Cmd: cmd}, cmd, dir
}

func override(t *testing.T, dir, jail string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "zz-sfpanel-"+jail+".local"))
	if err != nil {
		return ""
	}
	return string(data)
}

// `fail2ban-client set` changes the running jail only: the next reload — the
// panel's own, when any jail is added or removed — reads the files again and
// the saved values are gone. They have to be on disk as well.
func TestSavedJailSettingsAreWrittenWhereAReloadReadsThem(t *testing.T) {
	h, _, dir := jailHandler(t, "")
	rec := call(t, h.UpdateJailConfig, http.MethodPut, "/fail2ban/jails/sshd/config",
		`{"max_retry":9,"ban_time":"1h","ignoreip":"192.0.2.7 198.51.100.0/24"}`, "name", "sshd")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	got := override(t, dir, "sshd")
	for _, want := range []string{"[sshd]\n", "maxretry = 9\n", "bantime = 1h\n", "ignoreip = 192.0.2.7 198.51.100.0/24\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("override lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "findtime") {
		t.Errorf("a field not sent was written:\n%s", got)
	}

	// A later save of one field keeps the others.
	rec = call(t, h.UpdateJailConfig, http.MethodPut, "/fail2ban/jails/sshd/config", `{"find_time":"10m"}`, "name", "sshd")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	got = override(t, dir, "sshd")
	if !strings.Contains(got, "maxretry = 9\n") || !strings.Contains(got, "findtime = 10m\n") {
		t.Errorf("second save lost a value:\n%s", got)
	}
}

// A stopped jail is not in `fail2ban-client status`, so it left the page —
// with its Enable button — and came back on the next reload. Disabling is
// written down, the jail stays listed as disabled, and enabling clears it.
func TestADisabledJailStaysDisabledAndListed(t *testing.T) {
	h, cmd, dir := jailHandler(t, "Status\n|- Number of jail:\t1\n`- Jail list:\tnginx\n")
	rec := call(t, h.DisableJail, http.MethodPost, "/fail2ban/jails/sshd/disable", "", "name", "sshd")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if got := override(t, dir, "sshd"); !strings.Contains(got, "[sshd]\n") || !strings.Contains(got, "enabled = false\n") {
		t.Fatalf("disable wrote:\n%s", got)
	}

	rec = call(t, h.ListJails, http.MethodGet, "/fail2ban/jails", "")
	var listed struct {
		Data struct {
			Jails []Fail2banJail `json:"jails"`
		} `json:"data"`
	}
	decodeInto(t, rec, &listed)
	var found *Fail2banJail
	for i, j := range listed.Data.Jails {
		if j.Name == "sshd" {
			found = &listed.Data.Jails[i]
		}
	}
	if found == nil || found.Enabled {
		t.Fatalf("jails = %+v, want sshd listed as disabled", listed.Data.Jails)
	}

	cmd.Calls = nil
	rec = call(t, h.EnableJail, http.MethodPost, "/fail2ban/jails/sshd/enable", "", "name", "sshd")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if got := override(t, dir, "sshd"); strings.Contains(got, "enabled") {
		t.Errorf("enable left:\n%s", got)
	}
	reloaded := false
	for _, c := range cmd.Calls {
		if c.Name == "fail2ban-client" && len(c.Args) == 1 && c.Args[0] == "reload" {
			reloaded = true
		}
	}
	if !reloaded {
		t.Errorf("enable did not reload: %+v", cmd.Calls)
	}
}

func decodeInto(t *testing.T, rec interface{ Result() *http.Response }, v any) {
	t.Helper()
	res := rec.Result()
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

// A disabled jail is not running, so there is nothing to `set` — but its
// settings are still the operator's to change. They used to be refused; now
// they are written where enabling the jail reads them.
func TestADisabledJailTakesNewSettingsForWhenItIsEnabled(t *testing.T) {
	h, cmd, dir := jailHandler(t, "")
	if err := os.WriteFile(filepath.Join(dir, "zz-sfpanel-sshd.local"), []byte("[sshd]\nenabled = false\nmaxretry = 3\n"), 0644); err != nil {
		t.Fatal(err)
	}
	rec := call(t, h.UpdateJailConfig, http.MethodPut, "/fail2ban/jails/sshd/config",
		`{"max_retry":7,"ban_time":"2h"}`, "name", "sshd")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s, want the settings kept for later", rec.Code, rec.Body.String())
	}
	got := override(t, dir, "sshd")
	for _, want := range []string{"enabled = false\n", "maxretry = 7\n", "bantime = 2h\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("override lacks %q:\n%s", want, got)
		}
	}
	for _, c := range cmd.Calls {
		if c.Name == "fail2ban-client" && len(c.Args) > 0 && c.Args[0] == "set" {
			t.Errorf("ran %v against a jail that is not running", c.Args)
		}
	}
}
