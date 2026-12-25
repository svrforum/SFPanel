package network

import "testing"

func TestTheStoredKeyGoesBackUnderItsMask(t *testing.T) {
	const stored = "[Interface]\nPrivateKey = c3RvcmVkLWtleQ==\nAddress = 192.0.2.1/24\n"
	masked := maskPrivateKey(stored)
	if got, ok := withStoredKey(masked, stored); !ok || got != stored {
		t.Errorf("unchanged: %v\n%s", ok, got)
	}
	// One typed over the mask is the operator's.
	own := "[Interface]\nPrivateKey = bmV3LWtleQ==\n"
	if got, ok := withStoredKey(own, stored); !ok || got != own {
		t.Errorf("a new key: %v\n%s", ok, got)
	}
	// Nowhere else may the asterisks reach the file.
	for _, bad := range []string{"[Peer]\nPresharedKey = ********\n", "PrivateKey = x********\n", "# ********\n"} {
		if _, ok := withStoredKey(bad, stored); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, ok := withStoredKey(masked, "[Interface]\n"); ok {
		t.Error("there was no key to put back")
	}
}
