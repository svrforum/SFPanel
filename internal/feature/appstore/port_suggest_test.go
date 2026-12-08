package appstore

import "testing"

func TestSuggestedPortsDoNotCollide(t *testing.T) {
	used := map[int]struct{}{8080: {}, 8081: {}}
	// 8082 is the app's own third port, free on the host.
	got := portStatuses([]int{8080, 8081, 8082}, used)
	seen := map[int]bool{8082: true}
	for _, ps := range got[:2] {
		if !ps.InUse || ps.Suggested == 0 {
			t.Fatalf("port %d: %+v, want in use with a suggestion", ps.Port, ps)
		}
		if _, taken := used[ps.Suggested]; taken || seen[ps.Suggested] {
			t.Errorf("port %d is offered %d, which is taken or offered already", ps.Port, ps.Suggested)
		}
		seen[ps.Suggested] = true
	}
	if got[2].InUse || got[2].Suggested != 0 {
		t.Errorf("free port: %+v", got[2])
	}
}
