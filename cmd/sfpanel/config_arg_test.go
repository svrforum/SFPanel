package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A word that is no command and no file must not start a panel: a config file
// that is not there is created, with an open setup screen behind it.
func TestConfigPathArg(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, dir := range map[string]bool{"panelconf": false, "somedir": true} {
		var err error
		if dir {
			err = os.Mkdir(name, 0o755)
		} else {
			err = os.WriteFile(name, []byte("server: {}\n"), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	taken := map[string][]string{
		"config.yaml":              nil,
		"/etc/sfpanel/config.yaml": {"/etc/sfpanel/config.yaml"},
		"new.yaml":                 {"new.yaml"}, // not there yet: a first start makes it
		"New.YML":                  {"New.YML"},
		"./conf":                   {"./conf"},
		"panelconf":                {"panelconf"}, // there, whatever its name
	}
	for want, args := range taken {
		got, err := configPathArg(args)
		if err != nil || got != want {
			t.Errorf("configPathArg(%q) = %q, %v; want %q", args, got, err, want)
		}
	}

	for _, word := range []string{"stauts", "session-event", "--help", "-v", "somedir", ""} {
		got, err := configPathArg([]string{word})
		if err == nil {
			t.Errorf("configPathArg(%q) = %q: a panel would start on it", word, got)
			continue
		}
		if !strings.Contains(err.Error(), "unknown command") {
			t.Errorf("configPathArg(%q): %v, want it called an unknown command", word, err)
		}
	}
	if left, _ := filepath.Glob("*"); len(left) != 2 {
		t.Errorf("files were made: %v", left)
	}
}
