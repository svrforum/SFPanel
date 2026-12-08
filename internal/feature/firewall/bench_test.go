//go:build bench

package firewall

// Bench tests run the handlers against the real ufw and fail2ban, inside the
// throwaway container scripts/bench.sh starts. A mocked Commander proves the
// arguments a handler builds; it cannot prove the tool does with them what
// the handler assumes — which is where a rule edit that deleted the rule and
// a jail setting that a reload forgot both hid.

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func benchHandler(t *testing.T) *Handler {
	t.Helper()
	if os.Getenv("SFPANEL_BENCH") != "1" {
		t.Skip("runs only inside the bench container: scripts/bench.sh")
	}
	return &Handler{Cmd: exec.NewCommander(), PanelPort: 3628}
}

func benchRules(t *testing.T, h *Handler) []UFWRule {
	t.Helper()
	rec := call(t, h.ListRules, http.MethodGet, "/firewall/rules", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list rules: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data struct {
			Rules []UFWRule `json:"rules"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("list rules: %v — %s", err, rec.Body.String())
	}
	return body.Data.Rules
}

func rulesTo(rules []UFWRule, to string) (found []UFWRule) {
	for _, r := range rules {
		if r.To == to {
			found = append(found, r)
		}
	}
	return found
}

func TestBenchUFWRuleLifecycle(t *testing.T) {
	h := benchHandler(t)
	add := func(body string) {
		t.Helper()
		if rec := call(t, h.AddRule, http.MethodPost, "/firewall/rules", body); rec.Code != http.StatusOK {
			t.Fatalf("add %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	add(`{"action":"allow","port":"22","protocol":"tcp","comment":"ssh"}`)
	add(`{"action":"allow","port":"3628","protocol":"tcp","comment":"panel"}`)
	if rec := call(t, h.EnableUFW, http.MethodPost, "/firewall/enable", ""); rec.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}

	add(`{"action":"allow","port":"8080","protocol":"tcp","comment":"before"}`)
	before := rulesTo(benchRules(t, h), "8080/tcp")
	if len(before) == 0 {
		t.Fatalf("the added rule is not listed: %+v", benchRules(t, h))
	}

	// An edit, as the page does it: the new rule first, then the old one by
	// the number it has in a fresh listing — highest first, so that deleting
	// one does not renumber the next.
	add(`{"action":"allow","port":"8081","protocol":"tcp","comment":"after"}`)
	old := rulesTo(benchRules(t, h), "8080/tcp")
	for i := len(old) - 1; i >= 0; i-- {
		n := strconv.Itoa(old[i].Number)
		if rec := call(t, h.DeleteRule, http.MethodDelete, "/firewall/rules/"+n, "", "number", n); rec.Code != http.StatusOK {
			t.Fatalf("delete rule %s: %d %s", n, rec.Code, rec.Body.String())
		}
	}
	after := benchRules(t, h)
	if len(rulesTo(after, "8080/tcp")) != 0 {
		t.Errorf("the old rule survived the edit: %+v", after)
	}
	if len(rulesTo(after, "8081/tcp")) == 0 {
		t.Errorf("the edit left neither rule: %+v", after)
	}

	// The lockout guard on real ufw output. With the panel's IPv4 rule gone,
	// the IPv4 SSH rule is the last way in over IPv4: the IPv6 twins that ufw
	// lists beside it do not count for it, and the refusal is the guard's own,
	// not some other 409.
	v4 := func(to string) string {
		t.Helper()
		for _, r := range rulesTo(benchRules(t, h), to) {
			if !r.V6 {
				return strconv.Itoa(r.Number)
			}
		}
		t.Fatalf("no IPv4 rule to %s: %+v", to, benchRules(t, h))
		return ""
	}
	n := v4("3628/tcp")
	if rec := call(t, h.DeleteRule, http.MethodDelete, "/firewall/rules/"+n, "", "number", n); rec.Code != http.StatusOK {
		t.Fatalf("deleting the panel rule while SSH remains: %d %s", rec.Code, rec.Body.String())
	}
	n = v4("22/tcp")
	rec := call(t, h.DeleteRule, http.MethodDelete, "/firewall/rules/"+n, "", "number", n)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "UFW_LOCKOUT") {
		t.Errorf("deleting the last IPv4 way in: %d %s, want 409 UFW_LOCKOUT", rec.Code, rec.Body.String())
	}
}

func TestBenchFail2banSettingsSurviveAReload(t *testing.T) {
	h := benchHandler(t)
	get := func(what string) string {
		t.Helper()
		out, err := h.Cmd.Run("fail2ban-client", "get", "sshd", what)
		if err != nil {
			t.Fatalf("get %s: %v %s", what, err, out)
		}
		return strings.TrimSpace(out)
	}
	reload := func() {
		t.Helper()
		if out, err := h.Cmd.Run("fail2ban-client", "reload"); err != nil {
			t.Fatalf("reload: %v %s", err, out)
		}
	}
	if rec := call(t, h.UpdateJailConfig, http.MethodPut, "/fail2ban/jails/sshd/config", `{"max_retry":9,"ban_time":"2h"}`, "name", "sshd"); rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	reload()
	if got := get("maxretry"); got != "9" {
		t.Errorf("maxretry after a reload = %s, want the saved 9", got)
	}
	if got := get("bantime"); got != "7200" {
		t.Errorf("bantime after a reload = %s, want the saved 2h (7200)", got)
	}

	if rec := call(t, h.DisableJail, http.MethodPost, "/fail2ban/jails/sshd/disable", "", "name", "sshd"); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	reload()
	if out, err := h.Cmd.Run("fail2ban-client", "status", "sshd"); err == nil {
		t.Errorf("the disabled jail came back with the reload: %s", out)
	}
	// Disabled, and still the operator's to change.
	if rec := call(t, h.UpdateJailConfig, http.MethodPut, "/fail2ban/jails/sshd/config", `{"max_retry":4}`, "name", "sshd"); rec.Code != http.StatusOK {
		t.Fatalf("save while disabled: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, h.EnableJail, http.MethodPost, "/fail2ban/jails/sshd/enable", "", "name", "sshd"); rec.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	if got := get("maxretry"); got != "4" {
		t.Errorf("maxretry after enabling = %s, want the 4 saved while it was disabled", got)
	}
}
