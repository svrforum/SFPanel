//go:build bench

package network

// Bench tests run inside the container scripts/bench.sh starts: the handlers
// write /etc/netplan there and the real `netplan generate` reads it back. A
// file netplan refuses is a host that comes up without a network at its next
// boot, and nothing short of netplan itself says whether it would.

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

const benchNetplan = `network:
  version: 2
  ethernets:
    eth0:
      dhcp4: true
    eth1: {}
    eth2: {}
    eth3: {}
  bridges:
    br0:
      interfaces: [eth1]
      addresses: [192.0.2.10/24]
      parameters:
        stp: false
  vlans:
    vlan10:
      id: 10
      link: eth0
      addresses: [198.51.100.10/24]
`

func benchCall(t *testing.T, handler func(echo.Context) error, method, body string, params ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	if len(params) == 2 {
		c.SetParamNames(params[0])
		c.SetParamValues(params[1])
	}
	if err := handler(c); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestBenchNetplanStillGeneratesAfterEachSave(t *testing.T) {
	if os.Getenv("SFPANEL_BENCH") != "1" {
		t.Skip("runs only inside the bench container: scripts/bench.sh")
	}
	h := &Handler{Cmd: exec.NewCommander()}
	file := filepath.Join(netplanDir, "01-bench.yaml")
	if err := os.MkdirAll(netplanDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(benchNetplan), 0600); err != nil {
		t.Fatal(err)
	}
	generates := func(after string) {
		t.Helper()
		if out, err := h.Cmd.Run("netplan", "generate"); err != nil {
			data, _ := os.ReadFile(file)
			t.Fatalf("netplan refuses the configuration after %s: %v %s\n%s", after, err, out, data)
		}
	}
	keeps := func(after string, wants ...string) {
		t.Helper()
		var all strings.Builder
		files, _ := filepath.Glob(filepath.Join(netplanDir, "*.yaml"))
		for _, f := range files {
			data, _ := os.ReadFile(f)
			all.Write(data)
		}
		for _, want := range wants {
			if !strings.Contains(all.String(), want) {
				t.Errorf("after %s the configuration lost %q:\n%s", after, want, all.String())
			}
		}
	}
	generates("nothing: the seed itself")

	save := func(name, body string) {
		t.Helper()
		if rec := benchCall(t, h.ConfigureInterface, http.MethodPut, body, "name", name); rec.Code != http.StatusOK {
			t.Fatalf("configure %s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// A bridge or a VLAN is not the panel's to rewrite: writing one as an
	// ethernet is what broke these files. The save is refused by name, and the
	// file is as it was.
	for _, name := range []string{"br0", "vlan10"} {
		rec := benchCall(t, h.ConfigureInterface, http.MethodPut, `{"addresses":["192.0.2.20/24"]}`, "name", name)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "INTERFACE_NOT_MANAGED") {
			t.Errorf("configure %s: %d %s, want 409 INTERFACE_NOT_MANAGED", name, rec.Code, rec.Body.String())
		}
	}
	generates("the refused saves")
	keeps("the refused saves", "interfaces: [eth1]", "192.0.2.10/24", "id: 10", "198.51.100.10/24")

	save("eth0", `{"dhcp4":false,"addresses":["203.0.113.5/24"],"gateway4":"203.0.113.1"}`)
	generates("saving an ethernet")
	keeps("saving an ethernet", "203.0.113.5/24", "br0:", "vlan10:")

	if rec := benchCall(t, h.CreateBond, http.MethodPost, `{"name":"bond0","mode":"active-backup","slaves":["eth2","eth3"],"primary":"eth2"}`); rec.Code != http.StatusOK {
		t.Fatalf("create bond: %d %s", rec.Code, rec.Body.String())
	}
	generates("creating a bond")
	keeps("creating a bond", "bonds:", "bond0:", "eth2", "eth3", "br0:", "vlan10:")
}
