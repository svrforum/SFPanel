package firewall

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// `fail2ban-client set` and `stop` change the running server only. The next
// reload reads the configuration again, and the panel reloads whenever a jail
// is added or removed, so a value saved from the page lasted until then. What
// the page changes is therefore also kept in one file per jail,
// jail.d/zz-sfpanel-<jail>.local: .local files are read after every .conf,
// in name order, so this one is read last and wins over the jail's own file.
const overridePrefix = "zz-sfpanel-"

func overridePath(jail string) string {
	return filepath.Join(fail2banJailDir, overridePrefix+jail+".local")
}

// readOverride is the settings the panel keeps for jail: empty when it keeps
// none.
func readOverride(jail string) map[string]string {
	kept := map[string]string{}
	data, err := os.ReadFile(overridePath(jail))
	if err != nil {
		return kept
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == '[' {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			kept[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return kept
}

// writeOverride keeps settings for jail; with none left the file goes.
func writeOverride(jail string, settings map[string]string) error {
	if len(settings) == 0 {
		if err := os.Remove(overridePath(jail)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("# Settings changed from SFPanel. Edit them there, or delete this file.\n[" + jail + "]\n")
	for _, k := range keys {
		b.WriteString(k + " = " + settings[k] + "\n")
	}
	return writeFile(overridePath(jail), b.String())
}

// changeOverride applies change to the settings kept for jail.
func changeOverride(jail string, change func(map[string]string)) error {
	settings := readOverride(jail)
	change(settings)
	return writeOverride(jail, settings)
}

// disabledJails is the jails the panel keeps disabled. They are not running,
// so fail2ban does not list them.
func disabledJails() []string {
	entries, err := os.ReadDir(fail2banJailDir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.Name(), overridePrefix)
		if !ok {
			continue
		}
		name, ok = strings.CutSuffix(name, ".local")
		if !ok || !validJailName.MatchString(name) {
			continue
		}
		if readOverride(name)["enabled"] == "false" {
			names = append(names, name)
		}
	}
	return names
}
