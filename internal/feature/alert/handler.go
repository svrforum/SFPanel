package alert

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/feature/alert/channels"
)

type Handler struct {
	DB      *sql.DB
	Manager *Manager
}

type AlertChannel struct {
	ID        int    `json:"id"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	Config    string `json:"config"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
}

type AlertRule struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Condition  string `json:"condition"`
	ChannelIDs string `json:"channel_ids"`
	Severity   string `json:"severity"`
	Cooldown   int    `json:"cooldown"`
	NodeScope  string `json:"node_scope"`
	NodeIDs    string `json:"node_ids"`
	Enabled    bool   `json:"enabled"`
	// Evaluated is whether anything evaluates rules of this type. A rule of a
	// type nothing does, stored before #132, never fires whatever Enabled
	// says, and the page lists it as not alerting.
	Evaluated bool   `json:"evaluated"`
	CreatedAt string `json:"created_at"`
}

type AlertHistoryEntry struct {
	ID           int    `json:"id"`
	RuleID       int    `json:"rule_id"`
	RuleName     string `json:"rule_name"`
	Type         string `json:"type"`
	Severity     string `json:"severity"`
	Message      string `json:"message"`
	NodeID       string `json:"node_id"`
	SentChannels string `json:"sent_channels"`
	CreatedAt    string `json:"created_at"`
}

// isValidChannelType reports whether t is a supported alert channel type.
func isValidChannelType(t string) bool {
	switch t {
	case "discord", "telegram", "webhook":
		return true
	}
	return false
}

// ruleTypeEvaluated reports whether anything evaluates rules of type t: the
// manager's periodic pass over host metrics, the dispatcher docker events
// reach, or the one a stored LAN scan reaches. A rule of any other type is
// stored and never fires. The rule form
// offered three — service, login and package — and these handlers took them,
// so such a rule was saved, listed itself as Active and never sent a thing
// (#132).
func ruleTypeEvaluated(t string) bool {
	if _, ok := hostMetricRules[t]; ok {
		return true
	}
	if _, ok := containerRules[t]; ok {
		return true
	}
	_, ok := lanRules[t]
	return ok
}

// nodeScopeNamesANode reports whether a rule with this node scope applies on
// some node. In a cluster ruleAppliesToNode skips, on every node, a rule whose
// scope it does not know, or that is specific with a node list that will not
// parse or names no node. The form saved one whenever Specific Nodes was
// chosen and no node picked: the rule listed itself as Active and never fired.
func nodeScopeNamesANode(scope, nodeIDs string) bool {
	switch scope {
	case "", "all":
		return true
	case "specific":
		var ids []string
		if json.Unmarshal([]byte(nodeIDs), &ids) != nil {
			return false
		}
		for _, id := range ids {
			if id != "" {
				return true
			}
		}
	}
	return false
}

const nodeScopeRefusal = "node_scope must be all, or specific with node_ids naming at least one node"

// failRuleTypeNotEvaluated refuses a rule of a type nothing evaluates.
func failRuleTypeNotEvaluated(c echo.Context, typ, consequence string) error {
	return response.FailWith(c, http.StatusBadRequest, response.ErrAlertRuleTypeNotEvaluated,
		fmt.Sprintf("rule type %q is not evaluated: %s", typ, consequence), map[string]string{"type": typ})
}

// secretConfigKeys are the JSON object keys whose values must be masked
// before returning channel configs in list responses. The set is the
// union of every field name the alert channels package reads as a secret
// (Discord webhook URL, Telegram bot token / chat ID), plus generic
// catch-alls that operators commonly use for custom integrations.
var secretConfigKeys = map[string]struct{}{
	"webhook_url": {},
	"bot_token":   {},
	"chat_id":     {},
	"token":       {},
	"api_key":     {},
	"apikey":      {},
	"secret":      {},
	"password":    {},
	"auth_token":  {},
}

// maskChannelConfig returns a JSON string equivalent to the input but with
// known-secret values replaced by "***<last4>" (or just "***" when the
// secret is shorter than 8 characters — preserving any of a short value
// would leak too much).
//
// Non-object JSON (strings, arrays, numbers) is returned unchanged on the
// theory that no caller stores secrets there. Malformed JSON returns a
// fixed "***" sentinel rather than the original — better to break the UI
// row than risk leaking a token from a corrupted row.
func maskChannelConfig(raw string) string {
	if raw == "" {
		return raw
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		// Could be a non-object (string/array) — pass those through; only
		// truly malformed JSON falls into the sentinel branch.
		var probe any
		if perr := json.Unmarshal([]byte(raw), &probe); perr == nil {
			return raw
		}
		return `"***"`
	}
	for k, v := range obj {
		if _, isSecret := secretConfigKeys[k]; !isSecret {
			continue
		}
		s, ok := v.(string)
		if !ok {
			obj[k] = "***"
			continue
		}
		obj[k] = maskTail(s)
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return `"***"`
	}
	return string(out)
}

// maskTail keeps the last 4 characters of secrets longer than 8 chars so
// operators can still tell two channels apart in the UI without exposing
// enough of the secret to be useful to an attacker.
func maskTail(s string) string {
	if len(s) < 8 {
		return "***"
	}
	return "***" + s[len(s)-4:]
}

// --- Channel CRUD ---

func (h *Handler) ListChannels(c echo.Context) error {
	rows, err := h.DB.Query("SELECT id, type, name, config, enabled, created_at FROM alert_channels ORDER BY id")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to list channels")
	}
	defer rows.Close()

	var list []AlertChannel
	for rows.Next() {
		var ch AlertChannel
		var enabled int
		if err := rows.Scan(&ch.ID, &ch.Type, &ch.Name, &ch.Config, &enabled, &ch.CreatedAt); err != nil {
			continue
		}
		ch.Enabled = enabled == 1
		// Mask known secret keys before exposing config in the list response.
		// Operators previously had to rotate credentials after a captured
		// browser session or leaked log because the raw webhook URL / bot
		// token was returned verbatim. Edit-time flows do not currently read
		// this field, so masking here is safe.
		ch.Config = maskChannelConfig(ch.Config)
		list = append(list, ch)
	}
	if list == nil {
		list = []AlertChannel{}
	}
	return response.OK(c, list)
}

// channelConfig returns the text to store for the config field of a channel
// create or update body.
//
// The page sends config as an object, {"webhook_url": "…"}, and this field
// used to be declared as a string, so every add from the page failed to bind
// (#116). Both forms are taken now: an object as itself, and a string — the
// form this handler took until then — as the JSON it holds. Either way what is
// stored is the text of a JSON object, because that is all the manager and
// TestChannel can read a channel out of: a JSON string in the column passes
// json.Valid and never sends.
//
// An absent or null field, or an empty string, comes back as "" — missing on
// create, unchanged on update. ok is false for anything that is not an object.
func channelConfig(raw json.RawMessage) (config string, ok bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", true
	}
	text := raw
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", false
		}
		if s == "" {
			return "", true
		}
		text = json.RawMessage(s)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(text, &obj); err != nil || obj == nil {
		return "", false
	}
	return string(text), true
}

// discordURLRefusal is why a Discord channel's config cannot be saved, or "".
// Sending refuses any address but Discord's own webhook path, so a channel
// saved with another one looked fine and never delivered: its test answered
// "check channel configuration" without saying what to check.
func discordURLRefusal(channelType, config string) string {
	if channelType != "discord" || config == "" {
		return ""
	}
	var cfg struct {
		WebhookURL string `json:"webhook_url"`
	}
	if err := json.Unmarshal([]byte(config), &cfg); err != nil {
		return ""
	}
	if !channels.IsDiscordWebhook(cfg.WebhookURL) {
		return "webhook_url must start with https://discord.com/api/webhooks/"
	}
	return ""
}

// ruleValuesRefusal is why a rule's numbers cannot be saved, or "". A usage
// rule compares a percentage, so a threshold above 100 made a rule that
// listed itself as active and could never fire; a negative cooldown is always
// over, so the rule sent on every check.
func ruleValuesRefusal(ruleType, condition string, cooldown int) string {
	if cooldown < 0 {
		return "cooldown must not be negative"
	}
	switch ruleType {
	case "cpu", "memory", "disk":
		var cond struct {
			Threshold *float64 `json:"threshold"`
		}
		if err := json.Unmarshal([]byte(condition), &cond); err != nil {
			return "condition must be a JSON object"
		}
		if cond.Threshold != nil && *cond.Threshold > 100 {
			return "threshold is a percentage and must not be above 100"
		}
	}
	return ""
}

func (h *Handler) CreateChannel(c echo.Context) error {
	var req struct {
		Type    string          `json:"type"`
		Name    string          `json:"name"`
		Config  json.RawMessage `json:"config"`
		Enabled *bool           `json:"enabled"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
	}
	if !isValidChannelType(req.Type) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "type must be discord, telegram, or webhook")
	}
	if req.Name == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "name is required")
	}
	config, ok := channelConfig(req.Config)
	if !ok || config == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "config must be a JSON object")
	}
	if why := discordURLRefusal(req.Type, config); why != "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, why)
	}

	enabled := 1
	if req.Enabled != nil && !*req.Enabled {
		enabled = 0
	}

	result, err := h.DB.Exec("INSERT INTO alert_channels (type, name, config, enabled) VALUES (?, ?, ?, ?)",
		req.Type, req.Name, config, enabled)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to create channel")
	}
	id, _ := result.LastInsertId()
	return response.OK(c, map[string]int64{"id": id})
}

func (h *Handler) UpdateChannel(c echo.Context) error {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidID, "invalid channel id")
	}

	var req struct {
		Type    string          `json:"type"`
		Name    string          `json:"name"`
		Config  json.RawMessage `json:"config"`
		Enabled *bool           `json:"enabled"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
	}
	if req.Type != "" && !isValidChannelType(req.Type) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "type must be discord, telegram, or webhook")
	}
	config, ok := channelConfig(req.Config)
	if !ok {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "config must be a JSON object")
	}

	if config != "" {
		kind := req.Type
		if kind == "" {
			_ = h.DB.QueryRow("SELECT type FROM alert_channels WHERE id=?", id).Scan(&kind)
		}
		if why := discordURLRefusal(kind, config); why != "" {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, why)
		}
	}

	// Omitted keeps the stored value, like every other field here. It used to
	// mean 1, so a PUT that renamed a disabled channel, or rotated its
	// webhook, switched it back on.
	var enabled *int
	if req.Enabled != nil {
		v := 0
		if *req.Enabled {
			v = 1
		}
		enabled = &v
	}

	res, err := h.DB.Exec("UPDATE alert_channels SET type=COALESCE(NULLIF(?,''),type), name=COALESCE(NULLIF(?,''),name), config=COALESCE(NULLIF(?,''),config), enabled=COALESCE(?,enabled) WHERE id=?",
		req.Type, req.Name, config, enabled, id)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to update channel")
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "channel not found")
	}
	return response.OK(c, nil)
}

func (h *Handler) DeleteChannel(c echo.Context) error {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidID, "invalid channel id")
	}
	// Delete the channel and drop it out of every rule together, or not at
	// all. There are no foreign keys here, and nothing used to reconcile
	// alert_rules.channel_ids — so deleting a channel (rotating a Discord
	// webhook, say) left rules pointing at an id that no longer resolves.
	// Delivery skipped the missing id silently, the fire returned before
	// writing history, and the rule went on reporting itself as Active while
	// reaching nobody, permanently.
	tx, err := h.DB.Begin()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to delete channel")
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec("DELETE FROM alert_channels WHERE id=?", id)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to delete channel")
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "channel not found")
	}
	if err := pruneChannelFromRules(tx, id); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to update rules")
	}
	if err := tx.Commit(); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to delete channel")
	}
	return response.OK(c, nil)
}

// pruneChannelFromRules removes a channel id from every rule that references
// it.
//
// channel_ids is a JSON array in a TEXT column, so this reads, filters and
// writes back rather than issuing one UPDATE — a string replace would happily
// turn [1,12] into [2] when deleting channel 1.
func pruneChannelFromRules(tx *sql.Tx, channelID int) error {
	rows, err := tx.Query("SELECT id, channel_ids FROM alert_rules")
	if err != nil {
		return err
	}
	type update struct {
		id  int
		ids string
	}
	var updates []update
	for rows.Next() {
		var ruleID int
		var raw string
		if err := rows.Scan(&ruleID, &raw); err != nil {
			rows.Close()
			return err
		}
		var ids []int
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			// A rule whose channel_ids will not parse is left alone: rewriting
			// it here would replace something unreadable with something
			// definitely wrong.
			continue
		}
		kept := make([]int, 0, len(ids))
		for _, existing := range ids {
			if existing != channelID {
				kept = append(kept, existing)
			}
		}
		if len(kept) == len(ids) {
			continue
		}
		encoded, err := json.Marshal(kept)
		if err != nil {
			rows.Close()
			return err
		}
		updates = append(updates, update{id: ruleID, ids: string(encoded)})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, u := range updates {
		if _, err := tx.Exec("UPDATE alert_rules SET channel_ids=? WHERE id=?", u.ids, u.id); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) TestChannel(c echo.Context) error {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidID, "invalid channel id")
	}

	var ch AlertChannel
	var enabled int
	err = h.DB.QueryRow("SELECT id, type, name, config, enabled, created_at FROM alert_channels WHERE id=?", id).
		Scan(&ch.ID, &ch.Type, &ch.Name, &ch.Config, &enabled, &ch.CreatedAt)
	if err == sql.ErrNoRows {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "channel not found")
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to query channel")
	}

	title := "SFPanel Test Alert"
	message := "This is a test notification from SFPanel alert system."

	switch ch.Type {
	case "discord":
		var cfg struct {
			WebhookURL string `json:"webhook_url"`
		}
		if err := json.Unmarshal([]byte(ch.Config), &cfg); err != nil || cfg.WebhookURL == "" {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "invalid discord config: webhook_url required")
		}
		if err := channels.SendDiscord(cfg.WebhookURL, title, message, "info"); err != nil {
			// err wraps ErrChannelDelivery and never contains the webhook URL
			// — safe to log, but the client must still see a generic phrase
			// so an API consumer with no log access cannot probe webhook
			// validity.
			slog.Warn("test channel failed",
				"component", "alert",
				"channel_id", ch.ID,
				"channel_type", ch.Type,
				"err", err)
			return response.Fail(c, http.StatusBadGateway, response.ErrChannelError, "channel delivery failed; check channel configuration")
		}
	case "telegram":
		var cfg struct {
			BotToken string `json:"bot_token"`
			ChatID   string `json:"chat_id"`
		}
		if err := json.Unmarshal([]byte(ch.Config), &cfg); err != nil || cfg.BotToken == "" || cfg.ChatID == "" {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "invalid telegram config: bot_token and chat_id required")
		}
		if err := channels.SendTelegram(cfg.BotToken, cfg.ChatID, title, message, "info"); err != nil {
			// Same reasoning as the discord branch above.
			slog.Warn("test channel failed",
				"component", "alert",
				"channel_id", ch.ID,
				"channel_type", ch.Type,
				"err", err)
			return response.Fail(c, http.StatusBadGateway, response.ErrChannelError, "channel delivery failed; check channel configuration")
		}
	case "webhook":
		var cfg struct {
			WebhookURL string `json:"webhook_url"`
		}
		if err := json.Unmarshal([]byte(ch.Config), &cfg); err != nil || cfg.WebhookURL == "" {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "invalid webhook config: webhook_url required")
		}
		if err := channels.SendWebhook(cfg.WebhookURL, title, message, "info"); err != nil {
			// Same reasoning as the discord branch above — the error never
			// contains the URL, but the client message stays generic.
			slog.Warn("test channel failed",
				"component", "alert",
				"channel_id", ch.ID,
				"channel_type", ch.Type,
				"err", err)
			return response.Fail(c, http.StatusBadGateway, response.ErrChannelError, "channel delivery failed; check channel configuration")
		}
	default:
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "unsupported channel type")
	}

	return response.OK(c, map[string]string{"status": "sent"})
}

// --- Rule CRUD ---

func (h *Handler) ListRules(c echo.Context) error {
	rows, err := h.DB.Query("SELECT id, name, type, condition, channel_ids, severity, cooldown, node_scope, node_ids, enabled, created_at FROM alert_rules ORDER BY id")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to list rules")
	}
	defer rows.Close()

	var list []AlertRule
	for rows.Next() {
		var r AlertRule
		var enabled int
		if err := rows.Scan(&r.ID, &r.Name, &r.Type, &r.Condition, &r.ChannelIDs, &r.Severity, &r.Cooldown, &r.NodeScope, &r.NodeIDs, &enabled, &r.CreatedAt); err != nil {
			continue
		}
		r.Enabled = enabled == 1
		r.Evaluated = ruleTypeEvaluated(r.Type)
		r.Severity = ruleSeverity(r.Type, r.Severity) // rows stored before it was fixed
		list = append(list, r)
	}
	if list == nil {
		list = []AlertRule{}
	}
	return response.OK(c, list)
}

func (h *Handler) CreateRule(c echo.Context) error {
	var req struct {
		Name       string `json:"name"`
		Type       string `json:"type"`
		Condition  string `json:"condition"`
		ChannelIDs string `json:"channel_ids"`
		Severity   string `json:"severity"`
		Cooldown   *int   `json:"cooldown"`
		NodeScope  string `json:"node_scope"`
		NodeIDs    string `json:"node_ids"`
		Enabled    *bool  `json:"enabled"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
	}
	if req.Name == "" || req.Type == "" || req.Condition == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "name, type, and condition are required")
	}
	if !ruleTypeEvaluated(req.Type) {
		return failRuleTypeNotEvaluated(c, req.Type, "the rule would never fire")
	}
	if !json.Valid([]byte(req.Condition)) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "condition must be valid JSON")
	}

	if req.ChannelIDs == "" {
		req.ChannelIDs = "[]"
	}
	if req.Severity == "" {
		req.Severity = "warning"
	}
	req.Severity = ruleSeverity(req.Type, req.Severity)
	cooldown := 300
	if req.Cooldown != nil {
		cooldown = *req.Cooldown
	}
	if why := ruleValuesRefusal(req.Type, req.Condition, cooldown); why != "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, why)
	}
	if req.NodeScope == "" {
		req.NodeScope = "all"
	}
	if req.NodeIDs == "" {
		req.NodeIDs = "[]"
	}
	if !nodeScopeNamesANode(req.NodeScope, req.NodeIDs) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, nodeScopeRefusal)
	}
	enabled := 1
	if req.Enabled != nil && !*req.Enabled {
		enabled = 0
	}

	result, err := h.DB.Exec("INSERT INTO alert_rules (name, type, condition, channel_ids, severity, cooldown, node_scope, node_ids, enabled) VALUES (?,?,?,?,?,?,?,?,?)",
		req.Name, req.Type, req.Condition, req.ChannelIDs, req.Severity, cooldown, req.NodeScope, req.NodeIDs, enabled)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to create rule")
	}
	id, _ := result.LastInsertId()
	return response.OK(c, map[string]int64{"id": id})
}

func (h *Handler) UpdateRule(c echo.Context) error {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidID, "invalid rule id")
	}

	var req struct {
		Name       *string `json:"name"`
		Type       *string `json:"type"`
		Condition  *string `json:"condition"`
		ChannelIDs *string `json:"channel_ids"`
		Severity   *string `json:"severity"`
		Cooldown   *int    `json:"cooldown"`
		NodeScope  *string `json:"node_scope"`
		NodeIDs    *string `json:"node_ids"`
		Enabled    *bool   `json:"enabled"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
	}

	// Read current rule
	var current AlertRule
	var currentEnabled int
	err = h.DB.QueryRow("SELECT id, name, type, condition, channel_ids, severity, cooldown, node_scope, node_ids, enabled, created_at FROM alert_rules WHERE id=?", id).
		Scan(&current.ID, &current.Name, &current.Type, &current.Condition, &current.ChannelIDs, &current.Severity, &current.Cooldown, &current.NodeScope, &current.NodeIDs, &currentEnabled, &current.CreatedAt)
	if err == sql.ErrNoRows {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "rule not found")
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to query rule")
	}
	// Kept only to be deleted: switched on or edited, it would still never
	// fire, and would look as if it did.
	if !ruleTypeEvaluated(current.Type) {
		return failRuleTypeNotEvaluated(c, current.Type, "the rule can only be deleted")
	}

	if req.Name != nil {
		current.Name = *req.Name
	}
	if req.Type != nil {
		if !ruleTypeEvaluated(*req.Type) {
			return failRuleTypeNotEvaluated(c, *req.Type, "the rule would never fire")
		}
		current.Type = *req.Type
	}
	if req.Condition != nil {
		if !json.Valid([]byte(*req.Condition)) {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "condition must be valid JSON")
		}
		current.Condition = *req.Condition
	}
	if req.ChannelIDs != nil {
		current.ChannelIDs = *req.ChannelIDs
	}
	if req.Severity != nil {
		current.Severity = *req.Severity
	}
	current.Severity = ruleSeverity(current.Type, current.Severity)
	if req.Cooldown != nil {
		current.Cooldown = *req.Cooldown
	}
	if req.NodeScope != nil {
		current.NodeScope = *req.NodeScope
	}
	if req.NodeIDs != nil {
		current.NodeIDs = *req.NodeIDs
	}
	if req.Condition != nil || req.Cooldown != nil || req.Type != nil {
		if why := ruleValuesRefusal(current.Type, current.Condition, current.Cooldown); why != "" {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, why)
		}
	}
	// Only when the update sets it: a rule stored with such a scope before
	// can still be switched off or renamed.
	if (req.NodeScope != nil || req.NodeIDs != nil) && !nodeScopeNamesANode(current.NodeScope, current.NodeIDs) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, nodeScopeRefusal)
	}
	enabled := currentEnabled
	if req.Enabled != nil {
		if *req.Enabled {
			enabled = 1
		} else {
			enabled = 0
		}
	}

	_, err = h.DB.Exec("UPDATE alert_rules SET name=?, type=?, condition=?, channel_ids=?, severity=?, cooldown=?, node_scope=?, node_ids=?, enabled=? WHERE id=?",
		current.Name, current.Type, current.Condition, current.ChannelIDs, current.Severity, current.Cooldown, current.NodeScope, current.NodeIDs, enabled, id)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to update rule")
	}
	return response.OK(c, nil)
}

func (h *Handler) DeleteRule(c echo.Context) error {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidID, "invalid rule id")
	}
	res, err := h.DB.Exec("DELETE FROM alert_rules WHERE id=?", id)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to delete rule")
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "rule not found")
	}
	return response.OK(c, nil)
}

// --- History ---

func (h *Handler) ListHistory(c echo.Context) error {
	page, _ := strconv.Atoi(c.QueryParam("page"))
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit

	var total int
	if err := h.DB.QueryRow("SELECT COUNT(*) FROM alert_history").Scan(&total); err != nil {
		logger().Warn("alert history count failed, total may be inaccurate", "error", err)
	}

	rows, err := h.DB.Query("SELECT id, rule_id, rule_name, type, severity, message, node_id, sent_channels, created_at FROM alert_history ORDER BY id DESC LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to list history")
	}
	defer rows.Close()

	var list []AlertHistoryEntry
	for rows.Next() {
		var e AlertHistoryEntry
		if err := rows.Scan(&e.ID, &e.RuleID, &e.RuleName, &e.Type, &e.Severity, &e.Message, &e.NodeID, &e.SentChannels, &e.CreatedAt); err != nil {
			continue
		}
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to list history")
	}
	if list == nil {
		list = []AlertHistoryEntry{}
	}

	return response.OK(c, map[string]interface{}{
		"items": list,
		"total": total,
		"page":  page,
		"limit": limit,
	})
}

func (h *Handler) ClearHistory(c echo.Context) error {
	_, err := h.DB.Exec("DELETE FROM alert_history")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "failed to clear history")
	}
	return response.OK(c, nil)
}
