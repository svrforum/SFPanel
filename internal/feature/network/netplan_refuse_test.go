package network

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCloudInit(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "50-cloud-init.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A bridge netplan defines got a second definition under ethernets, which
// netplan refuses, and the file stayed broken.
func TestConfigureRefusesABridgeNetplanDefines(t *testing.T) {
	dir := withNetplanDir(t)
	before := "network:\n  version: 2\n  ethernets:\n    eth0: {}\n  bridges:\n    br0:\n      interfaces: [eth0]\n      dhcp4: true\n"
	path := writeCloudInit(t, dir, before)
	off := false
	err := updateNetplanInterface("br0", &ConfigureInterfaceRequest{DHCP4: &off, Addresses: []string{"192.0.2.50/24"}})
	if !errors.Is(err, errNotConfigurable) {
		t.Fatalf("got %v, want errNotConfigurable", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != before {
		t.Errorf("the refused write changed the file:\n%s", after)
	}
}

func TestConfigureRefusesAVirtualLink(t *testing.T) {
	dir := withNetplanDir(t)
	writeCloudInit(t, dir, "network:\n  version: 2\n  ethernets:\n    eth0: {}\n")
	sys := t.TempDir()
	prev := sysClassNet
	sysClassNet = sys
	t.Cleanup(func() { sysClassNet = prev })
	// docker0: a live link with no device behind it. eth1: a real card.
	for _, d := range []string{"docker0", "eth1/device"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	on := true
	if err := updateNetplanInterface("docker0", &ConfigureInterfaceRequest{DHCP4: &on}); !errors.Is(err, errNotConfigurable) {
		t.Errorf("docker0: got %v, want errNotConfigurable", err)
	}
	if err := updateNetplanInterface("eth1", &ConfigureInterfaceRequest{DHCP4: &on}); err != nil {
		t.Errorf("a real card not yet in netplan was refused: %v", err)
	}
}

// netplan refuses a bond whose members it has no definition of.
func TestCreateBondDefinesItsMembers(t *testing.T) {
	dir := withNetplanDir(t)
	path := writeCloudInit(t, dir, "network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: true\n")
	if err := createNetplanBond(&CreateBondRequest{Name: "bond0", Mode: "active-backup", Slaves: []string{"eth1", "eth2"}}); err != nil {
		t.Fatal(err)
	}
	np, err := loadNetplanFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"eth1", "eth2"} {
		if _, ok := np.Network.Ethernets[m]; !ok {
			t.Errorf("member %s has no definition under ethernets", m)
		}
	}
	if eth0 := np.Network.Ethernets["eth0"]; eth0 == nil || eth0.DHCP4 == nil || !*eth0.DHCP4 {
		t.Error("eth0's own definition was changed")
	}
}

// An MTU change on a DHCP interface dropped the nameservers the DNS page had
// written, and a request without dhcp6 must leave dhcp6 alone.
func TestDHCPSaveKeepsNameserversAndDHCP6(t *testing.T) {
	dir := withNetplanDir(t)
	path := writeCloudInit(t, dir, "network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: true\n      dhcp6: true\n      nameservers:\n        addresses: [192.0.2.53]\n")
	on, mtu := true, 1400
	if err := updateNetplanInterface("eth0", &ConfigureInterfaceRequest{DHCP4: &on, DNS: []string{}, MTU: &mtu}); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(path)
	if !strings.Contains(string(out), "192.0.2.53") {
		t.Errorf("nameservers were dropped:\n%s", out)
	}
	if !strings.Contains(string(out), "dhcp6: true") {
		t.Errorf("dhcp6 was changed:\n%s", out)
	}
}
