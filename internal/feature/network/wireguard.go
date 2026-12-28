package network

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

// WireGuardHandler exposes REST handlers for WireGuard VPN management.
type WireGuardHandler struct {
	Cmd exec.Commander
}

// ---------- Types ----------

// WireGuardStatus represents the installation status of WireGuard tools.
type WireGuardStatus struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
}

// WireGuardInterface represents a WireGuard interface with its configuration and peers.
type WireGuardInterface struct {
	Name       string          `json:"name"`
	Active     bool            `json:"active"`
	PublicKey  string          `json:"public_key"`
	ListenPort int             `json:"listen_port"`
	Address    string          `json:"address,omitempty"`
	DNS        string          `json:"dns,omitempty"`
	Peers      []WireGuardPeer `json:"peers"`
	// Autostart is whether wg-quick@<name> starts at boot. Absent when that
	// could not be told, as from a node that predates the field.
	Autostart *bool `json:"autostart,omitempty"`
}

// WireGuardPeer represents a peer in a WireGuard interface.
type WireGuardPeer struct {
	PublicKey       string   `json:"public_key"`
	Endpoint        string   `json:"endpoint"`
	AllowedIPs      []string `json:"allowed_ips"`
	LatestHandshake int64    `json:"latest_handshake"`
	TransferRx      uint64   `json:"transfer_rx"`
	TransferTx      uint64   `json:"transfer_tx"`
}

// CreateWGConfigRequest is the request body for creating a new WireGuard config.
type CreateWGConfigRequest struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// ---------- Validation ----------

// validWGName matches safe WireGuard interface names (path traversal prevention).
var validWGName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,14}$`)

// containsDangerousWGDirective checks if a WireGuard config contains PostUp/PostDown/PreUp/PreDown
// directives that wg-quick would execute as shell commands.
func containsDangerousWGDirective(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(strings.ToLower(line))
		for _, directive := range []string{"postup", "postdown", "preup", "predown"} {
			if strings.HasPrefix(trimmed, directive) {
				rest := strings.TrimPrefix(trimmed, directive)
				rest = strings.TrimSpace(rest)
				if rest == "" || strings.HasPrefix(rest, "=") {
					return true
				}
			}
		}
	}
	return false
}

// ---------- Helpers ----------

// wgConfigDir is the directory where WireGuard config files are stored. A var
// so tests can move it.
var wgConfigDir = "/etc/wireguard"

// parseWGDump parses the output of `wg show <name> dump` (machine-readable, tab-separated).
// First line: interface (private_key, public_key, listen_port, fwmark)
// Subsequent lines: peers (public_key, preshared_key, endpoint, allowed_ips, latest_handshake, transfer_rx, transfer_tx, persistent_keepalive)
func parseWGDump(dump string) (publicKey string, listenPort int, peers []WireGuardPeer) {
	lines := strings.Split(strings.TrimSpace(dump), "\n")
	if len(lines) == 0 {
		return
	}

	// Parse interface line
	ifaceFields := strings.Split(lines[0], "\t")
	if len(ifaceFields) >= 3 {
		publicKey = ifaceFields[1]
		listenPort, _ = strconv.Atoi(ifaceFields[2])
	}

	// Parse peer lines
	for _, line := range lines[1:] {
		fields := strings.Split(line, "\t")
		if len(fields) < 8 {
			continue
		}

		var allowedIPs []string
		if fields[3] != "(none)" && fields[3] != "" {
			allowedIPs = strings.Split(fields[3], ",")
		}

		handshake, _ := strconv.ParseInt(fields[4], 10, 64)
		rx, _ := strconv.ParseUint(fields[5], 10, 64)
		tx, _ := strconv.ParseUint(fields[6], 10, 64)

		endpoint := fields[2]
		if endpoint == "(none)" {
			endpoint = ""
		}

		peers = append(peers, WireGuardPeer{
			PublicKey:       fields[0],
			Endpoint:        endpoint,
			AllowedIPs:      allowedIPs,
			LatestHandshake: handshake,
			TransferRx:      rx,
			TransferTx:      tx,
		})
	}

	return
}

// parseWGConfField extracts a field value from a WireGuard config file content.
func parseWGConfField(content, field string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), strings.ToLower(field)) {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[1])
			}
		}
	}
	return ""
}

// isWGInterfaceActive checks if a WireGuard interface is currently active.
func (h *WireGuardHandler) isWGInterfaceActive(name string) bool {
	output, err := h.Cmd.Run("ip", "link", "show", "type", "wireguard")
	if err != nil {
		return false
	}
	return strings.Contains(output, " "+name+":") // "wg0:" is also the end of "mywg0:"
}

// wgAutostart asks systemd whether wg-quick@<name> starts at boot. Only
// "enabled" says yes. "enabled-runtime" lasts until the next boot, and
// disabled, linked, masked and not-found never start it: no. Anything else —
// static or indirect, where other units decide, or a systemctl that is missing
// or does not answer — is nil, not no. is-enabled exits non-zero for every
// answer but the enabled ones, so only the word it prints counts.
func (h *WireGuardHandler) wgAutostart(name string) *bool {
	out, _ := h.Cmd.RunWithTimeout(10*time.Second, "systemctl", "is-enabled", "wg-quick@"+name)
	for _, line := range strings.Split(out, "\n") {
		var on bool
		switch strings.TrimSpace(line) {
		case "enabled":
			on = true
		case "enabled-runtime", "disabled", "linked", "linked-runtime", "masked", "masked-runtime", "not-found":
		default:
			continue
		}
		return &on
	}
	return nil
}

// listWGConfigNames returns the names of all .conf files in /etc/wireguard/.
func listWGConfigNames() ([]string, error) {
	entries, err := os.ReadDir(wgConfigDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".conf") {
			names = append(names, strings.TrimSuffix(e.Name(), ".conf"))
		}
	}
	return names, nil
}

const maskedKey = "********"

// withStoredKey puts the private key of the saved configuration back where the
// edited one still has the mask it was shown with. ok is false when the mask
// stands anywhere else, or there is no key to put back.
func withStoredKey(edited, stored string) (string, bool) {
	key := ""
	for _, line := range strings.Split(stored, "\n") {
		if name, value, ok := strings.Cut(line, "="); ok && strings.EqualFold(strings.TrimSpace(name), "PrivateKey") {
			key = strings.TrimSpace(value)
			break
		}
	}
	lines := strings.Split(edited, "\n")
	for i, line := range lines {
		if !strings.Contains(line, maskedKey) {
			continue
		}
		name, value, _ := strings.Cut(line, "=")
		if key == "" || !strings.EqualFold(strings.TrimSpace(name), "PrivateKey") || strings.TrimSpace(value) != maskedKey {
			return "", false
		}
		lines[i] = name + "= " + key
	}
	return strings.Join(lines, "\n"), true
}

// maskPrivateKey replaces PrivateKey value in a WireGuard config with asterisks.
func maskPrivateKey(content string) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "privatekey") {
			parts := strings.SplitN(trimmed, "=", 2)
			if len(parts) == 2 {
				lines[i] = parts[0] + "= " + maskedKey
			}
		}
	}
	return strings.Join(lines, "\n")
}

// ---------- Handlers ----------

// GetStatus returns WireGuard installation status.
// GET /network/wireguard/status
func (h *WireGuardHandler) GetStatus(c echo.Context) error {
	status := WireGuardStatus{}

	if !h.Cmd.Exists("wg") {
		return response.OK(c, status)
	}

	status.Installed = true
	versionOutput, err := h.Cmd.Run("wg", "--version")
	if err == nil {
		status.Version = strings.TrimSpace(versionOutput)
	}

	return response.OK(c, status)
}

// Install installs wireguard-tools via apt.
// POST /network/wireguard/install
func (h *WireGuardHandler) Install(c echo.Context) error {
	// A repository that cannot be fetched — Proxmox's enterprise one, without
	// a subscription — does not stop the install: wireguard-tools comes from
	// Debian's. It is passed on as a warning.
	notice, err := exec.AptUpdateForInstall(c.Request().Context(), h.Cmd)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrAPTUpdateError,
			"Failed to update package lists: "+response.SanitizeOutput(err.Error()))
	}

	output, err := exec.AptInstall(c.Request().Context(), h.Cmd, "wireguard-tools")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWGInstallError,
			"Failed to install wireguard-tools: "+response.SanitizeOutput(err.Error()))
	}

	resp := map[string]interface{}{
		"message":        "WireGuard tools installed successfully",
		"install_output": strings.TrimSpace(output),
	}
	if notice != nil {
		resp["warnings"] = response.RepoWarnings(notice.Unauthorized, notice.Failed)
	}
	return response.OK(c, resp)
}

// refuseDNSWithoutResolvconf answers bringing up, now or at boot, a
// configuration that sets DNS = on a host with no resolvconf. wg-quick hands
// the servers to resolvconf, and where there is none — Debian and Proxmox VE
// install none — it fails and removes the interface again. A server seldom
// wants the tunnel's DNS anyway, so the answer is to drop the line. refused is
// true when it answered.
func (h *WireGuardHandler) refuseDNSWithoutResolvconf(c echo.Context, name string) (refused bool, err error) {
	data, err := os.ReadFile(filepath.Join(wgConfigDir, name+".conf"))
	if err != nil || parseWGConfField(string(data), "DNS") == "" || h.Cmd.Exists("resolvconf") {
		return false, nil
	}
	return true, response.FailWith(c, http.StatusConflict, response.ErrWGResolvconfMissing,
		fmt.Sprintf("%s sets DNS, and this host has no resolvconf for wg-quick to hand it to; remove the DNS line", name),
		map[string]string{"iface": name})
}

// ListInterfaces returns all WireGuard interfaces with their status.
// GET /network/wireguard/interfaces
func (h *WireGuardHandler) ListInterfaces(c echo.Context) error {
	names, err := listWGConfigNames()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWGListError,
			"Failed to list WireGuard configs: "+response.SanitizeOutput(err.Error()))
	}

	interfaces := make([]WireGuardInterface, 0, len(names))
	for _, name := range names {
		iface := WireGuardInterface{
			Name:   name,
			Active: h.isWGInterfaceActive(name),
			Peers:  []WireGuardPeer{},
		}

		confPath := filepath.Join(wgConfigDir, name+".conf")
		confData, _ := os.ReadFile(confPath)
		h.populateWGInterface(&iface, string(confData))

		interfaces = append(interfaces, iface)
	}

	return response.OK(c, interfaces)
}

// populateWGInterface fills Address/DNS (always from the config), Autostart
// (from systemd) and the runtime-ish fields PublicKey/ListenPort/Peers. When the interface is up those
// come from `wg show`; when it's down they're derived from the config file
// (pubkey from PrivateKey, port from ListenPort, peers from [Peer] blocks) so a
// stopped interface still yields a valid client config and correct peer list.
func (h *WireGuardHandler) populateWGInterface(iface *WireGuardInterface, confData string) {
	iface.Address = parseWGConfField(confData, "Address")
	iface.DNS = parseWGConfField(confData, "DNS")
	iface.Autostart = h.wgAutostart(iface.Name)

	if iface.Active {
		if dump, err := h.Cmd.Run("wg", "show", iface.Name, "dump"); err == nil {
			iface.PublicKey, iface.ListenPort, iface.Peers = parseWGDump(dump)
		}
	} else {
		if priv := parseWGConfField(confData, "PrivateKey"); priv != "" {
			if pub, perr := h.Cmd.RunWithInput(priv, "wg", "pubkey"); perr == nil {
				iface.PublicKey = strings.TrimSpace(pub)
			}
		}
		if lp := parseWGConfField(confData, "ListenPort"); lp != "" {
			iface.ListenPort, _ = strconv.Atoi(lp)
		}
		iface.Peers = parseWGConfPeers(confData)
	}
	// No peers is an empty list, not null: the page reads its length, and an
	// interface brought up before its first peer took the whole page down.
	if iface.Peers == nil {
		iface.Peers = []WireGuardPeer{}
	}
}

// GetInterface returns detailed info for a single WireGuard interface.
// GET /network/wireguard/interfaces/:name
func (h *WireGuardHandler) GetInterface(c echo.Context) error {
	name := c.Param("name")
	if !validWGName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid interface name")
	}

	confPath := filepath.Join(wgConfigDir, name+".conf")
	if _, err := os.Stat(confPath); os.IsNotExist(err) {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Interface config not found")
	}

	iface := WireGuardInterface{
		Name:   name,
		Active: h.isWGInterfaceActive(name),
		Peers:  []WireGuardPeer{},
	}

	confData, _ := os.ReadFile(confPath)
	h.populateWGInterface(&iface, string(confData))

	return response.OK(c, iface)
}

// parseWGConfPeers extracts the [Peer] blocks from a WireGuard config file so a
// down interface still reports its configured peers (wg show only works when the
// interface is up).
func parseWGConfPeers(conf string) []WireGuardPeer {
	peers := []WireGuardPeer{}
	var cur *WireGuardPeer
	flush := func() {
		if cur != nil {
			peers = append(peers, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(conf, "\n") {
		t := strings.TrimSpace(line)
		if strings.EqualFold(t, "[Peer]") {
			flush()
			cur = &WireGuardPeer{AllowedIPs: []string{}}
			continue
		}
		if strings.HasPrefix(t, "[") {
			flush()
			continue
		}
		if cur == nil {
			continue
		}
		eq := strings.IndexByte(t, '=')
		if eq < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(t[:eq]))
		val := strings.TrimSpace(t[eq+1:])
		switch key {
		case "publickey":
			cur.PublicKey = val
		case "endpoint":
			cur.Endpoint = val
		case "allowedips":
			for _, ip := range strings.Split(val, ",") {
				if ip = strings.TrimSpace(ip); ip != "" {
					cur.AllowedIPs = append(cur.AllowedIPs, ip)
				}
			}
		}
	}
	flush()
	return peers
}

// InterfaceUp brings up a WireGuard interface.
// POST /network/wireguard/interfaces/:name/up
func (h *WireGuardHandler) InterfaceUp(c echo.Context) error {
	name := c.Param("name")
	if !validWGName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid interface name")
	}

	confPath := filepath.Join(wgConfigDir, name+".conf")
	if _, err := os.Stat(confPath); os.IsNotExist(err) {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Interface config not found")
	}
	if refused, err := h.refuseDNSWithoutResolvconf(c, name); refused {
		return err
	}

	output, err := h.Cmd.Run("wg-quick", "up", name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWGUpError,
			"Failed to bring up interface: "+response.SanitizeOutput(err.Error()+"\n"+output))
	}

	return response.OK(c, map[string]string{"message": fmt.Sprintf("Interface %s is now up", name)})
}

// InterfaceDown brings down a WireGuard interface.
// POST /network/wireguard/interfaces/:name/down
func (h *WireGuardHandler) InterfaceDown(c echo.Context) error {
	name := c.Param("name")
	if !validWGName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid interface name")
	}

	output, err := h.Cmd.Run("wg-quick", "down", name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWGDownError,
			"Failed to bring down interface: "+response.SanitizeOutput(err.Error()+"\n"+output))
	}

	return response.OK(c, map[string]string{"message": fmt.Sprintf("Interface %s is now down", name)})
}

// CreateConfig creates a new WireGuard config file.
// POST /network/wireguard/configs
func (h *WireGuardHandler) CreateConfig(c echo.Context) error {
	var req CreateWGConfigRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if !validWGName.MatchString(req.Name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName,
			"Name must start with a letter, contain only alphanumeric, hyphens, underscores, max 15 chars")
	}

	if strings.TrimSpace(req.Content) == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrEmptyContent, "Config content cannot be empty")
	}

	if containsDangerousWGDirective(req.Content) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest,
			"WireGuard config must not contain PostUp/PostDown/PreUp/PreDown directives for security reasons")
	}

	confPath := filepath.Join(wgConfigDir, req.Name+".conf")
	if _, err := os.Stat(confPath); err == nil {
		return response.Fail(c, http.StatusConflict, response.ErrAlreadyExists,
			fmt.Sprintf("Config %s already exists", req.Name))
	}

	// Ensure directory exists
	if err := os.MkdirAll(wgConfigDir, 0700); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDirError,
			"Failed to create config directory: "+response.SanitizeOutput(err.Error()))
	}

	if err := atomicWriteFile(confPath, []byte(req.Content), 0600); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWriteError,
			"Failed to write config file: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]string{
		"message": fmt.Sprintf("Config %s created", req.Name),
		"path":    confPath,
	})
}

// atomicWriteFile writes to a temp file in the same directory then renames
// over the target, so a mid-write crash can't leave a half-formed wg config
// that `wg-quick up` would fail on.
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// GetConfig reads a WireGuard config file with PrivateKey masked.
// GET /network/wireguard/configs/:name
func (h *WireGuardHandler) GetConfig(c echo.Context) error {
	name := c.Param("name")
	if !validWGName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid config name")
	}

	confPath := filepath.Join(wgConfigDir, name+".conf")
	data, err := os.ReadFile(confPath)
	if err != nil {
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Config not found")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrReadError,
			"Failed to read config: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]any{
		"name":    name,
		"content": maskPrivateKey(string(data)),
		// UpdateConfig puts the stored key back where the mask still stands. A
		// server older than this writes the asterisks into the file.
		"keeps_key": true,
	})
}

// UpdateConfig updates a WireGuard config file.
// PUT /network/wireguard/configs/:name
func (h *WireGuardHandler) UpdateConfig(c echo.Context) error {
	name := c.Param("name")
	if !validWGName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid config name")
	}

	var req struct {
		Content string `json:"content"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if strings.TrimSpace(req.Content) == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrEmptyContent, "Config content cannot be empty")
	}

	if containsDangerousWGDirective(req.Content) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest,
			"WireGuard config must not contain PostUp/PostDown/PreUp/PreDown directives for security reasons")
	}

	confPath := filepath.Join(wgConfigDir, name+".conf")
	if _, err := os.Stat(confPath); os.IsNotExist(err) {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Config not found")
	}

	if strings.Contains(req.Content, maskedKey) {
		stored, err := os.ReadFile(confPath)
		if err != nil {
			return response.Fail(c, http.StatusInternalServerError, response.ErrReadError,
				"Failed to read config: "+response.SanitizeOutput(err.Error()))
		}
		content, ok := withStoredKey(req.Content, string(stored))
		if !ok {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest,
				"The masked private key could not be filled in from the saved configuration")
		}
		req.Content = content
	}

	if err := atomicWriteFile(confPath, []byte(req.Content), 0600); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWriteError,
			"Failed to update config: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]string{"message": fmt.Sprintf("Config %s updated", name)})
}

// DeleteConfig deletes a WireGuard config file (brings interface down first if active).
// DELETE /network/wireguard/configs/:name
func (h *WireGuardHandler) DeleteConfig(c echo.Context) error {
	name := c.Param("name")
	if !validWGName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid config name")
	}

	confPath := filepath.Join(wgConfigDir, name+".conf")
	if _, err := os.Stat(confPath); os.IsNotExist(err) {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Config not found")
	}

	// Bring down interface if active
	if h.isWGInterfaceActive(name) {
		if out, err := h.Cmd.Run("wg-quick", "down", name); err != nil {
			// wg-quick reads the file to take the tunnel down, and one edited
			// into something it cannot read is still one to delete.
			slog.Warn("wg-quick could not take the tunnel down, removing its link", "component", "network", "iface", name,
				"error", err, "output", response.SanitizeOutput(strings.TrimSpace(out)))
			if out, err := h.Cmd.Run("ip", "link", "delete", "dev", name); err != nil {
				return response.Fail(c, http.StatusInternalServerError, response.ErrWGDownError,
					"Failed to bring down interface: "+response.SanitizeOutput(err.Error()+"\n"+out))
			}
		}
	}
	// Left enabled, the unit failed at every boot over a file that is gone.
	if on := h.wgAutostart(name); on != nil && *on {
		if out, err := h.Cmd.Run("systemctl", "disable", "wg-quick@"+name); err != nil {
			return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError,
				fmt.Sprintf("systemctl disable wg-quick@%s failed: %s", name, response.SanitizeOutput(out)))
		}
	}

	if err := os.Remove(confPath); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDeleteError,
			"Failed to delete config: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]string{"message": fmt.Sprintf("Config %s deleted", name)})
}
