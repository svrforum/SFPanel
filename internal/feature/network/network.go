package network

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/platform"
	"gopkg.in/yaml.v3"
)

// validInterfaceName matches safe Linux network interface names.
var validInterfaceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,14}$`)

// Handler exposes REST handlers for host network management
// (interfaces, DNS, routes, bonding, netplan configuration).
type Handler struct {
	Cmd exec.Commander
}

// ---------- Types ----------

// NetworkInterface represents a host network interface with its state and statistics.
type NetworkInterface struct {
	Name       string    `json:"name"`
	Type       string    `json:"type"`  // ethernet, loopback, bond, bridge, vlan, virtual
	State      string    `json:"state"` // up, down
	MacAddress string    `json:"mac_address"`
	MTU        int       `json:"mtu"`
	Speed      int       `json:"speed"` // Mbps (-1 if unavailable)
	Addresses  []IPAddr  `json:"addresses"`
	IsDefault  bool      `json:"is_default"`
	Driver     string    `json:"driver"`
	TxBytes    uint64    `json:"tx_bytes"`
	RxBytes    uint64    `json:"rx_bytes"`
	TxPackets  uint64    `json:"tx_packets"`
	RxPackets  uint64    `json:"rx_packets"`
	TxErrors   uint64    `json:"tx_errors"`
	RxErrors   uint64    `json:"rx_errors"`
	BondInfo   *BondInfo `json:"bond_info,omitempty"`
	// Kind is the link's kind as the kernel names it — bridge, bond, vlan,
	// veth, tun, wireguard… — and empty for a physical NIC or loopback.
	Kind string `json:"kind"`
	// Master is the bridge or bond this interface is a port of. A port is
	// configured through its master, never by itself.
	Master string `json:"master,omitempty"`
}

// Capabilities says whether the panel may change this host's network.
type Capabilities struct {
	// Stack is what writes the host's network configuration (platform.Stack*).
	Stack string `json:"stack"`
	// Platform is "pve" on a Proxmox VE host, else the os-release ID.
	Platform string `json:"platform"`
	Writable bool   `json:"writable"`
	// Reason says why not, in English for the API; the page words it itself
	// from Platform and Stack.
	Reason string `json:"reason,omitempty"`
}

// IPAddr represents a single IP address assigned to an interface.
type IPAddr struct {
	Address string `json:"address"`
	Prefix  int    `json:"prefix"`
	Family  string `json:"family"` // ipv4, ipv6
}

// BondInfo holds bonding-specific information for a bond interface.
type BondInfo struct {
	Mode    string   `json:"mode"`
	Slaves  []string `json:"slaves"`
	Primary string   `json:"primary"`
}

// InterfaceDetail extends NetworkInterface with the current netplan configuration.
type InterfaceDetail struct {
	NetworkInterface
	Config *InterfaceConfig `json:"config"`
}

// InterfaceConfig describes the netplan-level configuration for an interface.
type InterfaceConfig struct {
	DHCP4     bool     `json:"dhcp4"`
	DHCP6     bool     `json:"dhcp6"`
	Addresses []string `json:"addresses"`
	Gateway4  string   `json:"gateway4"`
	Gateway6  string   `json:"gateway6"`
	DNS       []string `json:"dns"`
}

// ConfigureInterfaceRequest is the payload for PUT /network/interfaces/:name.
type ConfigureInterfaceRequest struct {
	DHCP4     *bool    `json:"dhcp4"`
	DHCP6     *bool    `json:"dhcp6"`
	Addresses []string `json:"addresses"`
	// Pointers so that omitting a gateway and clearing one are different
	// requests. They were plain strings assigned unconditionally, while
	// Addresses, DNS and MTU beside them were all nil-guarded — so any
	// partial update deleted the host's default route, and the config dialog
	// (which never prefilled the field) sent an empty one on every save.
	// nil leaves the existing value; "" clears it; a value sets it.
	Gateway4 *string  `json:"gateway4"`
	Gateway6 *string  `json:"gateway6"`
	DNS      []string `json:"dns"`
	MTU      *int     `json:"mtu"`
}

// DNSConfig holds the system-wide DNS configuration.
type DNSConfig struct {
	Servers []string `json:"servers"`
	Search  []string `json:"search"`
}

// Route represents a single entry from the kernel routing table.
type Route struct {
	Destination string `json:"destination"`
	Gateway     string `json:"gateway"`
	Interface   string `json:"interface"`
	Metric      int    `json:"metric"`
	Protocol    string `json:"protocol"`
	Scope       string `json:"scope"`
	// "blackhole", "unreachable", "prohibit" or "throw" when `ip route`
	// prefixed the line with a route type; empty for an ordinary route.
	Type string `json:"type,omitempty"`
}

// CreateBondRequest is the payload for POST /network/bonds.
type CreateBondRequest struct {
	Name    string   `json:"name"`
	Mode    string   `json:"mode"`
	Slaves  []string `json:"slaves"`
	Primary string   `json:"primary"`
}

// ---------- Cache ----------

// networkStatusCache caches the combined network status to avoid spawning
// multiple subprocesses (ip route, resolvectl, ethtool) on every request.
var networkStatusCache struct {
	sync.RWMutex
	interfaces []NetworkInterface
	routes     []Route
	dns        DNSConfig
	bonds      []NetworkInterface
	updatedAt  time.Time
}

const networkCacheTTL = 3 * time.Second

// cachedNetworkStatus returns cached network data, refreshing when stale.
func (h *Handler) cachedNetworkStatus() ([]NetworkInterface, []Route, DNSConfig, []NetworkInterface, error) {
	networkStatusCache.RLock()
	if time.Since(networkStatusCache.updatedAt) < networkCacheTTL && networkStatusCache.interfaces != nil {
		ifaces := make([]NetworkInterface, len(networkStatusCache.interfaces))
		copy(ifaces, networkStatusCache.interfaces)
		routes := make([]Route, len(networkStatusCache.routes))
		copy(routes, networkStatusCache.routes)
		dns := networkStatusCache.dns
		bonds := make([]NetworkInterface, len(networkStatusCache.bonds))
		copy(bonds, networkStatusCache.bonds)
		networkStatusCache.RUnlock()
		return ifaces, routes, dns, bonds, nil
	}
	networkStatusCache.RUnlock()

	networkStatusCache.Lock()
	defer networkStatusCache.Unlock()

	// Double-check after acquiring write lock
	if time.Since(networkStatusCache.updatedAt) < networkCacheTTL && networkStatusCache.interfaces != nil {
		ifaces := make([]NetworkInterface, len(networkStatusCache.interfaces))
		copy(ifaces, networkStatusCache.interfaces)
		routes := make([]Route, len(networkStatusCache.routes))
		copy(routes, networkStatusCache.routes)
		dns := networkStatusCache.dns
		bonds := make([]NetworkInterface, len(networkStatusCache.bonds))
		copy(bonds, networkStatusCache.bonds)
		return ifaces, routes, dns, bonds, nil
	}

	// Gather fresh data concurrently
	var ifaces []NetworkInterface
	var routeList []Route
	var ifaceErr, routeErr error
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		ifaces, ifaceErr = h.gatherInterfaces()
	}()
	go func() {
		defer wg.Done()
		routeList, routeErr = h.parseRoutes()
	}()

	dns := h.readDNSConfig()
	wg.Wait()

	if ifaceErr != nil {
		return nil, nil, DNSConfig{}, nil, ifaceErr
	}
	if routeErr != nil {
		return nil, nil, DNSConfig{}, nil, routeErr
	}

	// Sort interfaces: loopback last, then alphabetical
	sort.Slice(ifaces, func(i, j int) bool {
		if ifaces[i].Type == "loopback" && ifaces[j].Type != "loopback" {
			return false
		}
		if ifaces[i].Type != "loopback" && ifaces[j].Type == "loopback" {
			return true
		}
		return ifaces[i].Name < ifaces[j].Name
	})

	// Extract bonds
	bonds := make([]NetworkInterface, 0)
	for _, iface := range ifaces {
		if iface.Type == "bond" {
			bonds = append(bonds, iface)
		}
	}

	networkStatusCache.interfaces = ifaces
	networkStatusCache.routes = routeList
	networkStatusCache.dns = dns
	networkStatusCache.bonds = bonds
	networkStatusCache.updatedAt = time.Now()

	// Return copies
	ifacesCopy := make([]NetworkInterface, len(ifaces))
	copy(ifacesCopy, ifaces)
	routesCopy := make([]Route, len(routeList))
	copy(routesCopy, routeList)
	bondsCopy := make([]NetworkInterface, len(bonds))
	copy(bondsCopy, bonds)
	return ifacesCopy, routesCopy, dns, bondsCopy, nil
}

// invalidateNetworkCache forces the next request to re-fetch.
func invalidateNetworkCache() {
	networkStatusCache.Lock()
	networkStatusCache.updatedAt = time.Time{}
	networkStatusCache.Unlock()
}

// networkCapabilities works out whether the panel writes this host's network.
// It writes netplan and nothing else; and on Proxmox VE not even that, as the
// host's bridges are what every guest hangs off, and Proxmox writes them.
func networkCapabilities() Capabilities {
	info := platform.Get()
	caps := Capabilities{Stack: info.NetworkStack, Platform: info.OSID}
	switch {
	case info.PVE:
		caps.Platform = "pve"
		caps.Reason = "Proxmox VE manages this host's network; change it in the Proxmox web UI (:8006) under Node → System → Network"
	case info.NetworkStack == platform.StackUnknown:
		caps.Reason = "the panel changes the network only through netplan, which this host does not use"
	case info.NetworkStack != platform.StackNetplan:
		caps.Reason = "the panel changes the network only through netplan; this host's is managed by " + info.NetworkStack
	default:
		caps.Writable = true
	}
	return caps
}

// refuseReadOnly answers a network change on a host whose network the panel
// does not write. Every write handler calls it first, before it touches
// anything — the rollback baseline a save records included. refused is true
// when it answered.
func refuseReadOnly(c echo.Context) (refused bool, err error) {
	caps := networkCapabilities()
	if caps.Writable {
		return false, nil
	}
	return true, response.FailWith(c, http.StatusConflict, response.ErrNetworkReadOnly, caps.Reason,
		map[string]string{"stack": caps.Stack})
}

// ---------- Handlers ----------

// GetCapabilities says whether this host's network can be changed here.
// GET /network/capabilities
func (h *Handler) GetCapabilities(c echo.Context) error {
	return response.OK(c, networkCapabilities())
}

// ListInterfaces returns all host network interfaces with statistics.
func (h *Handler) ListInterfaces(c echo.Context) error {
	ifaces, _, _, _, err := h.cachedNetworkStatus()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetworkError, "failed to list interfaces: "+response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, ifaces)
}

// GetNetworkStatus returns a combined snapshot of interfaces, routes, DNS and bonds
// in a single API call to reduce frontend round-trips.
func (h *Handler) GetNetworkStatus(c echo.Context) error {
	ifaces, routes, dns, bonds, err := h.cachedNetworkStatus()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetworkError, "failed to gather network status: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]interface{}{
		"interfaces": ifaces,
		"routes":     routes,
		"dns":        dns,
		"bonds":      bonds,
	})
}

// GetInterface returns detailed information for a single interface including netplan config.
func (h *Handler) GetInterface(c echo.Context) error {
	name := c.Param("name")
	if !validInterfaceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid interface name")
	}

	ifaces, _, _, _, err := h.cachedNetworkStatus()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetworkError, "failed to get interfaces: "+response.SanitizeOutput(err.Error()))
	}

	var found *NetworkInterface
	for i := range ifaces {
		if ifaces[i].Name == name {
			found = &ifaces[i]
			break
		}
	}
	if found == nil {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, fmt.Sprintf("interface %s not found", name))
	}

	cfg := readNetplanConfigForInterface(name)

	detail := InterfaceDetail{
		NetworkInterface: *found,
		Config:           cfg,
	}
	return response.OK(c, detail)
}

// ConfigureInterface modifies the netplan configuration for a given interface.
func (h *Handler) ConfigureInterface(c echo.Context) error {
	if refused, err := refuseReadOnly(c); refused {
		return err
	}
	name := c.Param("name")
	if !validInterfaceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid interface name")
	}

	var req ConfigureInterfaceRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	// Validate addresses (must be valid CIDR)
	for _, addr := range req.Addresses {
		if _, _, err := net.ParseCIDR(addr); err != nil {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue,
				fmt.Sprintf("Invalid address %q: must be valid CIDR notation", addr))
		}
	}

	// Validate gateway4 (must be valid IPv4). An explicit "" is a request to
	// clear it and needs no validation; nil means the caller said nothing.
	if req.Gateway4 != nil && *req.Gateway4 != "" {
		ip := net.ParseIP(*req.Gateway4)
		if ip == nil || ip.To4() == nil {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue,
				fmt.Sprintf("Invalid gateway4 %q: must be a valid IPv4 address", *req.Gateway4))
		}
	}

	// Validate gateway6 (must be valid IPv6, including IPv4-mapped like ::ffff:x.x.x.x)
	if req.Gateway6 != nil && *req.Gateway6 != "" {
		if net.ParseIP(*req.Gateway6) == nil || !strings.Contains(*req.Gateway6, ":") {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue,
				fmt.Sprintf("Invalid gateway6 %q: must be a valid IPv6 address", *req.Gateway6))
		}
	}

	// Validate DNS entries
	for _, dns := range req.DNS {
		if net.ParseIP(dns) == nil {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue,
				fmt.Sprintf("Invalid DNS server %q: must be a valid IP address", dns))
		}
	}

	// Validate MTU range (576 minimum, 9216 max for jumbo frames)
	if req.MTU != nil {
		if *req.MTU < 576 || *req.MTU > 9216 {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue,
				fmt.Sprintf("MTU %d is out of valid range [576-9216]", *req.MTU))
		}
	}

	if err := updateNetplanInterface(name, &req); err != nil {
		if errors.Is(err, errNotConfigurable) {
			return response.Fail(c, http.StatusConflict, response.ErrInterfaceNotManaged, response.SanitizeOutput(err.Error()))
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetplanError, "failed to update netplan config: "+response.SanitizeOutput(err.Error()))
	}

	invalidateNetworkCache()
	return response.OK(c, map[string]string{"message": fmt.Sprintf("interface %s configuration updated", name)})
}

// ApplyNetplan validates and activates the current configuration. `generate`
// catches YAML / rule errors up front; actually applying via `apply` afterwards
// makes the change immediate. Remote admins who misconfigure their primary
// interface shouldn't be able to brick the server with one click.
//
// `netplan try --timeout=N` would auto-rollback on console input, which is
// the ideal tool, but it requires an interactive terminal the HTTP handler
// doesn't have. The `generate` + `apply` split at least rejects syntactic
// disasters before they take the network down.
func (h *Handler) ApplyNetplan(c echo.Context) error {
	if refused, err := refuseReadOnly(c); refused {
		return err
	}
	if out, err := h.Cmd.Run("netplan", "generate"); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrNetplanError,
			"netplan config invalid: "+response.SanitizeOutput(strings.TrimSpace(out)))
	}

	// Keep the way back. `generate` above rejects a malformed file; nothing
	// rejects a valid one that moves the host off the address the operator is
	// reaching it on, and that is the way this goes wrong. Save has already
	// rewritten the files by now, so the way back is the baseline the first
	// save recorded; with no save since the last confirmed apply, the files on
	// disk are the ones in effect.
	baseline, err := loadNetplanBaseline()
	if err != nil {
		slog.Warn("netplan apply: could not read the rollback baseline, using the files on disk",
			"component", "network", "error", err)
	}
	next, err := snapshotNetplan()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetplanError,
			"could not read the config to apply: "+response.SanitizeOutput(err.Error()))
	}
	if baseline == nil {
		baseline = &netplanBaseline{Files: next}
	}
	running := baseline.Files
	if baseline.Applied != nil {
		running = baseline.Applied
	}
	pauseNetplanRollback()
	// On disk before anything changes: after it, this process may be the one
	// thing on the host that knows the way back.
	baseline.BootID, baseline.Applied = currentBootID(), next
	if err := writeNetplanBaseline(*baseline); err != nil {
		slog.Warn("netplan apply: the way back could not be saved, a panel restart in the next minute would lose it",
			"component", "network", "error", err)
	}

	out, applyErr := netplanApply(h.Cmd, running)
	invalidateNetworkCache()

	// An apply that failed may have changed half of it, the address the panel
	// is reached on included, so the countdown runs then too.
	deadline := armNetplanRollback(baseline.Files, next, h.Cmd)
	answer := map[string]any{
		"message":          "netplan applied — confirm within 60 seconds or the previous configuration is restored",
		"rollback_pending": true,
		"timeout":          int(netplanRollbackTimeout.Seconds()),
		"deadline":         deadline.UnixMilli(),
	}
	if applyErr != nil {
		reason := response.SanitizeOutput(strings.TrimSpace(out))
		slog.Error("netplan apply reported an error; the previous configuration comes back unless this one is confirmed",
			"component", "network", "error", applyErr, "output", reason)
		if reason == "" {
			reason = response.SanitizeOutput(applyErr.Error())
		}
		answer["message"] = "netplan apply reported an error — the previous configuration is restored in 60 seconds unless you confirm"
		answer["apply_error"] = reason
	}
	return response.OK(c, answer)
}

// ConfirmNetplan cancels the pending auto-rollback.
//
// Reaching this endpoint is the proof: it can only be called over a working
// connection to the panel, which is exactly the thing a bad network change
// takes away. Silence is not ambiguous here — it means the request could not
// be made.
func (h *Handler) ConfirmNetplan(c echo.Context) error {
	if !confirmNetplan() {
		return response.OK(c, map[string]any{
			"message":          "nothing to confirm",
			"rollback_pending": false,
		})
	}
	slog.Info("netplan apply confirmed, rollback cancelled", "component", "network")
	return response.OK(c, map[string]any{
		"message":          "network configuration confirmed",
		"rollback_pending": false,
	})
}

// GetNetplanApplyStatus reports whether an apply is still waiting to be
// confirmed, so a page reloaded mid-window can pick the countdown back up.
func (h *Handler) GetNetplanApplyStatus(c echo.Context) error {
	deadline, pending := pendingNetplanRollback()
	if !pending {
		// A save records the way back; until an apply is confirmed the files on
		// disk are not what is running, and the next boot applies them.
		b, err := loadNetplanBaseline()
		if err != nil {
			slog.Warn("could not read whether the network has unapplied changes", "component", "network", "error", err)
		}
		return response.OK(c, map[string]any{"rollback_pending": false, "unapplied": b != nil})
	}
	return response.OK(c, map[string]any{
		"rollback_pending": true,
		"deadline":         deadline.UnixMilli(),
	})
}

// GetDNS returns the current system DNS configuration.
func (h *Handler) GetDNS(c echo.Context) error {
	_, _, dns, _, err := h.cachedNetworkStatus()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetworkError, "failed to read DNS: "+response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, dns)
}

// ConfigureDNS updates DNS servers via netplan configuration.
// PUT /network/dns  body: { servers: ["8.8.8.8", "1.1.1.1"] }
func (h *Handler) ConfigureDNS(c echo.Context) error {
	if refused, err := refuseReadOnly(c); refused {
		return err
	}
	var req struct {
		Servers []string `json:"servers"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	// Validate each server is a valid IP
	for _, s := range req.Servers {
		if net.ParseIP(s) == nil {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, fmt.Sprintf("Invalid DNS server: %s", s))
		}
	}

	if err := updateNetplanDNS(req.Servers, h.detectDefaultInterface()); err != nil {
		if errors.Is(err, errNotConfigurable) {
			return response.Fail(c, http.StatusConflict, response.ErrInterfaceNotManaged, response.SanitizeOutput(err.Error()))
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetplanError, "failed to update DNS: "+response.SanitizeOutput(err.Error()))
	}

	invalidateNetworkCache()
	return response.OK(c, map[string]string{"message": "DNS configuration updated"})
}

// GetRoutes returns the kernel routing table.
func (h *Handler) GetRoutes(c echo.Context) error {
	_, routes, _, _, err := h.cachedNetworkStatus()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetworkError, "failed to read routes: "+response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, routes)
}

// ListBonds returns only bond interfaces.
func (h *Handler) ListBonds(c echo.Context) error {
	_, _, _, bonds, err := h.cachedNetworkStatus()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetworkError, "failed to list bonds: "+response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, bonds)
}

// CreateBond adds a bond configuration to netplan.
func (h *Handler) CreateBond(c echo.Context) error {
	if refused, err := refuseReadOnly(c); refused {
		return err
	}
	var req CreateBondRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}
	if req.Name == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Bond name is required")
	}
	if len(req.Slaves) == 0 {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "At least one slave interface is required")
	}

	// Validate slave interface names
	for _, slave := range req.Slaves {
		if !isValidInterfaceName(slave) {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName,
				fmt.Sprintf("Invalid slave interface name: %s", slave))
		}
	}

	if req.Mode == "" {
		req.Mode = "active-backup"
	}

	// Validate bond mode against allowlist
	validBondModes := map[string]bool{
		"balance-rr":    true,
		"active-backup": true,
		"balance-xor":   true,
		"broadcast":     true,
		"802.3ad":       true,
		"balance-tlb":   true,
		"balance-alb":   true,
	}
	if !validBondModes[req.Mode] {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue,
			fmt.Sprintf("Invalid bond mode %q: must be one of balance-rr, active-backup, balance-xor, broadcast, 802.3ad, balance-tlb, balance-alb", req.Mode))
	}

	// Validate primary interface name if set
	if req.Primary != "" && !isValidInterfaceName(req.Primary) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName,
			fmt.Sprintf("Invalid primary interface name: %s", req.Primary))
	}

	if err := createNetplanBond(&req); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetplanError, "failed to create bond: "+response.SanitizeOutput(err.Error()))
	}
	invalidateNetworkCache()
	return response.OK(c, map[string]string{"message": fmt.Sprintf("bond %s created in netplan config", req.Name)})
}

// DeleteBond removes a bond from the netplan configuration.
func (h *Handler) DeleteBond(c echo.Context) error {
	if refused, err := refuseReadOnly(c); refused {
		return err
	}
	name := c.Param("name")
	if !validInterfaceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid bond name")
	}

	if err := deleteNetplanBond(name); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrNetplanError, "failed to delete bond: "+response.SanitizeOutput(err.Error()))
	}
	invalidateNetworkCache()
	return response.OK(c, map[string]string{"message": fmt.Sprintf("bond %s removed from netplan config", name)})
}

// ---------- Internal helpers ----------

// gatherInterfaces collects information about every network interface on the host.
func (h *Handler) gatherInterfaces() ([]NetworkInterface, error) {
	goIfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("net.Interfaces: %w", err)
	}

	defaultIface := h.detectDefaultInterface()
	links := h.readLinkKinds()

	result := make([]NetworkInterface, 0, len(goIfaces))
	present := make(map[string]bool, len(goIfaces))
	for _, iface := range goIfaces {
		present[iface.Name] = true
		ni := NetworkInterface{
			Name:       iface.Name,
			MacAddress: iface.HardwareAddr.String(),
			MTU:        iface.MTU,
			Speed:      -1,
			Addresses:  []IPAddr{},
		}

		// State
		// Up, and with a link: FlagUp alone is the administrator's wish, and an
		// unplugged cable read as active.
		if iface.Flags&net.FlagUp != 0 && iface.Flags&net.FlagRunning != 0 {
			ni.State = "up"
		} else {
			ni.State = "down"
		}

		// Default gateway interface
		ni.IsDefault = (iface.Name == defaultIface)

		// Type detection
		ni.Type = detectInterfaceType(iface.Name)
		if l, ok := links[iface.Name]; ok {
			ni.Kind, ni.Master = l.kind, l.master
		}

		// IP addresses
		addrs, err := iface.Addrs()
		if err == nil {
			for _, addr := range addrs {
				ipNet, ok := addr.(*net.IPNet)
				if !ok {
					// Try parsing as *net.IPAddr
					raw := addr.String()
					ip, ipn, parseErr := net.ParseCIDR(raw)
					if parseErr != nil {
						continue
					}
					prefix, _ := ipn.Mask.Size()
					family := "ipv4"
					if ip.To4() == nil {
						family = "ipv6"
					}
					ni.Addresses = append(ni.Addresses, IPAddr{
						Address: ip.String(),
						Prefix:  prefix,
						Family:  family,
					})
					continue
				}
				prefix, _ := ipNet.Mask.Size()
				family := "ipv4"
				if ipNet.IP.To4() == nil {
					family = "ipv6"
				}
				ni.Addresses = append(ni.Addresses, IPAddr{
					Address: ipNet.IP.String(),
					Prefix:  prefix,
					Family:  family,
				})
			}
		}

		// Speed (only meaningful for physical interfaces)
		ni.Speed = readInterfaceSpeed(iface.Name)

		// Driver
		ni.Driver = h.readInterfaceDriver(iface.Name)

		// Statistics
		ni.TxBytes = readSysStat(iface.Name, "tx_bytes")
		ni.RxBytes = readSysStat(iface.Name, "rx_bytes")
		ni.TxPackets = readSysStat(iface.Name, "tx_packets")
		ni.RxPackets = readSysStat(iface.Name, "rx_packets")
		ni.TxErrors = readSysStat(iface.Name, "tx_errors")
		ni.RxErrors = readSysStat(iface.Name, "rx_errors")

		// Bond info
		if ni.Type == "bond" {
			ni.BondInfo = readBondInfo(iface.Name)
		}

		result = append(result, ni)
	}
	pruneDriverMemo(present)

	return result, nil
}

// linkKind is a link's kind and master, from `ip -d -j link show`.
type linkKind struct{ kind, master string }

// readLinkKinds asks the kernel every link's kind and master in one call. A
// host without iproute2's JSON output gets none, and the page falls back on
// names and types.
func (h *Handler) readLinkKinds() map[string]linkKind {
	out, err := h.Cmd.Run("ip", "-d", "-j", "link", "show")
	if err != nil {
		return nil
	}
	return parseLinkKinds(out)
}

// parseLinkKinds reads `ip -d -j link show`: linkinfo.info_kind is bridge,
// bond, vlan, veth, tun… and absent for a physical NIC; master is the bridge
// or bond the link is a port of.
func parseLinkKinds(out string) map[string]linkKind {
	var links []struct {
		IfName   string `json:"ifname"`
		Master   string `json:"master"`
		LinkInfo *struct {
			InfoKind string `json:"info_kind"`
		} `json:"linkinfo"`
	}
	if err := json.Unmarshal([]byte(out), &links); err != nil {
		return nil
	}
	kinds := make(map[string]linkKind, len(links))
	for _, l := range links {
		k := linkKind{master: l.Master}
		if l.LinkInfo != nil {
			k.kind = l.LinkInfo.InfoKind
		}
		kinds[l.IfName] = k
	}
	return kinds
}

// detectInterfaceType determines the type of a network interface by inspecting sysfs.
func detectInterfaceType(name string) string {
	if name == "lo" {
		return "loopback"
	}

	base := filepath.Join("/sys/class/net", name)

	// Bond: /sys/class/net/{name}/bonding exists
	if dirExists(filepath.Join(base, "bonding")) {
		return "bond"
	}

	// Bridge: /sys/class/net/{name}/bridge exists
	if dirExists(filepath.Join(base, "bridge")) {
		return "bridge"
	}

	// VLAN: check for /proc/net/vlan/{name} or name contains '.'
	if fileExists(filepath.Join("/proc/net/vlan", name)) || strings.Contains(name, ".") {
		return "vlan"
	}

	// Check /sys/class/net/{name}/type — 1 means ethernet (ARPHRD_ETHER)
	typeVal := readSysFile(filepath.Join(base, "type"))
	if typeVal == "1" {
		// Physical ethernet has a device symlink
		if _, err := os.Stat(filepath.Join(base, "device")); err == nil {
			return "ethernet"
		}
		// ARPHRD_ETHER but no device → virtual (veth, tap, etc.)
		return "virtual"
	}

	return "virtual"
}

// detectDefaultInterface returns the name of the interface used for the default route.
func (h *Handler) detectDefaultInterface() string {
	out, err := h.Cmd.Run("ip", "route", "show", "default")
	if err != nil {
		return ""
	}
	// Expected: "default via 192.168.1.1 dev eth0 ..."
	fields := strings.Fields(out)
	for i, f := range fields {
		if f == "dev" && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	return ""
}

// readInterfaceSpeed reads the link speed in Mbps from sysfs. Returns -1 on failure.
func readInterfaceSpeed(name string) int {
	path := filepath.Join("/sys/class/net", name, "speed")
	data, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	val, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || val < 0 {
		return -1
	}
	return val
}

// driverMemo remembers the ethtool answer per interface name.
//
// Virtual interfaces — every veth, bridge and tunnel — have no device/driver
// symlink in sysfs, so they all fell through to `ethtool -i`: one fork per
// interface per cache miss, which on a host running thirty containers is
// forty forks every time the network status is refreshed, to learn forty
// times that a veth's driver is "veth". A driver does not change while the
// interface exists, so the answer is kept for the interface's lifetime; a
// name that disappears and comes back is re-asked (pruneDriverMemo).
var driverMemo = struct {
	sync.Mutex
	byName map[string]string
}{byName: map[string]string{}}

// readInterfaceDriver tries to determine the driver for an interface.
func (h *Handler) readInterfaceDriver(name string) string {
	// Try the sysfs device/driver symlink first
	link, err := os.Readlink(filepath.Join("/sys/class/net", name, "device", "driver"))
	if err == nil {
		return filepath.Base(link)
	}

	driverMemo.Lock()
	cached, ok := driverMemo.byName[name]
	driverMemo.Unlock()
	if ok {
		return cached
	}

	// Fallback: ethtool -i
	out, err := h.Cmd.Run("ethtool", "-i", name)
	if err != nil {
		return ""
	}
	driver := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "driver:") {
			driver = strings.TrimSpace(strings.TrimPrefix(line, "driver:"))
			break
		}
	}
	driverMemo.Lock()
	driverMemo.byName[name] = driver
	driverMemo.Unlock()
	return driver
}

// pruneDriverMemo forgets the interfaces that are gone. Nothing used to:
// Proxmox VE makes and removes tap, veth and firewall-bridge names with every
// guest start, stop and migration, and the memo kept every one it ever saw.
func pruneDriverMemo(present map[string]bool) {
	driverMemo.Lock()
	defer driverMemo.Unlock()
	for name := range driverMemo.byName {
		if !present[name] {
			delete(driverMemo.byName, name)
		}
	}
}

// readSysStat reads a numeric statistic from /sys/class/net/{name}/statistics/{stat}.
func readSysStat(name, stat string) uint64 {
	path := filepath.Join("/sys/class/net", name, "statistics", stat)
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	val, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	return val
}

// readBondInfo reads bonding details from sysfs.
func readBondInfo(name string) *BondInfo {
	base := filepath.Join("/sys/class/net", name, "bonding")
	info := &BondInfo{}

	// Mode: "balance-rr 0" → take first word
	modeRaw := readSysFile(filepath.Join(base, "mode"))
	parts := strings.Fields(modeRaw)
	if len(parts) > 0 {
		info.Mode = parts[0]
	}

	// Slaves
	slavesRaw := readSysFile(filepath.Join(base, "slaves"))
	if slavesRaw != "" {
		info.Slaves = strings.Fields(slavesRaw)
	} else {
		info.Slaves = []string{}
	}

	// Primary
	info.Primary = readSysFile(filepath.Join(base, "primary"))

	return info
}

// ---------- DNS ----------

// readDNSConfig reads DNS configuration from resolvectl or /etc/resolv.conf.
func (h *Handler) readDNSConfig() DNSConfig {
	cfg := DNSConfig{
		Servers: []string{},
		Search:  []string{},
	}

	// Try resolvectl first (systemd-resolved)
	out, err := h.Cmd.Run("resolvectl", "status")
	if err == nil {
		cfg = parseResolvectlOutput(out)
		if len(cfg.Servers) > 0 {
			return cfg
		}
	}

	// Fallback to /etc/resolv.conf
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return cfg
	}

	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "nameserver":
			cfg.Servers = append(cfg.Servers, fields[1])
		case "search", "domain":
			cfg.Search = append(cfg.Search, fields[1:]...)
		}
	}
	return cfg
}

// parseResolvectlOutput extracts DNS servers and search domains from resolvectl status output.
func parseResolvectlOutput(output string) DNSConfig {
	cfg := DNSConfig{
		Servers: []string{},
		Search:  []string{},
	}

	// resolvectl wraps. Values that do not fit continue on the next line with
	// no key in front of them, and reading only prefixed lines dropped every
	// one of those: on systemd 245 (Ubuntu 20.04) the servers are printed one
	// per line, so a host with three resolvers reported one, and on modern
	// systemd the extra search domains under a wrapped "DNS Domain:" vanished.
	//
	// Which block a bare line belongs to is decided by what is on it rather
	// than by indentation, because indentation is not guaranteed and a key
	// test cannot be "contains a colon" — an IPv6 resolver is full of them.
	const (
		none = iota
		servers
		search
	)
	block := none

	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)

		switch {
		case strings.HasPrefix(trimmed, "DNS Servers:"):
			block = servers
			cfg.Servers = appendIPs(cfg.Servers, strings.TrimPrefix(trimmed, "DNS Servers:"))
			continue
		case strings.HasPrefix(trimmed, "DNS Domain:"):
			block = search
			cfg.Search = append(cfg.Search, strings.Fields(strings.TrimPrefix(trimmed, "DNS Domain:"))...)
			continue
		}

		if trimmed == "" {
			block = none
			continue
		}

		switch block {
		case servers:
			// Every field has to be an address, or this is the next key —
			// "Current DNS Server:" and "Protocols:" both land here.
			if fields := strings.Fields(trimmed); allParseAsIP(fields) {
				cfg.Servers = append(cfg.Servers, fields...)
			} else {
				block = none
			}
		case search:
			if fields := strings.Fields(trimmed); allLookLikeDomains(fields) {
				cfg.Search = append(cfg.Search, fields...)
			} else {
				block = none
			}
		}
	}
	return cfg
}

// appendIPs adds the fields of s that parse as addresses.
func appendIPs(dst []string, s string) []string {
	for _, f := range strings.Fields(s) {
		if net.ParseIP(f) != nil {
			dst = append(dst, f)
		}
	}
	return dst
}

func allParseAsIP(fields []string) bool {
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		if net.ParseIP(f) == nil {
			return false
		}
	}
	return true
}

// allLookLikeDomains is the search-list equivalent: a routing-only domain
// starts with '~', an ordinary one contains a dot, and neither contains a
// colon — which is what separates them from the next key.
func allLookLikeDomains(fields []string) bool {
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		if strings.Contains(f, ":") {
			return false
		}
		if !strings.HasPrefix(f, "~") && !strings.Contains(f, ".") {
			return false
		}
	}
	return true
}

// ---------- Routes ----------

// parseRoutes parses the output of `ip route show`.
func (h *Handler) parseRoutes() ([]Route, error) {
	out, err := h.Cmd.Run("ip", "route", "show")
	if err != nil {
		return nil, fmt.Errorf("ip route show: %w", err)
	}

	routes := []Route{}
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		r := parseRouteLine(line)
		routes = append(routes, r)
	}
	return routes, nil
}

// parseRouteLine parses a single line from `ip route show`.
// Example lines:
//
//	default via 192.168.1.1 dev eth0 proto dhcp metric 100
//	192.168.1.0/24 dev eth0 proto kernel scope link src 192.168.1.100 metric 100
func parseRouteLine(line string) Route {
	fields := strings.Fields(line)
	r := Route{}
	if len(fields) == 0 {
		return r
	}

	// `ip route` prefixes non-unicast routes with their type:
	//   blackhole 10.0.0.0/24 proto static
	// Taking fields[0] as the destination read the keyword as the network and
	// dropped the real one, so a blackhole route showed up in the table as a
	// destination literally named "blackhole".
	start := 0
	switch fields[0] {
	case "blackhole", "unreachable", "prohibit", "throw":
		r.Type = fields[0]
		start = 1
	}
	if start >= len(fields) {
		// The type keyword with nothing after it. Keep the type rather than
		// inventing a destination.
		return r
	}
	r.Destination = fields[start]

	for i := start + 1; i < len(fields); i++ {
		switch fields[i] {
		case "via":
			if i+1 < len(fields) {
				r.Gateway = fields[i+1]
				i++
			}
		case "dev":
			if i+1 < len(fields) {
				r.Interface = fields[i+1]
				i++
			}
		case "proto":
			if i+1 < len(fields) {
				r.Protocol = fields[i+1]
				i++
			}
		case "scope":
			if i+1 < len(fields) {
				r.Scope = fields[i+1]
				i++
			}
		case "metric":
			if i+1 < len(fields) {
				val, err := strconv.Atoi(fields[i+1])
				if err == nil {
					r.Metric = val
				}
				i++
			}
		}
	}
	return r
}

// ---------- Netplan ----------

// netplanData represents the top-level netplan YAML structure.
type netplanData struct {
	Network *netplanNetwork `yaml:"network"`
}

type netplanNetwork struct {
	Version   int                         `yaml:"version,omitempty"`
	Renderer  string                      `yaml:"renderer,omitempty"`
	Ethernets map[string]*netplanEthernet `yaml:"ethernets,omitempty"`
	Bonds     map[string]*netplanBond     `yaml:"bonds,omitempty"`
	Bridges   map[string]*netplanBridge   `yaml:"bridges,omitempty"`
	Vlans     map[string]*netplanVlan     `yaml:"vlans,omitempty"`
	// Everything netplan supports that this struct does not model: wifis,
	// tunnels (which is where netplan-managed WireGuard lives), vrfs, modems,
	// dummy-devices. saveNetplanFile marshals this struct over the whole file,
	// so without a catch-all an MTU change on one ethernet silently deleted
	// the operator's Wi-Fi and VPN configuration — permanently, since the
	// write is atomic and there is no backup. Every nested sibling struct
	// below already had this; the top level was the one that did not.
	Extra map[string]interface{} `yaml:",inline"`
}

type netplanEthernet struct {
	DHCP4       *bool                  `yaml:"dhcp4,omitempty"`
	DHCP6       *bool                  `yaml:"dhcp6,omitempty"`
	Addresses   []string               `yaml:"addresses,omitempty"`
	Gateway4    string                 `yaml:"gateway4,omitempty"`
	Gateway6    string                 `yaml:"gateway6,omitempty"`
	Nameservers *netplanNameservers    `yaml:"nameservers,omitempty"`
	MTU         *int                   `yaml:"mtu,omitempty"`
	Routes      []map[string]string    `yaml:"routes,omitempty"`
	Extra       map[string]interface{} `yaml:",inline"`
}

type netplanBond struct {
	DHCP4       *bool                  `yaml:"dhcp4,omitempty"`
	DHCP6       *bool                  `yaml:"dhcp6,omitempty"`
	Addresses   []string               `yaml:"addresses,omitempty"`
	Gateway4    string                 `yaml:"gateway4,omitempty"`
	Gateway6    string                 `yaml:"gateway6,omitempty"`
	Nameservers *netplanNameservers    `yaml:"nameservers,omitempty"`
	MTU         *int                   `yaml:"mtu,omitempty"`
	Routes      []map[string]string    `yaml:"routes,omitempty"`
	Interfaces  []string               `yaml:"interfaces,omitempty"`
	Parameters  *netplanBondParameters `yaml:"parameters,omitempty"`
	Extra       map[string]interface{} `yaml:",inline"`
}

type netplanBondParameters struct {
	Mode    string                 `yaml:"mode,omitempty"`
	Primary string                 `yaml:"primary,omitempty"`
	Extra   map[string]interface{} `yaml:",inline"`
}

type netplanBridge struct {
	Extra map[string]interface{} `yaml:",inline"`
}

type netplanVlan struct {
	Extra map[string]interface{} `yaml:",inline"`
}

type netplanNameservers struct {
	Addresses []string `yaml:"addresses,omitempty"`
	Search    []string `yaml:"search,omitempty"`
}

// netplanDir is a package-level seam so tests can point netplan file
// discovery at a temp directory (same pattern as the injectable vars in
// internal/feature/system/handler.go: releaseAPIURL, osExecutable).
var netplanDir = "/etc/netplan"

// findNetplanFiles returns all YAML files in /etc/netplan/ sorted alphabetically.
func findNetplanFiles() ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(netplanDir, "*.yaml"))
	if err != nil {
		return nil, fmt.Errorf("glob netplan yaml: %w", err)
	}
	yml, err := filepath.Glob(filepath.Join(netplanDir, "*.yml"))
	if err == nil {
		matches = append(matches, yml...)
	}
	sort.Strings(matches)
	return matches, nil
}

// loadNetplanFile reads and parses a single netplan YAML file.
func loadNetplanFile(path string) (*netplanData, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var np netplanData
	if err := yaml.Unmarshal(data, &np); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &np, nil
}

// saveNetplanFile writes a netplanData struct back to the file atomically.
//
// The previous os.WriteFile call rewrote the target in place, leaving a
// window where a power loss or a panicking handler could persist a
// half-written YAML file. netplan-generate's parser then refused the
// truncated file and the next boot came up with no network configuration.
// We now write to <path>.<pid>.tmp in the same directory (so the rename
// is atomic across the filesystem boundary) and rename over the target.
func saveNetplanFile(path string, np *netplanData) error {
	data, err := yaml.Marshal(np)
	if err != nil {
		return fmt.Errorf("marshal netplan: %w", err)
	}
	// Before the first change since the last confirmed apply, keep the files
	// as they are: an apply that is never confirmed goes back to them.
	if err := recordNetplanBaseline(); err != nil {
		return fmt.Errorf("record the current config for rollback: %w", err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".netplan-")
	if err != nil {
		return fmt.Errorf("create temp in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	// Make sure the temp file is removed if anything below fails before
	// the successful rename.
	cleanup := func() { _ = os.Remove(tmpPath) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("write temp: %w", err)
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("chmod temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("fsync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanup()
		return fmt.Errorf("rename %s -> %s: %w", tmpPath, path, err)
	}
	return nil
}

// readNetplanConfigForInterface searches all netplan files for the configuration
// of the given interface name and returns it.
func readNetplanConfigForInterface(name string) *InterfaceConfig {
	files, err := findNetplanFiles()
	if err != nil || len(files) == 0 {
		return nil
	}

	for _, f := range files {
		np, err := loadNetplanFile(f)
		if err != nil || np.Network == nil {
			continue
		}

		// Check ethernets
		if np.Network.Ethernets != nil {
			if eth, ok := np.Network.Ethernets[name]; ok {
				return ethernetToConfig(eth)
			}
		}
		// Check bonds
		if np.Network.Bonds != nil {
			if bond, ok := np.Network.Bonds[name]; ok {
				return bondToConfig(bond)
			}
		}
	}
	return nil
}

// ethernetToConfig converts a netplan ethernet block to InterfaceConfig.
func ethernetToConfig(eth *netplanEthernet) *InterfaceConfig {
	cfg := &InterfaceConfig{
		Addresses: eth.Addresses,
		Gateway4:  savedGateway(eth.Gateway4, eth.Routes, false),
		Gateway6:  savedGateway(eth.Gateway6, eth.Routes, true),
		DNS:       []string{},
	}
	if cfg.Addresses == nil {
		cfg.Addresses = []string{}
	}
	if eth.DHCP4 != nil {
		cfg.DHCP4 = *eth.DHCP4
	}
	if eth.DHCP6 != nil {
		cfg.DHCP6 = *eth.DHCP6
	}
	if eth.Nameservers != nil {
		cfg.DNS = eth.Nameservers.Addresses
		if cfg.DNS == nil {
			cfg.DNS = []string{}
		}
	}
	return cfg
}

// bondToConfig converts a netplan bond block to InterfaceConfig.
func bondToConfig(bond *netplanBond) *InterfaceConfig {
	cfg := &InterfaceConfig{
		Addresses: bond.Addresses,
		Gateway4:  savedGateway(bond.Gateway4, bond.Routes, false),
		Gateway6:  savedGateway(bond.Gateway6, bond.Routes, true),
		DNS:       []string{},
	}
	if cfg.Addresses == nil {
		cfg.Addresses = []string{}
	}
	if bond.DHCP4 != nil {
		cfg.DHCP4 = *bond.DHCP4
	}
	if bond.DHCP6 != nil {
		cfg.DHCP6 = *bond.DHCP6
	}
	if bond.Nameservers != nil {
		cfg.DNS = bond.Nameservers.Addresses
		if cfg.DNS == nil {
			cfg.DNS = []string{}
		}
	}
	return cfg
}

// updateNetplanInterface modifies the netplan configuration for an interface.
// It finds the netplan file containing the interface or adds it to the first file.
func updateNetplanInterface(name string, req *ConfigureInterfaceRequest) error {
	files, err := findNetplanFiles()
	if err != nil {
		return fmt.Errorf("find netplan files: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("no netplan configuration files found in /etc/netplan/")
	}

	// Find which file contains this interface
	targetFile := ""
	var targetNP *netplanData

	for _, f := range files {
		np, loadErr := loadNetplanFile(f)
		if loadErr != nil || np.Network == nil {
			continue
		}
		if np.Network.Ethernets != nil {
			if _, ok := np.Network.Ethernets[name]; ok {
				targetFile = f
				targetNP = np
				break
			}
		}
		if np.Network.Bonds != nil {
			if _, ok := np.Network.Bonds[name]; ok {
				targetFile = f
				targetNP = np
				break
			}
		}
	}

	// If not found in any file, add to the first file under ethernets — unless
	// the name is something other than an ethernet. A bridge or a VLAN that
	// netplan already defines got a second definition under ethernets, which
	// netplan refuses ("changes device type"): the save answered 200, and
	// every later Apply failed until someone repaired the file by hand.
	if targetFile == "" {
		if section := netplanSectionOf(files, name); section != "" {
			return fmt.Errorf("%w: %s is defined under %s", errNotConfigurable, name, section)
		}
		if isVirtualLink(name) {
			return fmt.Errorf("%w: %s is a virtual interface netplan does not manage", errNotConfigurable, name)
		}
		targetFile = files[0]
		np, loadErr := loadNetplanFile(targetFile)
		if loadErr != nil {
			return fmt.Errorf("load %s: %w", targetFile, loadErr)
		}
		if np.Network == nil {
			np.Network = &netplanNetwork{Version: 2}
		}
		if np.Network.Ethernets == nil {
			np.Network.Ethernets = make(map[string]*netplanEthernet)
		}
		np.Network.Ethernets[name] = &netplanEthernet{}
		targetNP = np
	}

	// Update the interface configuration
	if targetNP.Network.Ethernets != nil {
		if eth, ok := targetNP.Network.Ethernets[name]; ok {
			applyConfigToEthernet(eth, req)
			return saveNetplanFile(targetFile, targetNP)
		}
	}
	if targetNP.Network.Bonds != nil {
		if bond, ok := targetNP.Network.Bonds[name]; ok {
			applyConfigToBond(bond, req)
			return saveNetplanFile(targetFile, targetNP)
		}
	}

	return fmt.Errorf("interface %s not found in netplan config after load", name)
}

// errNotConfigurable is an interface whose addressing this page cannot set.
var errNotConfigurable = errors.New("interface cannot be configured here")

// netplanSectionOf is the section, other than ethernets and bonds, that
// defines name in any of the files: bridges, vlans, or one of those the model
// does not know (wifis, tunnels, …). "" when none does.
func netplanSectionOf(files []string, name string) string {
	for _, f := range files {
		np, err := loadNetplanFile(f)
		if err != nil || np.Network == nil {
			continue
		}
		if _, ok := np.Network.Bridges[name]; ok {
			return "bridges"
		}
		if _, ok := np.Network.Vlans[name]; ok {
			return "vlans"
		}
		for section, v := range np.Network.Extra {
			if m, ok := v.(map[string]interface{}); ok {
				if _, ok := m[name]; ok {
					return section
				}
			}
		}
	}
	return ""
}

// sysClassNet is a seam for tests.
var sysClassNet = "/sys/class/net"

// isVirtualLink reports whether name is a live link with no device behind it:
// docker0, a compose bridge, a veth. A name that is not a live link at all is
// not virtual — it may be a card that is unplugged for now.
func isVirtualLink(name string) bool {
	base := filepath.Join(sysClassNet, name)
	if _, err := os.Lstat(base); err != nil {
		return false
	}
	_, err := os.Lstat(filepath.Join(base, "device"))
	return err != nil
}

// netplan deprecated gateway4 and gateway6 for a default route under routes,
// and netplan generate warns about every file that still has them. Gateways
// are saved as that route; reading takes either form. The route is written
// as 0.0.0.0/0 or ::/0 rather than "default", which netplan only reads
// from 0.103 on.

// isDefaultRoute reports whether r is the default route of one family.
func isDefaultRoute(r map[string]string, v6 bool) bool {
	switch r["to"] {
	case "0.0.0.0/0":
		return !v6
	case "::/0":
		return v6
	case "default":
		return strings.Contains(r["via"], ":") == v6
	}
	return false
}

// savedGateway is the gateway a netplan block holds for one family: the
// deprecated key if it is still there, else the first default route's via.
func savedGateway(legacy string, routes []map[string]string, v6 bool) string {
	if legacy != "" {
		return legacy
	}
	for _, r := range routes {
		if isDefaultRoute(r, v6) {
			return r["via"]
		}
	}
	return ""
}

// setDefaultRoute points the family's default route at gw, or removes it when
// gw is empty. An existing default route keeps its other keys (metric,
// on-link); every other route is left as it was.
func setDefaultRoute(routes []map[string]string, v6 bool, gw string) []map[string]string {
	for i, r := range routes {
		if !isDefaultRoute(r, v6) {
			continue
		}
		if gw == "" {
			return append(routes[:i:i], routes[i+1:]...)
		}
		r["via"] = gw
		return routes
	}
	if gw == "" {
		return routes
	}
	to := "0.0.0.0/0"
	if v6 {
		to = "::/0"
	}
	return append(routes, map[string]string{"to": to, "via": gw})
}

// withoutDefaultRoutes drops the default routes of both families, which DHCP
// supplies instead.
func withoutDefaultRoutes(routes []map[string]string) []map[string]string {
	var kept []map[string]string
	for _, r := range routes {
		if !isDefaultRoute(r, false) && !isDefaultRoute(r, true) {
			kept = append(kept, r)
		}
	}
	return kept
}

// applyConfigToEthernet applies the request fields to a netplan ethernet block.
// When DHCP is enabled, static fields (addresses, gateways, DNS) are cleared.
func applyConfigToEthernet(eth *netplanEthernet, req *ConfigureInterfaceRequest) {
	wasDHCP := eth.DHCP4 != nil && *eth.DHCP4
	if req.DHCP4 != nil {
		eth.DHCP4 = req.DHCP4
	}
	if req.DHCP6 != nil {
		eth.DHCP6 = req.DHCP6
	}

	// When switching to DHCP, clear static config to prevent conflicts
	if req.DHCP4 != nil && *req.DHCP4 {
		eth.Addresses = nil
		eth.Gateway4 = ""
		eth.Gateway6 = ""
		eth.Routes = withoutDefaultRoutes(eth.Routes)
		// Nameservers go with the static setup being left. On an interface
		// that was on DHCP already they were put there on purpose (the DNS
		// page writes them), and an MTU change is not a request to drop them.
		if !wasDHCP {
			eth.Nameservers = nil
		}
	} else {
		if req.Addresses != nil {
			eth.Addresses = req.Addresses
		}
		if req.Gateway4 != nil {
			eth.Gateway4 = ""
			eth.Routes = setDefaultRoute(eth.Routes, false, *req.Gateway4)
		}
		if req.Gateway6 != nil {
			eth.Gateway6 = ""
			eth.Routes = setDefaultRoute(eth.Routes, true, *req.Gateway6)
		}
		if req.DNS != nil {
			if eth.Nameservers == nil {
				eth.Nameservers = &netplanNameservers{}
			}
			eth.Nameservers.Addresses = req.DNS
		}
	}

	if req.MTU != nil {
		eth.MTU = req.MTU
	}
}

// applyConfigToBond applies the request fields to a netplan bond block.
// When DHCP is enabled, static fields are cleared.
func applyConfigToBond(bond *netplanBond, req *ConfigureInterfaceRequest) {
	wasDHCP := bond.DHCP4 != nil && *bond.DHCP4
	if req.DHCP4 != nil {
		bond.DHCP4 = req.DHCP4
	}
	if req.DHCP6 != nil {
		bond.DHCP6 = req.DHCP6
	}

	if req.DHCP4 != nil && *req.DHCP4 {
		bond.Addresses = nil
		bond.Gateway4 = ""
		bond.Gateway6 = ""
		bond.Routes = withoutDefaultRoutes(bond.Routes)
		// Nameservers go with the static setup being left. On an interface
		// that was on DHCP already they were put there on purpose (the DNS
		// page writes them), and an MTU change is not a request to drop them.
		if !wasDHCP {
			bond.Nameservers = nil
		}
	} else {
		if req.Addresses != nil {
			bond.Addresses = req.Addresses
		}
		if req.Gateway4 != nil {
			bond.Gateway4 = ""
			bond.Routes = setDefaultRoute(bond.Routes, false, *req.Gateway4)
		}
		if req.Gateway6 != nil {
			bond.Gateway6 = ""
			bond.Routes = setDefaultRoute(bond.Routes, true, *req.Gateway6)
		}
		if req.DNS != nil {
			if bond.Nameservers == nil {
				bond.Nameservers = &netplanNameservers{}
			}
			bond.Nameservers.Addresses = req.DNS
		}
	}

	if req.MTU != nil {
		bond.MTU = req.MTU
	}
}

// createNetplanBond adds a new bond to the netplan configuration.
func createNetplanBond(req *CreateBondRequest) error {
	files, err := findNetplanFiles()
	if err != nil {
		return fmt.Errorf("find netplan files: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("no netplan configuration files found in /etc/netplan/")
	}

	// Use the first netplan file
	targetFile := files[0]
	np, err := loadNetplanFile(targetFile)
	if err != nil {
		return fmt.Errorf("load %s: %w", targetFile, err)
	}
	if np.Network == nil {
		np.Network = &netplanNetwork{Version: 2}
	}

	// Check for duplicate
	if np.Network.Bonds != nil {
		if _, exists := np.Network.Bonds[req.Name]; exists {
			return fmt.Errorf("bond %s already exists in netplan config", req.Name)
		}
	} else {
		np.Network.Bonds = make(map[string]*netplanBond)
	}

	// Validate bond name format
	if !isValidInterfaceName(req.Name) {
		return fmt.Errorf("invalid bond name: %s", req.Name)
	}

	bond := &netplanBond{
		Interfaces: req.Slaves,
		Parameters: &netplanBondParameters{
			Mode: req.Mode,
		},
	}
	if req.Primary != "" {
		bond.Parameters.Primary = req.Primary
	}

	// Set DHCP4 true by default for new bonds
	dhcp4 := true
	bond.DHCP4 = &dhcp4

	np.Network.Bonds[req.Name] = bond

	// netplan refuses a bond whose member it has no definition of ("interface
	// 'eth1' is not defined"), and a card the installer never configured has
	// none. Each such member gets an empty one.
	for _, member := range req.Slaves {
		if netplanDefinesEthernet(files, member) {
			continue
		}
		if np.Network.Ethernets == nil {
			np.Network.Ethernets = make(map[string]*netplanEthernet)
		}
		if _, ok := np.Network.Ethernets[member]; !ok {
			np.Network.Ethernets[member] = &netplanEthernet{}
		}
	}

	return saveNetplanFile(targetFile, np)
}

// deleteNetplanBond removes a bond from netplan configuration.
func deleteNetplanBond(name string) error {
	files, err := findNetplanFiles()
	if err != nil {
		return fmt.Errorf("find netplan files: %w", err)
	}

	for _, f := range files {
		np, loadErr := loadNetplanFile(f)
		if loadErr != nil || np.Network == nil || np.Network.Bonds == nil {
			continue
		}
		if _, ok := np.Network.Bonds[name]; ok {
			delete(np.Network.Bonds, name)
			// Clean up empty maps
			if len(np.Network.Bonds) == 0 {
				np.Network.Bonds = nil
			}
			return saveNetplanFile(f, np)
		}
	}

	return fmt.Errorf("bond %s not found in any netplan configuration file", name)
}

// updateNetplanDNS sets the name servers of the link the default route leaves
// by, wherever netplan defines it. It wrote the first ethernet by name, which
// on a host with two cards could be the one that leads nowhere. Where netplan
// knows that link by another name (match:), the file's only ethernet is it.
func updateNetplanDNS(servers []string, defaultIface string) error {
	files, err := findNetplanFiles()
	if err != nil {
		return fmt.Errorf("find netplan files: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("no netplan configuration files found in /etc/netplan/")
	}

	set := func(current *netplanNameservers) *netplanNameservers {
		if current == nil {
			current = &netplanNameservers{}
		}
		current.Addresses = servers
		return current
	}
	// Bridges and VLANs are kept as they are written, not modelled.
	setExtra := func(extra map[string]interface{}) map[string]interface{} {
		if extra == nil {
			extra = map[string]interface{}{}
		}
		ns, ok := extra["nameservers"].(map[string]interface{})
		if !ok {
			ns = map[string]interface{}{}
		}
		ns["addresses"] = servers
		extra["nameservers"] = ns
		return extra
	}

	var only *netplanEthernet
	var onlyFile string
	var onlyData *netplanData
	ethernets := 0
	for _, f := range files {
		np, loadErr := loadNetplanFile(f)
		if loadErr != nil || np.Network == nil {
			continue
		}
		if eth := np.Network.Ethernets[defaultIface]; eth != nil {
			eth.Nameservers = set(eth.Nameservers)
			return saveNetplanFile(f, np)
		}
		if bond := np.Network.Bonds[defaultIface]; bond != nil {
			bond.Nameservers = set(bond.Nameservers)
			return saveNetplanFile(f, np)
		}
		if bridge := np.Network.Bridges[defaultIface]; bridge != nil {
			bridge.Extra = setExtra(bridge.Extra)
			return saveNetplanFile(f, np)
		}
		if vlan := np.Network.Vlans[defaultIface]; vlan != nil {
			vlan.Extra = setExtra(vlan.Extra)
			return saveNetplanFile(f, np)
		}
		for _, eth := range np.Network.Ethernets {
			ethernets++
			only, onlyFile, onlyData = eth, f, np
		}
	}
	if ethernets == 1 && only != nil {
		only.Nameservers = set(only.Nameservers)
		return saveNetplanFile(onlyFile, onlyData)
	}
	return fmt.Errorf("%w: netplan does not define %q, which the default route leaves by", errNotConfigurable, defaultIface)
}

// ---------- Utility functions ----------

// readSysFile reads a sysfs file and returns its trimmed content.
func readSysFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// dirExists checks if a directory exists.
func dirExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

// fileExists checks if a file exists.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// isValidInterfaceName checks that a network interface name is safe.
func isValidInterfaceName(name string) bool {
	return validInterfaceName.MatchString(name)
}

// netplanDefinesEthernet reports whether any of the files has name under
// ethernets.
func netplanDefinesEthernet(files []string, name string) bool {
	for _, f := range files {
		np, err := loadNetplanFile(f)
		if err != nil || np.Network == nil {
			continue
		}
		if _, ok := np.Network.Ethernets[name]; ok {
			return true
		}
	}
	return false
}
