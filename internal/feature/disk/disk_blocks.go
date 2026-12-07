package disk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/platform"
)

// ---------- Disk cache ----------

// diskCacheData is the per-Handler lsblk + iostat cache. Per-Handler (not a
// package global) so parallel tests and two router instances don't share state.
type diskCacheData struct {
	sync.RWMutex
	devices   []BlockDevice
	iostats   []IOStat
	updatedAt time.Time
}

const diskCacheTTL = 5 * time.Second

// invalidateDiskCache drops the cached lsblk data, so the page that refreshes
// right after a partition or filesystem change sees the change rather than
// the disk as it was up to diskCacheTTL earlier.
func (h *Handler) invalidateDiskCache() {
	h.cache.Lock()
	h.cache.updatedAt = time.Time{}
	h.cache.Unlock()
}

// diskChanged is called by a handler that changed a disk, before it answers.
// Dropping the cache is not enough: lsblk reads PTTYPE and FSTYPE from udev's
// database, which catches up with the disk a moment after parted or mkfs
// returns, and the page reloads the list at once. It showed a new partition
// table as missing and a fresh filesystem as the old one (#113).
func (h *Handler) diskChanged(ctx context.Context) {
	if h.Cmd.Exists("udevadm") {
		if out, err := h.Cmd.RunCtx(ctx, "udevadm", "settle", "--timeout=10"); err != nil {
			slog.Warn("udevadm settle failed, the disk list may lag behind the disk",
				"component", "disk", "error", err, "output", strings.TrimSpace(out))
		}
	}
	h.invalidateDiskCache()
}

// getCachedDiskData returns cached lsblk + iostat data, refreshing on miss.
// ctx is threaded into the lsblk subprocess so a client abort during a
// cache-miss request kills the work; cache hits short-circuit without
// touching ctx.
func (h *Handler) getCachedDiskData(ctx context.Context) ([]BlockDevice, []IOStat, error) {
	h.cache.RLock()
	if time.Since(h.cache.updatedAt) < diskCacheTTL {
		devices := make([]BlockDevice, len(h.cache.devices))
		copy(devices, h.cache.devices)
		iostats := make([]IOStat, len(h.cache.iostats))
		copy(iostats, h.cache.iostats)
		h.cache.RUnlock()
		return devices, iostats, nil
	}
	h.cache.RUnlock()

	// Cache miss — fetch WITHOUT holding the lock (lsblk + iostat are slow);
	// holding the write lock across them would block concurrent readers. Take
	// the write lock only to publish.
	outStr, err := h.Cmd.RunCtx(ctx, "lsblk", "-J", "-b", "-o",
		"NAME,SIZE,TYPE,FSTYPE,PTTYPE,PARTTYPE,PARTTYPENAME,UUID,LABEL,MOUNTPOINT,MODEL,SERIAL,ROTA,RO,TRAN,STATE,VENDOR")
	if err != nil {
		return nil, nil, fmt.Errorf("lsblk failed: %s", response.SanitizeOutput(strings.TrimSpace(outStr)))
	}
	devices, err := parseLsblkJSON([]byte(outStr))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse lsblk: %w", err)
	}
	markDevices(devices)

	// Fetch iostat
	iostats, err := readIOStats()
	if err != nil {
		iostats = []IOStat{} // non-fatal
	}

	h.cache.Lock()
	h.cache.devices = devices
	h.cache.iostats = iostats
	h.cache.updatedAt = time.Now()
	h.cache.Unlock()

	devCopy := make([]BlockDevice, len(devices))
	copy(devCopy, devices)
	ioCopy := make([]IOStat, len(iostats))
	copy(ioCopy, iostats)
	return devCopy, ioCopy, nil
}

// ---------- 0. Tool Status ----------

// CheckSmartmontools reports whether smartctl (smartmontools) is installed.
func (h *Handler) CheckSmartmontools(c echo.Context) error {
	installed := h.Cmd.Exists("smartctl")
	return response.OK(c, map[string]bool{"installed": installed})
}

// InstallSmartmontools installs smartmontools via apt.
func (h *Handler) InstallSmartmontools(c echo.Context) error {
	out, err := exec.AptInstall(c.Request().Context(), h.Cmd, "smartmontools")
	if errors.Is(err, exec.ErrDpkgLocked) {
		return response.Fail(c, http.StatusConflict, response.ErrAPTInstallError,
			"Another package manager operation is in progress; try again shortly")
	}
	output := strings.TrimSpace(out)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInstallError,
			fmt.Sprintf("apt install failed: %s", response.SanitizeOutput(output)))
	}
	return response.OK(c, map[string]interface{}{
		"message": "smartmontools installed successfully",
		"output":  output,
	})
}

// ---------- 1. Overview ----------

// ListDisks returns all block devices with their hierarchy.
func (h *Handler) ListDisks(c echo.Context) error {
	// Remote cluster nodes reached via ?node= may be minimal containers
	// without util-linux installed. Return an empty list rather than a 500
	// so the UI can render "no disks on this node" instead of an error.
	if !h.Cmd.Exists("lsblk") {
		return response.OK(c, []BlockDevice{})
	}
	devices, _, err := h.getCachedDiskData(c.Request().Context())
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDiskError, err.Error())
	}
	return response.OK(c, devices)
}

// parseLsblkJSON parses the JSON output from lsblk into BlockDevice structs.
func parseLsblkJSON(data []byte) ([]BlockDevice, error) {
	var raw struct {
		BlockDevices []lsblkDevice `json:"blockdevices"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("json unmarshal: %w", err)
	}

	result := make([]BlockDevice, 0, len(raw.BlockDevices))
	// Filter out loop, ram, zram and fd (floppy) devices as they are
	// virtual/irrelevant for disk management. zram is compressed memory that
	// lsblk types as a disk: it was listed as an SSD of unknown model with a
	// S.M.A.R.T. button, and offered as a disk to partition. The swap page
	// shows it from swapon, where it belongs.
	skipTypes := map[string]bool{"loop": true, "ram": true}
	skipPrefixes := []string{"loop", "ram", "zram", "fd"}
	for _, d := range raw.BlockDevices {
		// Skip virtual devices
		if skipTypes[d.Type] {
			continue
		}
		skip := false
		for _, prefix := range skipPrefixes {
			if strings.HasPrefix(d.Name, prefix) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		result = append(result, convertLsblkDevice(d))
	}
	return result, nil
}

// lsblkDevice is the raw JSON structure from lsblk -J.
type lsblkDevice struct {
	Name       string        `json:"name"`
	Size       interface{}   `json:"size"`
	Type       string        `json:"type"`
	FsType     *string       `json:"fstype"`
	PtType     *string       `json:"pttype"`
	MountPoint *string       `json:"mountpoint"`
	Model      *string       `json:"model"`
	Serial     *string       `json:"serial"`
	Rota       interface{}   `json:"rota"`
	RO         interface{}   `json:"ro"`
	Tran       *string       `json:"tran"`
	State      *string       `json:"state"`
	Vendor     *string       `json:"vendor"`
	Children   []lsblkDevice `json:"children,omitempty"`
	// The partition's type and the file system's UUID tell a boot partition.
	PartType     *string `json:"parttype"`
	PartTypeName *string `json:"parttypename"`
	UUID         *string `json:"uuid"`
	Label        *string `json:"label"`
}

// convertLsblkDevice converts a raw lsblk device to our BlockDevice type.
func convertLsblkDevice(d lsblkDevice) BlockDevice {
	bd := BlockDevice{
		Name: d.Name,
		Type: d.Type,
	}

	switch v := d.Size.(type) {
	case float64:
		bd.Size = int64(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			bd.Size = n
		}
	case string: // lsblk before util-linux 2.33 quotes every value
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			bd.Size = n
		}
	}

	if d.FsType != nil {
		bd.FsType = *d.FsType
	}
	if d.PtType != nil {
		bd.PtType = *d.PtType
	}
	if d.PartType != nil {
		bd.PartType = *d.PartType
	}
	if d.PartTypeName != nil {
		bd.PartTypeName = *d.PartTypeName
	}
	if d.UUID != nil {
		bd.UUID = *d.UUID
	}
	if d.Label != nil {
		bd.Label = *d.Label
	}
	if d.MountPoint != nil {
		bd.MountPoint = *d.MountPoint
	}
	if d.Model != nil {
		bd.Model = strings.TrimSpace(*d.Model)
	}
	if d.Serial != nil {
		bd.Serial = strings.TrimSpace(*d.Serial)
	}
	if d.Tran != nil {
		bd.Transport = *d.Tran
	}
	if d.State != nil {
		bd.State = *d.State
	}
	if d.Vendor != nil {
		bd.Vendor = strings.TrimSpace(*d.Vendor)
	}

	// Rotational: true/1 = HDD, false/0 = SSD (lsblk may return bool or number)
	switch v := d.Rota.(type) {
	case bool:
		bd.Rotational = v
	case float64:
		bd.Rotational = v == 1
	}
	// Read-only: true/1 = read-only
	switch v := d.RO.(type) {
	case bool:
		bd.ReadOnly = v
	case float64:
		bd.ReadOnly = v == 1
	}

	if len(d.Children) > 0 {
		bd.Children = make([]BlockDevice, 0, len(d.Children))
		for _, child := range d.Children {
			bd.Children = append(bd.Children, convertLsblkDevice(child))
		}
	}

	return bd
}

// markDevices labels what the page has to treat differently: boot
// partitions, whose Delete it disables, and on Proxmox VE the guests' zvols,
// RBD images and NBD exports, which lsblk lists among the host's disks — one
// card per VM disk, each with the guest's own partitions and a SMART button
// with nothing behind it.
func markDevices(devs []BlockDevice) {
	esps := proxmoxBootESPs()
	pve := platform.Get().PVE
	var mark func(d *BlockDevice, top bool)
	mark = func(d *BlockDevice, top bool) {
		d.Boot = bootKind(d.Type, d.PartType, d.FsType, d.UUID, esps) != ""
		if pve && top && (zvolNameRe.MatchString(d.Name) || rbdNameRe.MatchString(d.Name) || nbdNameRe.MatchString(d.Name)) {
			d.Owner = pveDeviceOwner(d.Name, pveStorage{})
		}
		for i := range d.Children {
			mark(&d.Children[i], false)
		}
	}
	for i := range devs {
		mark(&devs[i], true)
	}
}

// ---------- 2. S.M.A.R.T. ----------

// GetSmartInfo returns S.M.A.R.T. data for a specific disk device.
func (h *Handler) GetSmartInfo(c echo.Context) error {
	device := c.Param("device")
	if err := validateDeviceName(device); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidDevice, err.Error())
	}

	if !h.Cmd.Exists("smartctl") {
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrToolNotInstalled,
			"smartctl is not installed. Install smartmontools: apt install smartmontools")
	}

	devPath := "/dev/" + device
	// Bound smartctl explicitly: a failing or spinning-down disk can make it
	// block, and RunCtx would otherwise fall back to the 5-minute default
	// timeout, pinning a goroutine (and the device) that whole time.
	ctx, cancel := context.WithTimeout(c.Request().Context(), 45*time.Second)
	defer cancel()
	outStr, err := h.Cmd.RunCtx(ctx, "smartctl", "-j", "-a", devPath)
	if err != nil {
		// smartctl returns non-zero exit codes for various SMART statuses;
		// we still try to parse the JSON output.
		if len(outStr) == 0 {
			return response.Fail(c, http.StatusInternalServerError, response.ErrSMARTError,
				"smartctl failed: "+response.SanitizeOutput(err.Error()))
		}
	}

	info, err := parseSmartctlJSON(devPath, []byte(outStr))
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrSMARTError,
			fmt.Sprintf("failed to parse smartctl output: %v", err))
	}

	return response.OK(c, info)
}

// RunSmartTest starts a SMART self-test on a device. The test runs on the drive
// itself (smartctl -t returns immediately with an ETA); results land in the
// self-test log, readable via GetSmartInfo once it completes.
// POST /disks/:device/smart/test  body: { type: "short" | "long" }
func (h *Handler) RunSmartTest(c echo.Context) error {
	device := c.Param("device")
	if err := validateDeviceName(device); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidDevice, err.Error())
	}
	if !h.Cmd.Exists("smartctl") {
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrToolNotInstalled,
			"smartctl is not installed. Install smartmontools: apt install smartmontools")
	}

	var req struct {
		Type string `json:"type"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
	}
	if req.Type != "short" && req.Type != "long" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "type must be 'short' or 'long'")
	}

	devPath := "/dev/" + device
	ctx, cancel := context.WithTimeout(c.Request().Context(), 30*time.Second)
	defer cancel()
	// `smartctl -t` schedules the test on the device and returns at once. Its
	// exit code does not say whether the test started: bits 3-7 report the
	// disk's health and logs, so a drive with old errors in its log exits
	// non-zero after starting the test fine. What smartctl printed decides.
	// This used to call any run that printed something a success, so "can't
	// start self-test without aborting current test" reached the operator as
	// a green "started" notice holding smartctl's banner.
	outStr, err := h.Cmd.RunCtx(ctx, "smartctl", "-t", req.Type, devPath)
	msg := smartctlMessage(outStr)
	switch {
	case selfTestBusyRe.MatchString(outStr):
		return response.Fail(c, http.StatusConflict, response.ErrSMARTTestInProgress,
			"A self-test is already running on this device: "+response.SanitizeOutput(msg))
	case selfTestBegunRe.MatchString(outStr), err == nil:
		minutes := 0
		if m := selfTestWaitRe.FindStringSubmatch(outStr); m != nil {
			minutes, _ = strconv.Atoi(m[1])
		}
		return response.OK(c, map[string]interface{}{
			"message": "self-test started",
			"type":    req.Type,
			"minutes": minutes,
			"output":  response.SanitizeOutput(msg),
		})
	default:
		detail := msg
		if detail == "" {
			detail = err.Error()
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrSMARTError,
			"smartctl -t failed: "+response.SanitizeOutput(detail))
	}
}

// computeSmartStatus determines the status of a SMART attribute.
// "ok" = value well above threshold, "warn" = within 10% of threshold, "fail" = at or below threshold.
func computeSmartStatus(value, worst, threshold int) string {
	if threshold == 0 {
		return "ok"
	}
	if value <= threshold || worst <= threshold {
		return "fail"
	}
	margin := float64(value-threshold) / float64(threshold)
	if margin < 0.1 {
		return "warn"
	}
	return "ok"
}

// parseSmartctlJSON parses the JSON output from smartctl -j -a.
func parseSmartctlJSON(devPath string, data []byte) (*SmartInfo, error) {
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("json unmarshal: %w", err)
	}

	info := &SmartInfo{
		DevicePath: devPath,
		Attributes: []SmartAttr{},
	}

	// Model name
	if mn, ok := raw["model_name"].(string); ok {
		info.ModelName = mn
	}

	// Serial number
	if sn, ok := raw["serial_number"].(string); ok {
		info.SerialNumber = sn
	}

	// Firmware version
	if fv, ok := raw["firmware_version"].(string); ok {
		info.FirmwareVer = fv
	}

	// Health status
	if health, ok := raw["smart_status"].(map[string]interface{}); ok {
		if passed, ok := health["passed"].(bool); ok {
			info.Healthy = &passed
			info.SmartSupported = true
		}
	}

	// Temperature
	if temp, ok := raw["temperature"].(map[string]interface{}); ok {
		if current, ok := temp["current"].(float64); ok {
			info.Temperature = int(current)
		}
	}

	// Power on hours
	if poh, ok := raw["power_on_time"].(map[string]interface{}); ok {
		if hours, ok := poh["hours"].(float64); ok {
			info.PowerOnHours = int(hours)
		}
	}

	// ATA SMART attributes
	if ataAttrs, ok := raw["ata_smart_attributes"].(map[string]interface{}); ok {
		if table, ok := ataAttrs["table"].([]interface{}); ok {
			for _, entry := range table {
				attr, ok := entry.(map[string]interface{})
				if !ok {
					continue
				}
				sa := SmartAttr{}
				if id, ok := attr["id"].(float64); ok {
					sa.ID = int(id)
				}
				if name, ok := attr["name"].(string); ok {
					sa.Name = name
				}
				if val, ok := attr["value"].(float64); ok {
					sa.Value = int(val)
				}
				if worst, ok := attr["worst"].(float64); ok {
					sa.Worst = int(worst)
				}
				if thresh, ok := attr["thresh"].(float64); ok {
					sa.Threshold = int(thresh)
				}
				if rawVal, ok := attr["raw"].(map[string]interface{}); ok {
					if str, ok := rawVal["string"].(string); ok {
						sa.RawValue = str
					} else if val, ok := rawVal["value"].(float64); ok {
						sa.RawValue = strconv.FormatInt(int64(val), 10)
					}
				}
				// Compute status based on threshold
				sa.Status = computeSmartStatus(sa.Value, sa.Worst, sa.Threshold)
				info.Attributes = append(info.Attributes, sa)
			}
		}
	}

	// NVMe SMART attributes (different structure)
	if nvmeAttrs, ok := raw["nvme_smart_health_information_log"].(map[string]interface{}); ok {
		if temp, ok := nvmeAttrs["temperature"].(float64); ok {
			info.Temperature = int(temp)
		}
		if poh, ok := nvmeAttrs["power_on_hours"].(float64); ok {
			info.PowerOnHours = int(poh)
		}
		// Convert NVMe attributes to SmartAttr format for consistency
		nvmeFields := []struct {
			key  string
			name string
			id   int
		}{
			{"critical_warning", "Critical Warning", 1},
			{"temperature", "Temperature", 2},
			{"available_spare", "Available Spare", 3},
			{"available_spare_threshold", "Available Spare Threshold", 4},
			{"percentage_used", "Percentage Used", 5},
			{"data_units_read", "Data Units Read", 6},
			{"data_units_written", "Data Units Written", 7},
			{"host_reads", "Host Read Commands", 8},
			{"host_writes", "Host Write Commands", 9},
			{"controller_busy_time", "Controller Busy Time", 10},
			{"power_cycles", "Power Cycles", 11},
			{"power_on_hours", "Power On Hours", 12},
			{"unsafe_shutdowns", "Unsafe Shutdowns", 13},
			{"media_errors", "Media Errors", 14},
		}
		for _, f := range nvmeFields {
			if val, ok := nvmeAttrs[f.key].(float64); ok {
				info.Attributes = append(info.Attributes, SmartAttr{
					ID:       f.id,
					Name:     f.name,
					Value:    int(val),
					RawValue: strconv.FormatInt(int64(val), 10),
					Status:   "ok",
				})
			}
		}
	}

	// Self-test log (ATA). smartctl nests it as
	// ata_smart_self_test_log.standard.table[]; each entry has a type/status
	// object plus the power-on hours when it ran. NVMe uses a different shape
	// (nvme_self_test_log) which we don't surface yet.
	info.SelfTests = []SmartSelfTest{}
	if stl, ok := raw["ata_smart_self_test_log"].(map[string]interface{}); ok {
		if std, ok := stl["standard"].(map[string]interface{}); ok {
			if table, ok := std["table"].([]interface{}); ok {
				for _, entry := range table {
					e, ok := entry.(map[string]interface{})
					if !ok {
						continue
					}
					st := SmartSelfTest{}
					if tp, ok := e["type"].(map[string]interface{}); ok {
						st.Type, _ = tp["string"].(string)
					}
					if status, ok := e["status"].(map[string]interface{}); ok {
						st.Status, _ = status["string"].(string)
						st.Passed, _ = status["passed"].(bool)
					}
					if lt, ok := e["lifetime_hours"].(float64); ok {
						st.LifetimeHours = int(lt)
					}
					info.SelfTests = append(info.SelfTests, st)
				}
			}
		}
	}

	info.SelfTestRunning, info.SelfTestRemaining = selfTestProgress(raw)
	return info, nil
}

// selfTestProgress reads a self-test in progress from smartctl's JSON, which
// says it differently per transport:
//   - ATA: ata_smart_data.self_test.status carries remaining_percent while
//     one runs;
//   - NVMe: nvme_self_test_log.current_self_test_operation.value is non-zero,
//     with the completed (not remaining) percent beside it;
//   - SCSI: a self-test log entry is marked self_test_in_progress, without a
//     percent.
func selfTestProgress(raw map[string]interface{}) (running bool, remaining int) {
	if ata, ok := raw["ata_smart_data"].(map[string]interface{}); ok {
		if st, ok := ata["self_test"].(map[string]interface{}); ok {
			if status, ok := st["status"].(map[string]interface{}); ok {
				if pct, ok := status["remaining_percent"].(float64); ok {
					return true, int(pct)
				}
			}
		}
	}
	if nvme, ok := raw["nvme_self_test_log"].(map[string]interface{}); ok {
		if op, ok := nvme["current_self_test_operation"].(map[string]interface{}); ok {
			if v, ok := op["value"].(float64); ok && v != 0 {
				if done, ok := nvme["current_self_test_completion_percent"].(float64); ok {
					return true, 100 - int(done)
				}
				return true, 0
			}
		}
	}
	for key, v := range raw {
		if !strings.HasPrefix(key, "scsi_self_test_") {
			continue
		}
		if entry, ok := v.(map[string]interface{}); ok {
			if busy, _ := entry["self_test_in_progress"].(bool); busy {
				return true, 0
			}
		}
	}
	return false, 0
}

var (
	// smartctl's answer to `-t` while a test runs, on every transport: ATA and
	// SCSI add "(N% remaining)", NVMe "(N% completed)".
	selfTestBusyRe = regexp.MustCompile(`Can't start self-test without aborting current test`)
	// ATA "Testing has begun.", SCSI "Short Background Self Test has begun",
	// NVMe "Self-test has begun (NSID 0x1)".
	selfTestBegunRe = regexp.MustCompile(`(?i)\bhas begun\b`)
	selfTestWaitRe  = regexp.MustCompile(`Please wait (\d+) minutes for test to complete`)
	// The banner smartctl opens every run with, and its section headings.
	smartctlBannerRe = regexp.MustCompile(`^(smartctl \d+\.\d+|Copyright \(C\)|=== .* ===$)`)
)

// smartctlMessage is smartctl's output without its banner and headings: what
// is left is what this run had to say.
func smartctlMessage(out string) string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || smartctlBannerRe.MatchString(line) {
			continue
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
