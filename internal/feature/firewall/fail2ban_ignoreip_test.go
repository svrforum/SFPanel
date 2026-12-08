package firewall

import (
	"reflect"
	"testing"
)

// What fail2ban 1.x prints, read on a running host.
func TestParseIgnoreIP(t *testing.T) {
	got := parseIgnoreIP("These IP addresses/networks are ignored:\n|- 127.0.0.0/8\n|- 192.0.2.0/24\n`- ::1")
	want := []string{"127.0.0.0/8", "192.0.2.0/24", "::1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsed %q, want %q", got, want)
	}
	if got := parseIgnoreIP("No IP address/network is ignored"); len(got) != 0 {
		t.Errorf("an empty list parsed as %q", got)
	}
	// The value the page is handed must pass the check a save puts it through.
	if joined := "127.0.0.0/8 192.0.2.0/24 ::1"; !validIgnoreIP.MatchString(joined) {
		t.Errorf("%q does not pass the field's own check", joined)
	}
}
