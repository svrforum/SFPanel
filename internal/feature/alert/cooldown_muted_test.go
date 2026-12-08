package alert

import (
	"context"
	"fmt"
	"testing"
)

// A rule whose only channel is switched off has nothing to retry, and used to
// write a history row on every check for as long as its condition held.
func TestCooldownStartsWhenNoChannelIsLive(t *testing.T) {
	db := openMigratedDB(t)
	ch := insertChannel(t, db, "muted", "webhook", `{"webhook_url":"http://127.0.0.1:1/x"}`, 0)
	m := NewManager(db)
	f := AlertFire{RuleID: 1, RuleName: "cpu high", Type: "cpu", Severity: "warning", Message: "m", ChannelIDs: fmt.Sprintf("[%d]", ch), Cooldown: 300}
	for i := 0; i < 3; i++ {
		m.Fire(context.Background(), f)
		select {
		case q := <-m.fireQueue:
			m.runFire(q)
		default:
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM alert_history`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("three checks inside one cooldown recorded %d rows, want 1", n)
	}
}

func TestRuleValuesRefusal(t *testing.T) {
	for _, c := range []struct {
		kind, cond string
		cooldown   int
		refused    bool
	}{
		{"cpu", `{"operator":">","threshold":90}`, 300, false},
		{"disk", `{"operator":">","threshold":0}`, 0, false},
		{"cpu", `{"operator":">","threshold":900}`, 300, true},
		{"memory", `{"operator":">","threshold":100.5}`, 300, true},
		{"cpu", `{"operator":">"}`, 300, false},
		{"cpu", `{"operator":">","threshold":90}`, -5, true},
		{"container_down", `{"container_pattern":"*"}`, 300, false},
	} {
		if got := ruleValuesRefusal(c.kind, c.cond, c.cooldown) != ""; got != c.refused {
			t.Errorf("%s %s cooldown %d: refused=%v, want %v", c.kind, c.cond, c.cooldown, got, c.refused)
		}
	}
}

func TestDiscordURLRefusal(t *testing.T) {
	if discordURLRefusal("discord", `{"webhook_url":"https://example.com/hook"}`) == "" {
		t.Error("a Discord channel with another site's address was accepted")
	}
	if why := discordURLRefusal("discord", `{"webhook_url":"https://discord.com/api/webhooks/1/x"}`); why != "" {
		t.Errorf("a Discord webhook was refused: %s", why)
	}
	if why := discordURLRefusal("webhook", `{"webhook_url":"https://example.com/hook"}`); why != "" {
		t.Errorf("a plain webhook was held to Discord's rule: %s", why)
	}
}

// The history page has a Node column, and every row left it empty: the
// insert passed "" whatever node the alert fired on.
func TestHistoryNamesTheNodeTheAlertFiredOn(t *testing.T) {
	db := openMigratedDB(t)
	m := NewManagerWithIdentity(db, fixedIdentity("node-a"))
	m.runFire(AlertFire{RuleID: 1, RuleName: "cpu high", Type: "cpu", Severity: "warning", Message: "m", ChannelIDs: "[]", Cooldown: 300})
	var node string
	if err := db.QueryRow(`SELECT node_id FROM alert_history`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if node != "node-a" {
		t.Errorf("node_id = %q, want node-a", node)
	}
}
