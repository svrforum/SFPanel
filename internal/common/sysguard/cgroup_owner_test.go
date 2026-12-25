package sysguard

import (
	"strings"
	"testing"
)

func TestCgroupOwner(t *testing.T) {
	id := strings.Repeat("0a", 32)
	for path, want := range map[string][2]string{
		"/system.slice/docker-" + id + ".scope":                             {"", id},
		"/docker/" + id:                                                     {"", id},
		"/system.slice/docker-" + id + ".scope/init.scope":                  {"", id},
		"/system.slice/nginx.service":                                       {"nginx.service", ""},
		"/system.slice/system-getty.slice/getty@tty1.service":               {"getty@tty1.service", ""},
		"/system.slice/sfpanel-ai-1000.service/sessions":                    {"sfpanel-ai-1000.service", ""},
		"/user.slice/user-1000.slice/user@1000.service/app.slice/x.service": {"", ""},
		"/init.scope": {"", ""},
		"":            {"", ""},
	} {
		if service, container := CgroupOwner(path); service != want[0] || container != want[1] {
			t.Errorf("%s: %q %q", path, service, container)
		}
	}
}
