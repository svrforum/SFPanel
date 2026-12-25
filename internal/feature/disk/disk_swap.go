package disk

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
)

// maxSwapSizeMB is the maximum allowed swap size (64 GB).
const maxSwapSizeMB = 65536

// ---------- 7. Swap ----------

// GetSwapInfo returns swap information including entries and system totals.
func (h *Handler) GetSwapInfo(c echo.Context) error {
	info := SwapInfo{
		Entries: []SwapEntry{},
	}

	// Parse swap entries from swapon --show
	swapOut, err := h.Cmd.RunCtx(c.Request().Context(), "swapon", "--show=NAME,TYPE,SIZE,USED,PRIO",
		"--bytes", "--noheadings")
	if err == nil {
		info.Entries = parseSwapEntries(swapOut)
	}

	// Read totals from /proc/meminfo
	memData, err := os.ReadFile("/proc/meminfo")
	if err == nil {
		info.Total, info.Used, info.Free = parseSwapFromMeminfo(string(memData))
	}

	// Read swappiness from /proc/sys/vm/swappiness
	swappinessData, err := os.ReadFile("/proc/sys/vm/swappiness")
	if err == nil {
		if val, err := strconv.Atoi(strings.TrimSpace(string(swappinessData))); err == nil {
			info.Swappiness = val
		}
	}

	return response.OK(c, info)
}

// parseSwapEntries parses swapon --show output into SwapEntry structs.
func parseSwapEntries(data string) []SwapEntry {
	entries := []SwapEntry{}
	scanner := bufio.NewScanner(strings.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}

		entry := SwapEntry{
			Name: fields[0],
			Type: fields[1],
		}

		if size, err := strconv.ParseInt(fields[2], 10, 64); err == nil {
			entry.Size = size
		}
		if used, err := strconv.ParseInt(fields[3], 10, 64); err == nil {
			entry.Used = used
		}
		if prio, err := strconv.Atoi(fields[4]); err == nil {
			entry.Priority = prio
		}

		entries = append(entries, entry)
	}
	return entries
}

// parseSwapFromMeminfo extracts swap total, used, and free from /proc/meminfo.
func parseSwapFromMeminfo(data string) (total, used, free int64) {
	scanner := bufio.NewScanner(strings.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "SwapTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if val, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					total = val * 1024 // /proc/meminfo reports in kB
				}
			}
		} else if strings.HasPrefix(line, "SwapFree:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if val, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					free = val * 1024
				}
			}
		}
	}
	used = total - free
	return
}

// CreateSwap creates a new swap area (file-based or partition-based).
func (h *Handler) CreateSwap(c echo.Context) error {
	var req CreateSwapRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if req.Device != "" {
		return h.createDeviceSwap(c, req)
	}

	if req.Path != "" {
		// File-based swap
		if err := validateDiskPath(req.Path); err != nil {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
		}
		if strings.HasPrefix(req.Path, "/dev/") {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, "File-based swap cannot use /dev/ paths")
		}
		if req.SizeMB <= 0 {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidSize,
				"Size in MB is required for file-based swap")
		}
		if req.SizeMB > maxSwapSizeMB {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidSize,
				fmt.Sprintf("Swap size %d MB exceeds maximum allowed (%d MB)", req.SizeMB, maxSwapSizeMB))
		}

		// Check available disk space on the target filesystem.
		targetDir := filepath.Dir(req.Path)
		var stat syscall.Statfs_t
		var fsMagic int64
		if err := statfs(targetDir, &stat); err != nil {
			slog.Warn("failed to check disk space for swap creation", "path", targetDir, "error", err)
		} else {
			fsMagic = int64(stat.Type)
			// Reject tmpfs / ramfs targets. `mkswap` on an in-memory
			// filesystem "works" but backs the swap with RAM, which
			// defeats the point and vanishes on reboot.
			const tmpfsMagic = 0x01021994
			const ramfsMagic = 0x858458f6
			if fsMagic == tmpfsMagic || fsMagic == ramfsMagic {
				return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath,
					fmt.Sprintf("Refusing to create swap on an in-memory filesystem (%s)", targetDir))
			}
			// OpenZFS has no swap file support: dd and mkswap succeed,
			// swapon fails with "Invalid argument". A Proxmox VE install on
			// ZFS has no swap at all, so this is the first thing tried there.
			if fsMagic == zfsMagic {
				return response.FailWith(c, http.StatusBadRequest, response.ErrSwapUnsupportedFS,
					fmt.Sprintf("A swap file cannot live on ZFS (%s)", targetDir),
					map[string]string{"fs": "ZFS"})
			}
			availableBytes := int64(stat.Bavail) * int64(stat.Bsize)
			requiredBytes := req.SizeMB * 1024 * 1024
			if requiredBytes > availableBytes {
				availableMB := availableBytes / (1024 * 1024)
				return response.Fail(c, http.StatusBadRequest, response.ErrInvalidSize,
					fmt.Sprintf("Insufficient disk space: need %d MB but only %d MB available on %s",
						req.SizeMB, availableMB, targetDir))
			}
		}

		sizeMB := strconv.FormatInt(req.SizeMB, 10)

		// Refuse to dd-zero an existing file at req.Path — a typo'd path
		// would silently overwrite a regular file with zeros, then mkswap
		// it. The operator has no way to recover the original content.
		// If the operator genuinely wants to recreate an existing swap
		// file, they can DeleteSwap first.
		if info, err := os.Stat(req.Path); err == nil {
			if info.Mode().IsRegular() {
				return response.Fail(c, http.StatusConflict, response.ErrInvalidPath,
					fmt.Sprintf("Refusing to overwrite existing file at %s — delete it in the file manager first if you really want to recreate the swap", req.Path))
			}
			return response.Fail(c, http.StatusConflict, response.ErrInvalidPath,
				fmt.Sprintf("Path %s exists and is not a regular file", req.Path))
		}

		// From here the file is this request's own, and any failure removes
		// it, for the reason the dd case below gives. Only dd's did: a swapon
		// that failed left up to 64 GB of zeros behind the same refusal.
		removePartial := func() {
			if rmErr := os.Remove(req.Path); rmErr != nil && !os.IsNotExist(rmErr) {
				slog.Warn("could not remove partial swap file",
					"component", "disk", "path", req.Path, "error", rmErr)
			}
		}

		// btrfs: a swap file must not be copy-on-write, and the attribute
		// only takes on an empty file. dd's file was CoW, and swapon refused
		// it with "Invalid argument".
		if fsMagic == btrfsMagic {
			f, err := os.OpenFile(req.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
					fmt.Sprintf("cannot create %s: %v", req.Path, err))
			}
			_ = f.Close()
			if out, err := h.Cmd.RunCtx(c.Request().Context(), "chattr", "+C", req.Path); err != nil {
				removePartial()
				return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
					fmt.Sprintf("chattr +C failed: %s", response.SanitizeOutput(strings.TrimSpace(out))))
			}
		}

		// Create the swap file with dd. Bound to a 5-minute deadline so
		// pathologically slow disks still complete, but the subprocess
		// dies if the client disconnects.
		ddCtx, ddCancel := context.WithTimeout(c.Request().Context(), 5*time.Minute)
		ddOut, err := h.Cmd.RunCtx(ddCtx, "dd", "if=/dev/zero", "of="+req.Path,
			"bs=1M", "count="+sizeMB)
		ddCancel()
		if err != nil {
			// Remove what dd managed to write. Without this a cancelled
			// request — and the browser gives up long before dd's own
			// deadline — left a partial file that the guard above then
			// refused to overwrite, so the operator could neither create the
			// swap nor get past the refusal from inside the panel.
			removePartial()
			return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
				fmt.Sprintf("dd failed: %s", response.SanitizeOutput(strings.TrimSpace(ddOut))))
		}

		// Set permissions
		if err := os.Chmod(req.Path, 0600); err != nil {
			removePartial()
			return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
				fmt.Sprintf("chmod failed: %v", err))
		}

		// Create swap signature
		mkswapOut, err := h.Cmd.RunCtx(c.Request().Context(), "mkswap", req.Path)
		if err != nil {
			removePartial()
			return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
				fmt.Sprintf("mkswap failed: %s", response.SanitizeOutput(strings.TrimSpace(mkswapOut))))
		}

		// Enable the swap
		swaponOut, err := h.Cmd.RunCtx(c.Request().Context(), "swapon", req.Path)
		if err != nil {
			removePartial()
			return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
				fmt.Sprintf("swapon failed: %s", response.SanitizeOutput(strings.TrimSpace(swaponOut))))
		}

		return h.swapCreated(c, req.Path, fmt.Sprintf("swap file created and enabled at %s (%d MB)", req.Path, req.SizeMB))
	}

	return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields,
		"Either device or path must be specified")
}

// File system magic numbers (statfs f_type) the swap file path treats apart.
const (
	zfsMagic   = 0x2fc12fc1
	btrfsMagic = 0x9123683e
)

// statfs is syscall.Statfs; a variable so tests can stand in a file system.
var statfs = syscall.Statfs

// createDeviceSwap writes swap onto a whole device and switches it on.
//
// It used to run mkswap and swapon on whatever name it was given, with none
// of the checks format has: an unmounted data partition, a guest's zvol or a
// disk passed through to a VM was rewritten as swap and the host started
// paging over it, and on a disk with a partition table mkswap only warned
// before writing over the partition entries. It also refused /dev/sdb2, the
// form its own dialog suggested.
func (h *Handler) createDeviceSwap(c echo.Context, req CreateSwapRequest) error {
	ctx := c.Request().Context()
	devPath, err := normalizeDevicePath(req.Device)
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidDevice, err.Error())
	}
	if err := verifyBlockDevice(devPath); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidDevice, err.Error())
	}
	name := strings.TrimPrefix(devPath, "/dev/")
	if mp, err := findDeviceMountpoint(devPath); err == nil && mp != "" && isProtectedMountpoint(mp) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidDevice,
			"device is mounted at a protected system path")
	}
	busy, err := deviceInUse(devPath)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDiskError,
			fmt.Sprintf("cannot tell whether %s is in use: %v", devPath, err))
	}
	if busy {
		return response.Fail(c, http.StatusConflict, response.ErrDeviceInUse,
			fmt.Sprintf("%s is in use (mounted, LVM, RAID, ZFS or swap) — release it first", devPath))
	}
	if r := checkGuestVolume(name, true); r != nil {
		return r.send(c)
	}
	if r := h.checkBootPartition(ctx, devPath); r != nil {
		return r.send(c)
	}
	for _, tool := range []string{"blkid", "mkswap", "swapon"} {
		if !h.Cmd.Exists(tool) {
			return response.Fail(c, http.StatusServiceUnavailable, response.ErrToolNotInstalled,
				fmt.Sprintf("%s is not installed", tool))
		}
	}

	// What is already on the device is lost to the swap signature. Only an
	// empty device goes ahead unless the operator said to overwrite it.
	if !req.Force {
		found, err := h.deviceSignature(ctx, devPath)
		if err != nil {
			return response.Fail(c, http.StatusInternalServerError, response.ErrDiskError,
				fmt.Sprintf("cannot read %s: %v", devPath, err))
		}
		if found != "" {
			return response.FailWith(c, http.StatusConflict, response.ErrDiskNotEmpty,
				fmt.Sprintf("%s already holds %s; creating swap there loses it", devPath, found),
				map[string]string{"device": name, "signature": found})
		}
	}

	mkswapOut, err := h.Cmd.RunCtx(ctx, "mkswap", devPath)
	h.diskChanged(ctx)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
			fmt.Sprintf("mkswap failed: %s", response.SanitizeOutput(strings.TrimSpace(mkswapOut))))
	}
	swaponOut, err := h.Cmd.RunCtx(ctx, "swapon", devPath)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
			fmt.Sprintf("swapon failed: %s", response.SanitizeOutput(strings.TrimSpace(swaponOut))))
	}

	return h.swapCreated(c, h.fstabSource(ctx, devPath), fmt.Sprintf("swap enabled on %s", name))
}

// swapCreated answers for a swap area that is on, and writes it to fstab as
// the Mount dialog does a disk: without that the file still took its room
// after a reboot and was used for nothing. The swap is on either way, so a
// line that was refused is said and is no failure.
func (h *Handler) swapCreated(c echo.Context, spec, message string) error {
	if err := persistSwap(spec); err != nil {
		slog.Warn("swap is on, but was not written to fstab", "component", "disk", "spec", spec, "error", err)
		return response.OK(c, map[string]any{"message": response.SanitizeOutput(err.Error()), "persisted": false})
	}
	return response.OK(c, map[string]any{"message": message, "persisted": true})
}

func swapEntry(lines []fstabLine, specs ...string) int {
	return slices.IndexFunc(lines, func(l fstabLine) bool {
		return l.isEntry && l.fstype == "swap" && slices.Contains(specs, fstabUnescape(l.spec))
	})
}

func persistSwap(spec string) error {
	fstabMu.Lock()
	defer fstabMu.Unlock()
	content, err := os.ReadFile(fstabPath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read fstab: %w", err)
	}
	lines := parseFstab(string(content))
	if swapEntry(lines, spec) >= 0 {
		return nil
	}
	if n := len(lines); n > 0 && strings.TrimSpace(lines[n-1].raw) == "" {
		lines = lines[:n-1]
	}
	// nofail: a swap that is gone must not hold up a boot.
	entry := fstabLine{raw: buildEntryLine(spec, "none", "swap", "sw,nofail"), isEntry: true, spec: fstabEscape(spec), target: "none", fstype: "swap", options: "sw,nofail", dump: "0", pass: "0", managed: true}
	return writeFstab(append(lines, fstabLine{raw: netShareMarker}, entry, fstabLine{raw: ""}))
}

// forgetSwap takes the panel's own fstab line for a swap area out. kept says
// that a line somebody else wrote stays, and turns the swap on at the next boot.
func forgetSwap(specs ...string) (kept bool, err error) {
	fstabMu.Lock()
	defer fstabMu.Unlock()
	content, err := os.ReadFile(fstabPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read fstab: %w", err)
	}
	lines := parseFstab(string(content))
	i := swapEntry(lines, specs...)
	if i < 0 {
		return false, nil
	}
	if !lines[i].managed {
		return true, nil
	}
	start := i
	if i > 0 && strings.HasPrefix(strings.TrimSpace(lines[i-1].raw), netShareMarker) {
		start = i - 1
	}
	return false, writeFstab(append(lines[:start], lines[i+1:]...))
}

// deviceSignature names what blkid finds written on devPath — a file system,
// a partition table, an LVM or RAID member — or "" for nothing. blkid -p
// reads the device itself, not its cache. On a partition it also reports the
// partition's own table entry (PART_ENTRY_*), which is not content.
func (h *Handler) deviceSignature(ctx context.Context, devPath string) (string, error) {
	out, err := h.Cmd.RunCtx(ctx, "blkid", "-p", "-o", "export", devPath)
	var exitErr *osexec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr) && exitErr.ExitCode() == 2:
		return "", nil // nothing found
	case errors.As(err, &exitErr) && exitErr.ExitCode() == 8:
		return "more than one signature", nil // blkid: ambivalent result
	default:
		return "", fmt.Errorf("%s", response.SanitizeOutput(strings.TrimSpace(out)))
	}
	for _, line := range strings.Split(out, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "TYPE":
			return value, nil
		case "PTTYPE":
			return value + " partition table", nil
		}
	}
	return "", nil
}

// RemoveSwap disables a swap area.
func (h *Handler) RemoveSwap(c echo.Context) error {
	var req RemoveSwapRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if err := validateDiskPath(req.Path); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	// swapoff first, and tolerate its failure when the target is a plain file
	// that was never activated.
	//
	// A swap file that dd only half wrote — the ordinary result of a request
	// the browser gave up on — has never been mkswap'd or swapon'd, so
	// swapoff answers "Invalid argument". Returning 500 there left the
	// operator with a file the panel refused to overwrite and refused to
	// remove: the only way out was a terminal. Nothing about swapoff failing
	// on an inactive path means the removal should not proceed.
	active := swapDeviceIsActive(req.Path)
	out, err := h.Cmd.RunCtx(c.Request().Context(), "swapoff", req.Path)
	if err != nil && active {
		return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
			fmt.Sprintf("swapoff failed: %s", response.SanitizeOutput(strings.TrimSpace(out))))
	}

	// This route switches swap off; it does not delete anything.
	//
	// Removing the file here was tried and reverted: validateDiskPath accepts
	// any ordinary-looking path, so "stop using this swap" would have become
	// "delete this file" for /etc/passwd as readily as for /swapfile — with
	// no confirmation and none of the file manager's trash behind it. Deleting
	// files is that module's job, and it has the undo.
	specs := []string{req.Path}
	if strings.HasPrefix(req.Path, "/dev/") {
		specs = append(specs, h.fstabSource(c.Request().Context(), req.Path))
	}
	kept, err := forgetSwap(specs...)
	if err != nil {
		slog.Warn("swap is off, but its fstab line stays", "component", "disk", "path", req.Path, "error", err)
		kept = true
	}
	return response.OK(c, map[string]any{
		"message": fmt.Sprintf("swap disabled on %s", req.Path),
		// It comes back with the next boot: fstab still names it.
		"kept": kept,
	})
}

// swapDeviceIsActive reports whether the kernel currently has this path
// switched on, read from /proc/swaps via the same parser GetSwapInfo uses.
//
// It decides whether a swapoff failure is worth surfacing: on an active swap
// it means something went wrong, on an inactive file it means there was
// nothing to switch off.
func swapDeviceIsActive(path string) bool {
	data, err := os.ReadFile("/proc/swaps")
	if err != nil {
		// Unknown. Treat as active so a real swapoff failure is still
		// reported rather than silently swallowed.
		return true
	}
	for _, s := range parseSwapEntries(string(data)) {
		if s.Name == path {
			return true
		}
	}
	return false
}

// SetSwappiness sets the vm.swappiness kernel parameter.
func (h *Handler) SetSwappiness(c echo.Context) error {
	var req SetSwappinessRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if req.Value < 0 || req.Value > 200 {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue,
			"Swappiness value must be between 0 and 200")
	}

	valStr := fmt.Sprintf("vm.swappiness=%d", req.Value)
	out, err := h.Cmd.RunCtx(c.Request().Context(), "sysctl", "-w", valStr)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrSwapError,
			fmt.Sprintf("sysctl failed: %s", response.SanitizeOutput(strings.TrimSpace(out))))
	}

	return response.OK(c, map[string]string{
		"message": fmt.Sprintf("swappiness set to %d", req.Value),
	})
}

// CheckSwapResize returns constraints for resizing a swap file
// (available disk space, RAM, current swap usage).
func (h *Handler) CheckSwapResize(c echo.Context) error {
	path := c.QueryParam("path")
	if path == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingPath, "path query param required")
	}
	if err := validateDiskPath(path); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	info, err := os.Stat(path)
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrFileNotFound, err.Error())
	}
	currentSizeMB := info.Size() / 1024 / 1024

	// Available disk space on the partition containing the swap file
	dir := filepath.Dir(path)
	dfOut, err := h.Cmd.RunCtx(c.Request().Context(), "df", "-B1", "--output=avail", dir)
	var diskFreeMB int64
	if err == nil {
		lines := strings.Split(strings.TrimSpace(dfOut), "\n")
		if len(lines) >= 2 {
			avail, _ := strconv.ParseInt(strings.TrimSpace(lines[1]), 10, 64)
			diskFreeMB = avail / 1024 / 1024
		}
	}

	// Swap usage for this specific file
	var swapUsedMB int64
	swapData, _ := os.ReadFile("/proc/swaps")
	for _, line := range strings.Split(string(swapData), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 && fields[0] == path {
			used, _ := strconv.ParseInt(fields[3], 10, 64) // in KB
			swapUsedMB = used / 1024
			break
		}
	}

	// Available RAM
	var ramFreeMB int64
	memData, _ := os.ReadFile("/proc/meminfo")
	for _, line := range strings.Split(string(memData), "\n") {
		if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kB, _ := strconv.ParseInt(fields[1], 10, 64)
				ramFreeMB = kB / 1024
			}
			break
		}
	}

	// Max size = current size + disk free (swap file space will be reclaimed)
	maxSizeMB := currentSizeMB + diskFreeMB
	// swapoff safety: need enough RAM to hold swap used data
	swapoffSafe := ramFreeMB > swapUsedMB

	return response.OK(c, map[string]interface{}{
		"current_size_mb": currentSizeMB,
		"disk_free_mb":    diskFreeMB,
		"max_size_mb":     maxSizeMB,
		"swap_used_mb":    swapUsedMB,
		"ram_free_mb":     ramFreeMB,
		"swapoff_safe":    swapoffSafe,
	})
}

// ResizeSwap resizes a file-based swap area (swapoff -> dd resize -> mkswap -> swapon).
// Returns step-by-step results.
func (h *Handler) ResizeSwap(c echo.Context) error {
	var req ResizeSwapRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if err := validateDiskPath(req.Path); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}
	if strings.HasPrefix(req.Path, "/dev/") {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, "File-based swap cannot use /dev/ paths")
	}
	if req.NewSizeMB <= 0 {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidSize,
			"New size in MB must be positive")
	}

	// Verify it's a regular file (not a partition)
	info, err := os.Stat(req.Path)
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrFileNotFound,
			fmt.Sprintf("swap file not found: %v", err))
	}
	if !info.Mode().IsRegular() {
		return response.Fail(c, http.StatusBadRequest, response.ErrNotAFile,
			"Resize is only supported for file-based swap, not partitions")
	}

	type stepResult struct {
		Name   string `json:"name"`
		Status string `json:"status"` // "success" or "failed"
		Output string `json:"output"`
	}
	steps := []stepResult{}

	// Step 1: swapoff
	swapoffOut, err := h.Cmd.RunCtx(c.Request().Context(), "swapoff", req.Path)
	if err != nil {
		steps = append(steps, stepResult{"swapoff", "failed", response.SanitizeOutput(strings.TrimSpace(swapoffOut))})
		return response.OK(c, map[string]interface{}{"success": false, "steps": steps})
	}
	steps = append(steps, stepResult{"swapoff", "success", response.SanitizeOutput(strings.TrimSpace(swapoffOut))})

	// Step 2: dd (create file with new size). Bound to 5 minutes so a stuck
	// disk surfaces as a step failure instead of pinning the request thread.
	sizeMB := strconv.FormatInt(req.NewSizeMB, 10)
	ddCtx, ddCancel := context.WithTimeout(c.Request().Context(), 5*time.Minute)
	ddOut, err := h.Cmd.RunCtx(ddCtx, "dd", "if=/dev/zero", "of="+req.Path,
		"bs=1M", "count="+sizeMB)
	ddCancel()
	if err != nil {
		steps = append(steps, stepResult{"dd", "failed", response.SanitizeOutput(strings.TrimSpace(ddOut))})
		// The swap file is now in an inconsistent state after a partial dd write.
		// Do NOT attempt mkswap+swapon on a corrupted file as it could cause data issues.
		steps = append(steps, stepResult{"rollback", "skipped",
			"swap file is in an inconsistent state; please manually recreate the swap file"})
		return response.OK(c, map[string]interface{}{"success": false, "steps": steps})
	}
	steps = append(steps, stepResult{"dd", "success", response.SanitizeOutput(strings.TrimSpace(ddOut))})

	// Step 3: chmod
	if err := os.Chmod(req.Path, 0600); err != nil {
		steps = append(steps, stepResult{"chmod", "failed", err.Error()})
		return response.OK(c, map[string]interface{}{"success": false, "steps": steps})
	}
	steps = append(steps, stepResult{"chmod", "success", "permissions set to 0600"})

	// Step 4: mkswap
	mkswapOut, err := h.Cmd.RunCtx(c.Request().Context(), "mkswap", req.Path)
	if err != nil {
		steps = append(steps, stepResult{"mkswap", "failed", response.SanitizeOutput(strings.TrimSpace(mkswapOut))})
		return response.OK(c, map[string]interface{}{"success": false, "steps": steps})
	}
	steps = append(steps, stepResult{"mkswap", "success", response.SanitizeOutput(strings.TrimSpace(mkswapOut))})

	// Step 5: swapon
	swaponOut, err := h.Cmd.RunCtx(c.Request().Context(), "swapon", req.Path)
	if err != nil {
		steps = append(steps, stepResult{"swapon", "failed", response.SanitizeOutput(strings.TrimSpace(swaponOut))})
		return response.OK(c, map[string]interface{}{"success": false, "steps": steps})
	}
	steps = append(steps, stepResult{"swapon", "success", response.SanitizeOutput(strings.TrimSpace(swaponOut))})

	return response.OK(c, map[string]interface{}{
		"success": true,
		"steps":   steps,
		"message": fmt.Sprintf("swap file resized to %d MB at %s", req.NewSizeMB, req.Path),
	})
}

// ---------- 8. I/O Stats ----------

// GetIOStats returns I/O statistics for all block devices from /proc/diskstats.
func (h *Handler) GetIOStats(c echo.Context) error {
	_, iostats, err := h.getCachedDiskData(c.Request().Context())
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrIOError, err.Error())
	}
	return response.OK(c, iostats)
}

// readIOStats reads and parses /proc/diskstats.
func readIOStats() ([]IOStat, error) {
	data, err := os.ReadFile("/proc/diskstats")
	if err != nil {
		return nil, fmt.Errorf("failed to read /proc/diskstats: %w", err)
	}
	return parseDiskStats(string(data))
}

// parseDiskStats parses /proc/diskstats into IOStat structs.
// Format: https://www.kernel.org/doc/Documentation/ABI/testing/procfs-diskstats
// Fields (0-indexed after major/minor/name):
//
//	0:  reads completed
//	1:  reads merged
//	2:  sectors read
//	3:  time reading (ms)
//	4:  writes completed
//	5:  writes merged
//	6:  sectors written
//	7:  time writing (ms)
//	8:  I/Os currently in progress
//	9:  time doing I/Os (ms)
//	10: weighted time doing I/Os (ms)
func parseDiskStats(data string) ([]IOStat, error) {
	stats := []IOStat{}
	scanner := bufio.NewScanner(strings.NewReader(data))

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		fields := strings.Fields(line)
		// Minimum fields: major(0) minor(1) name(2) + 11 stat fields = 14
		if len(fields) < 14 {
			continue
		}

		device := fields[2]

		// Skip loop and ram devices for cleaner output
		if strings.HasPrefix(device, "loop") || strings.HasPrefix(device, "ram") {
			continue
		}

		stat := IOStat{
			Device: device,
		}

		// fields[3] = reads completed
		if val, err := strconv.ParseUint(fields[3], 10, 64); err == nil {
			stat.ReadOps = val
		}
		// fields[5] = sectors read (each sector = 512 bytes)
		if val, err := strconv.ParseUint(fields[5], 10, 64); err == nil {
			stat.ReadBytes = val * 512
		}
		// fields[7] = writes completed
		if val, err := strconv.ParseUint(fields[7], 10, 64); err == nil {
			stat.WriteOps = val
		}
		// fields[9] = sectors written
		if val, err := strconv.ParseUint(fields[9], 10, 64); err == nil {
			stat.WriteBytes = val * 512
		}
		// fields[12] = time doing I/Os (ms)
		if val, err := strconv.ParseUint(fields[12], 10, 64); err == nil {
			stat.IOTime = val
		}

		stats = append(stats, stat)
	}

	return stats, nil
}

// ---------- 9. Disk Usage ----------

// GetDiskUsage returns disk usage for a given path with configurable depth.
func (h *Handler) GetDiskUsage(c echo.Context) error {
	var req DiskUsageRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	// Nothing is changed here, and an absolute path cannot be read as a flag, so
	// a folder is taken by any name it has: one with a space or in Korean too.
	path := filepath.Clean(req.Path)
	if !filepath.IsAbs(path) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, "path must be absolute")
	}

	// Ensure path exists
	info, err := os.Stat(path)
	if err != nil {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound,
			fmt.Sprintf("path does not exist: %s", path))
	}
	if !info.IsDir() {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath,
			fmt.Sprintf("path is not a directory: %s", path))
	}

	// Default depth
	depth := req.Depth
	if depth <= 0 {
		depth = 1
	}
	if depth > 10 {
		depth = 10 // Limit depth to prevent excessive output
	}

	depthStr := strconv.Itoa(depth)
	// -x stays on one filesystem so pointing the explorer at / doesn't descend
	// into mounted volumes, /proc-adjacent trees, or network mounts. -B1 counts
	// what the files take on the disk: -b counted their length, and a disk image
	// of 100 GB with 5 GB in it was the largest thing on the disk. -0 because a
	// name may hold a line break. The shell drops du's complaints about folders
	// that went away meanwhile: the runner returns both streams as one, and one
	// can land in the middle of an entry.
	out, err := h.Cmd.RunCtx(c.Request().Context(), "sh", "-c",
		`exec du -B1 -x -0 --max-depth="$1" -- "$2" 2>/dev/null`, "du", depthStr, path)
	if err != nil {
		// du may return non-zero on permission errors but still produce useful output
		if len(out) == 0 {
			return response.Fail(c, http.StatusInternalServerError, response.ErrUsageError,
				fmt.Sprintf("du failed: %v", err))
		}
	}

	entries := parseDuOutput(out, path)
	return response.OK(c, entries)
}

// parseDuOutput parses du -0 --max-depth output into a tree structure.
func parseDuOutput(data string, rootPath string) []DiskUsageEntry {
	// Parse all entries first
	type rawEntry struct {
		size int64
		path string
	}
	allEntries := make([]rawEntry, 0)

	for _, line := range strings.Split(data, "\x00") {
		// Format: "12345\t/path/to/dir"
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}

		size, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			continue
		}

		allEntries = append(allEntries, rawEntry{size: size, path: parts[1]})
	}

	// Sort by path for consistent output
	sort.Slice(allEntries, func(i, j int) bool {
		return allEntries[i].path < allEntries[j].path
	})

	// Each folder with the folders directly in it, down to the last level: a
	// child is copied into its parent, so its own children have to be in it.
	inside := make(map[string][]rawEntry)
	for _, e := range allEntries {
		if e.path != rootPath {
			dir := filepath.Dir(e.path)
			inside[dir] = append(inside[dir], e)
		}
	}
	var build func(e rawEntry) DiskUsageEntry
	build = func(e rawEntry) DiskUsageEntry {
		entry := DiskUsageEntry{Path: e.path, Size: e.size, Children: []DiskUsageEntry{}}
		for _, child := range inside[e.path] {
			entry.Children = append(entry.Children, build(child))
		}
		return entry
	}

	// The folder asked for with what is in it, or everything found in a flat
	// list when it is not among the entries.
	for _, e := range allEntries {
		if e.path == rootPath {
			return []DiskUsageEntry{build(e)}
		}
	}
	result := make([]DiskUsageEntry, 0, len(allEntries))
	for _, e := range allEntries {
		result = append(result, DiskUsageEntry{Path: e.path, Size: e.size, Children: []DiskUsageEntry{}})
	}
	return result
}
