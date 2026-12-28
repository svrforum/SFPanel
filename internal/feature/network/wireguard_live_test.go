package network

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// wgHost runs commands as a host with wg0 up would, and notes what was run.
type wgHost struct {
	*exec.MockCommander
	enabled  bool
	downFail bool
	input    string
	ran      []string
}

func (w *wgHost) Run(name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	w.ran = append(w.ran, line)
	switch {
	case line == "ip link show type wireguard":
		return "4: wg0: <POINTOPOINT,NOARP,UP> mtu 1420\n", nil
	case strings.HasPrefix(line, "systemctl is-enabled") && w.enabled:
		return "enabled\n", nil
	case strings.HasPrefix(line, "systemctl is-enabled"):
		return "disabled\n", errors.New("exit status 1")
	case line == "wg-quick down wg0" && w.downFail:
		return "Line unrecognized", errors.New("exit status 1")
	case strings.HasPrefix(line, "ip -4 route show dev wg0 match 10.77.0."):
		return "10.77.0.0/24 proto kernel scope link src 10.77.0.1\n", nil
	}
	return "", nil
}

func (w *wgHost) RunWithTimeout(_ time.Duration, name string, args ...string) (string, error) {
	return w.Run(name, args...)
}

func (w *wgHost) RunWithInput(input, name string, args ...string) (string, error) {
	w.input = input
	return w.Run(name, args...)
}

func withWG(t *testing.T, conf string) string {
	t.Helper()
	old := wgConfigDir
	wgConfigDir = t.TempDir()
	t.Cleanup(func() { wgConfigDir = old })
	path := filepath.Join(wgConfigDir, "wg0.conf")
	if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const wgConf = "[Interface]\nAddress = 10.77.0.1/24\n"

// `wg set` says whose an address is and routes nothing: the network behind a
// peer added to a live tunnel was unreachable until the tunnel was restarted.
func TestAPeerAddedToALiveTunnelIsRouted(t *testing.T) {
	add := func(conf, body string) *wgHost {
		withWG(t, conf)
		host := &wgHost{MockCommander: exec.NewMockCommander()}
		if rec, _ := serve(t, (&WireGuardHandler{Cmd: host}).AddPeer, http.MethodPost, "/", body, "name", "wg0"); rec.Code != http.StatusOK {
			t.Fatalf("= %d %s", rec.Code, rec.Body)
		}
		return host
	}
	host := add(wgConf, `{"public_key":"`+k("a")+`","allowed_ips":["10.77.0.3/32","192.168.50.0/24","0.0.0.0/0"]}`)
	var added []string
	for _, l := range host.ran {
		if strings.Contains(l, "route add") {
			added = append(added, l)
		}
	}
	if !slices.Equal(added, []string{"ip -4 route add 192.168.50.0/24 dev wg0"}) {
		t.Errorf("routes added: %q, want the network behind the peer alone", added)
	}

	host = add(wgConf+"Table = off\n", `{"public_key":"`+k("a")+`","allowed_ips":["192.168.50.0/24"]}`)
	if slices.ContainsFunc(host.ran, func(l string) bool { return strings.Contains(l, "route add") }) {
		t.Errorf("Table = off, and it ran %q", host.ran)
	}
}

// The live peer was made without its preshared key, so no handshake with it
// could succeed until the tunnel was restarted.
func TestALivePeerGetsItsPresharedKey(t *testing.T) {
	withWG(t, wgConf)
	host := &wgHost{MockCommander: exec.NewMockCommander()}
	serve(t, (&WireGuardHandler{Cmd: host}).AddPeer, http.MethodPost, "/", `{"public_key":"`+k("a")+`","preshared_key":"`+k("p")+`","allowed_ips":["10.77.0.3/32"]}`, "name", "wg0")
	if host.input != k("p") || !slices.ContainsFunc(host.ran, func(l string) bool {
		return strings.HasPrefix(l, "wg set wg0 peer "+k("a")) && strings.HasSuffix(l, "preshared-key /dev/stdin")
	}) {
		t.Errorf("ran %q", host.ran)
	}
	if slices.ContainsFunc(host.ran, func(l string) bool { return strings.Contains(l, k("p")) }) {
		t.Error("the preshared key was put on a command line")
	}
}

// Left enabled, wg-quick@wg0 failed at every boot over a file that was gone;
// and a file wg-quick cannot read kept its link up while the file was removed.
func TestADeletedTunnelLeavesNothingBehind(t *testing.T) {
	path := withWG(t, wgConf)
	host := &wgHost{MockCommander: exec.NewMockCommander(), enabled: true, downFail: true}
	if rec, _ := serve(t, (&WireGuardHandler{Cmd: host}).DeleteConfig, http.MethodDelete, "/", "", "name", "wg0"); rec.Code != http.StatusOK {
		t.Fatalf("= %d %s", rec.Code, rec.Body)
	}
	for _, want := range []string{"ip link delete dev wg0", "systemctl disable wg-quick@wg0"} {
		if !slices.Contains(host.ran, want) {
			t.Errorf("did not run %q: %q", want, host.ran)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the file is still there")
	}
}

func TestALinkIsNotTakenForOneItsNameEndsIn(t *testing.T) {
	host := &wgHost{MockCommander: exec.NewMockCommander()}
	h := &WireGuardHandler{Cmd: host}
	if !h.isWGInterfaceActive("wg0") || h.isWGInterfaceActive("g0") {
		t.Error("wg0 is up and g0 is not")
	}
}
