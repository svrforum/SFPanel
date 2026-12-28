package disk

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// Handler exposes REST handlers for host disk management
// (block devices, SMART, partitions, filesystems, LVM, RAID, swap, I/O stats).
type Handler struct {
	Cmd exec.Commander
	// cache holds the per-Handler lsblk + iostat snapshot (see diskCacheData).
	cache diskCacheData
}

// ---------- Types ----------

// BlockDevice represents a block device from lsblk output.
type BlockDevice struct {
	Name       string        `json:"name"`
	Size       int64         `json:"size"`
	Type       string        `json:"type"` // disk, part, lvm, raid, loop
	FsType     string        `json:"fstype"`
	PtType     string        `json:"pttype"` // gpt, dos; empty when the disk has no partition table
	MountPoint string        `json:"mountpoint"`
	Model      string        `json:"model"`
	Serial     string        `json:"serial"`
	Rotational bool          `json:"rotational"` // true=HDD, false=SSD
	ReadOnly   bool          `json:"readonly"`
	Transport  string        `json:"transport"` // sata, nvme, usb, etc
	State      string        `json:"state"`
	Vendor     string        `json:"vendor"`
	Children   []BlockDevice `json:"children,omitempty"`
	// PartType is the partition's type: a GPT type GUID, or 0x83-style for
	// an MBR table. PartTypeName is lsblk's name for it ("EFI System").
	PartType     string `json:"parttype,omitempty"`
	PartTypeName string `json:"parttypename,omitempty"`
	UUID         string `json:"uuid,omitempty"`
	// Label is the file system's label ("backup"), which tells one unmounted
	// disk from another where the operator confirms writing over it.
	Label string `json:"label,omitempty"`
	// Boot marks a partition that holds a boot loader (EFI System, BIOS
	// boot, or on Proxmox VE an ESP proxmox-boot-tool keeps in sync); the
	// handlers refuse to delete or format one.
	Boot bool `json:"boot,omitempty"`
	// Owner is set on Proxmox VE for a guest's volume among the disks — a
	// zvol, RBD image or NBD export — and names its guest ("VMID 100") or
	// what it is ("zvol rpool/swap").
	Owner string `json:"owner,omitempty"`
}

// SmartInfo holds S.M.A.R.T. data for a disk device.
type SmartInfo struct {
	DevicePath     string          `json:"device_path"`
	ModelName      string          `json:"model_name"`
	SerialNumber   string          `json:"serial_number"`
	FirmwareVer    string          `json:"firmware_version"`
	Healthy        *bool           `json:"healthy"` // nil = unknown (SMART not supported)
	SmartSupported bool            `json:"smart_supported"`
	Temperature    int             `json:"temperature"`
	PowerOnHours   int             `json:"power_on_hours"`
	Attributes     []SmartAttr     `json:"attributes"`
	SelfTests      []SmartSelfTest `json:"self_tests"`
	// SelfTestRunning is a self-test in progress on the device; no other can
	// start until it ends. SelfTestRemaining is its remaining percent where
	// the device reports one (ATA and NVMe do; SCSI only says it runs).
	SelfTestRunning   bool `json:"self_test_running"`
	SelfTestRemaining int  `json:"self_test_remaining,omitempty"`
}

// SmartSelfTest is one entry from the device's self-test log, so the UI can
// show prior short/long test outcomes (and the most recent result after a
// test the operator just triggered).
type SmartSelfTest struct {
	Type          string `json:"type"`   // e.g. "Short offline", "Extended offline"
	Status        string `json:"status"` // e.g. "Completed without error"
	Passed        bool   `json:"passed"`
	LifetimeHours int    `json:"lifetime_hours"` // power-on hours when the test ran
}

// SmartAttr represents a single S.M.A.R.T. attribute.
type SmartAttr struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Value     int    `json:"value"`
	Worst     int    `json:"worst"`
	Threshold int    `json:"threshold"`
	RawValue  string `json:"raw_value"`
	Status    string `json:"status"` // "ok", "warn", "fail"
}

// Filesystem represents a mounted filesystem from df output.
type Filesystem struct {
	Source     string  `json:"source"`
	FsType     string  `json:"fstype"`
	Size       int64   `json:"size"`
	Used       int64   `json:"used"`
	Available  int64   `json:"available"`
	UsePercent float64 `json:"use_percent"`
	MountPoint string  `json:"mount_point"`
	// Unresponsive marks a network mount whose server did not answer in
	// time. The entry is still listed — a share that has gone quiet is the
	// thing an operator most needs to see — but its numbers are unknown, so
	// they are zero rather than stale.
	Unresponsive bool `json:"unresponsive,omitempty"`
	// Protected marks one the panel will not unmount (isProtectedMountpoint).
	Protected bool `json:"protected,omitempty"`
}

// ExpandStep describes one step in the filesystem expansion chain.
type ExpandStep struct {
	Command     string `json:"command"`     // e.g. "growpart", "pvresize", "lvextend", "resize2fs"
	Description string `json:"description"` // human-readable
	Device      string `json:"device"`      // target device for this step
}

// ExpandCandidate describes a filesystem that can be expanded, along with the
// chain of commands that will be executed.
type ExpandCandidate struct {
	Source      string       `json:"source"` // e.g. /dev/mapper/ubuntu--vg-ubuntu--lv
	FsType      string       `json:"fstype"`
	MountPoint  string       `json:"mount_point"`
	CurrentSize int64        `json:"current_size"`
	FreeSpace   int64        `json:"free_space"` // available space that can be reclaimed
	IsLVM       bool         `json:"is_lvm"`
	Steps       []ExpandStep `json:"steps"`
}

// PhysicalVolume represents an LVM physical volume.
type PhysicalVolume struct {
	Name   string `json:"name"`
	VGName string `json:"vg_name"`
	Size   string `json:"size"`
	Free   string `json:"free"`
	Attr   string `json:"attr"`
}

// VolumeGroup represents an LVM volume group.
type VolumeGroup struct {
	Name    string `json:"name"`
	Size    string `json:"size"`
	Free    string `json:"free"`
	PVCount int    `json:"pv_count"`
	LVCount int    `json:"lv_count"`
	Attr    string `json:"attr"`
}

// LogicalVolume represents an LVM logical volume.
type LogicalVolume struct {
	Name        string `json:"name"`
	VGName      string `json:"vg_name"`
	Size        string `json:"size"`
	Attr        string `json:"attr"`
	Path        string `json:"path"`
	PoolLV      string `json:"pool_lv"`
	DataPercent string `json:"data_percent"`
	// MetadataPercent is how full a thin pool's metadata is: a pool stops
	// when either runs out.
	MetadataPercent string `json:"metadata_percent"`
	// Owner is set on Proxmox VE for a guest's volume ("VMID 100") and for a
	// volume or thin pool a storage keeps ("storage local-lvm").
	Owner string `json:"owner,omitempty"`
}

// RAIDArray represents an mdadm RAID array.
type RAIDArray struct {
	Name    string     `json:"name"`
	Level   string     `json:"level"`
	State   string     `json:"state"`
	Size    int64      `json:"size"`
	Devices []RAIDDisk `json:"devices"`
	Active  int        `json:"active"`
	Total   int        `json:"total"`
	Failed  int        `json:"failed"`
	Spare   int        `json:"spare"`
}

// RAIDDisk represents a single disk within a RAID array.
type RAIDDisk struct {
	Device string `json:"device"`
	State  string `json:"state"` // active, spare, faulty
	Index  int    `json:"index"`
}

// SwapEntry represents a single swap area.
type SwapEntry struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // partition, file
	Size     int64  `json:"size"`
	Used     int64  `json:"used"`
	Priority int    `json:"priority"`
}

// SwapInfo holds aggregate swap information plus individual entries.
type SwapInfo struct {
	Total      int64       `json:"total"`
	Used       int64       `json:"used"`
	Free       int64       `json:"free"`
	Swappiness int         `json:"swappiness"`
	Entries    []SwapEntry `json:"entries"`
}

// IOStat represents I/O statistics for a single block device.
type IOStat struct {
	Device     string `json:"device"`
	ReadOps    uint64 `json:"read_ops"`
	WriteOps   uint64 `json:"write_ops"`
	ReadBytes  uint64 `json:"read_bytes"`
	WriteBytes uint64 `json:"write_bytes"`
	IOTime     uint64 `json:"io_time"`
}

// DiskUsageEntry represents a directory's disk usage with optional children.
type DiskUsageEntry struct {
	Path     string           `json:"path"`
	Size     int64            `json:"size"`
	Children []DiskUsageEntry `json:"children,omitempty"`
}

// ---------- Request types ----------

// CreatePartitionRequest is the payload for POST /disks/:device/partitions.
type CreatePartitionRequest struct {
	Start  string `json:"start"`
	End    string `json:"end"`
	FsType string `json:"fs_type"`
	// Format puts FsType on the new partition. Without it FsType is only the
	// partition type parted records, and the partition is left empty.
	Format bool `json:"format"`
}

// FormatPartitionRequest is the payload for POST /filesystems/format.
type FormatPartitionRequest struct {
	Device string `json:"device"`
	FsType string `json:"fs_type"`
	Label  string `json:"label"`
}

// MountFilesystemRequest is the payload for POST /filesystems/mount.
type MountFilesystemRequest struct {
	Device     string `json:"device"`
	MountPoint string `json:"mount_point"`
	FsType     string `json:"fs_type"`
	Options    string `json:"options"`
	// Persist writes an fstab entry so the mount survives a reboot.
	//
	// Opt-in rather than automatic: mounting a disk from the panel and
	// mounting it permanently are different intentions, and the panel had no
	// way to express the second — network shares got an fstab entry and block
	// devices did not, so a data disk attached here quietly disappeared on the
	// next boot while an SMB share attached on the same screen did not.
	Persist bool `json:"persist"`
}

// UnmountFilesystemRequest is the payload for POST /filesystems/unmount.
type UnmountFilesystemRequest struct {
	MountPoint string `json:"mount_point"`
	// Forget removes the fstab entry too, so the mount does not come back on
	// the next boot. Without it, unmounting a persisted disk looks like it
	// worked and then undoes itself at the next restart.
	Forget bool `json:"forget"`
}

// ResizeFilesystemRequest is the payload for POST /filesystems/resize.
type ResizeFilesystemRequest struct {
	Device string `json:"device"`
	FsType string `json:"fs_type"`
}

// CreatePVRequest is the payload for POST /lvm/pvs.
type CreatePVRequest struct {
	Device string `json:"device"`
	// Force overwrites what the device already holds.
	Force bool `json:"force"`
}

// CreateVGRequest is the payload for POST /lvm/vgs.
type CreateVGRequest struct {
	Name string   `json:"name"`
	PVs  []string `json:"pvs"`
}

// CreateLVRequest is the payload for POST /lvm/lvs.
type CreateLVRequest struct {
	Name string `json:"name"`
	VG   string `json:"vg"`
	Size string `json:"size"`
}

// ResizeLVRequest is the payload for POST /lvm/lvs/resize.
type ResizeLVRequest struct {
	VG   string `json:"vg"`
	Name string `json:"name"`
	// Size is the new size (20G, 100%FREE) or, with a leading +, how much to
	// add (+5G, +100%FREE).
	Size string `json:"size"`
	// Shrink confirms a size smaller than the volume's: what lies past the
	// new end is lost. Without it such a resize is refused.
	Shrink bool `json:"shrink"`
}

// CreateRAIDRequest is the payload for POST /raid.
type CreateRAIDRequest struct {
	Name    string   `json:"name"`
	Level   string   `json:"level"`
	Devices []string `json:"devices"`
}

// RAIDDiskRequest is the payload for POST /raid/:name/add and /raid/:name/remove.
type RAIDDiskRequest struct {
	Device string `json:"device"`
}

// CreateSwapRequest is the payload for POST /swap.
type CreateSwapRequest struct {
	Path   string `json:"path"`    // for file-based swap
	SizeMB int64  `json:"size_mb"` // size in MB for file-based swap
	Device string `json:"device"`  // for partition-based swap
	// Force writes swap over a device that already holds a file system,
	// partition table or other signature. Without it that is refused.
	Force bool `json:"force"`
}

// RemoveSwapRequest is the payload for DELETE /swap.
type RemoveSwapRequest struct {
	Path string `json:"path"`
}

// ResizeSwapRequest is the payload for PUT /swap/resize.
type ResizeSwapRequest struct {
	Path      string `json:"path"`        // swap file path
	NewSizeMB int64  `json:"new_size_mb"` // new size in MB
}

// SetSwappinessRequest is the payload for PUT /swap/swappiness.
type SetSwappinessRequest struct {
	Value int `json:"value"`
}

// DiskUsageRequest is the payload for POST /disks/usage.
type DiskUsageRequest struct {
	Path  string `json:"path"`
	Depth int    `json:"depth"`
}

// ---------- Validation ----------

// validDeviceName matches plain kernel block-device names: a single segment
// of alphanumerics, underscores, or hyphens. Every caller in this package
// prepends "/dev/" before invoking mkfs / mdadm / lvm, so allowing '/'
// inside the name would let a request like sda/anything pivot the tool
// onto an unrelated kernel device. LVM volume names use validateLVMName.
// Examples: sda, sda1, nvme0n1p1, md0, dm-0
var validDeviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// validLVMName matches safe LVM names (VG and LV names).
var validLVMName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// validPath matches safe filesystem paths (no shell metacharacters).
var validDiskPath = regexp.MustCompile(`^[a-zA-Z0-9/._-]+$`)

// validateDeviceName checks that a device name is safe for use in commands.
// It only validates the *shape* of the name; verifyBlockDevice confirms the
// resolved /dev/<name> is actually a block device on this host.
// normalizeDevicePath accepts either "/dev/sdb1" or "sdb1" and returns the
// full path, having validated the device-name part.
//
// LVM's own tools report PVs as full paths — `pvs -o pv_name` prints
// /dev/sdb1 — and the panel handed that straight back to handlers that
// validated it with a regex excluding slashes and then prefixed /dev/
// themselves. Remove PV could therefore never succeed with the name the list
// endpoint had just given the UI, and the Create dialog's own placeholder
// ("e.g., /dev/sdb1") was a string its handler rejected. CreateVG already
// carried this logic inline; the rest did not.
func normalizeDevicePath(input string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(input), "/dev/")
	// Only one level of prefix is stripped: "/dev/dev/x" or "//dev/x" still
	// contains a slash and fails validation below, rather than being peeled
	// until something passes.
	if err := validateDeviceName(name); err != nil {
		return "", err
	}
	return "/dev/" + name, nil
}

func validateDeviceName(name string) error {
	if name == "" {
		return fmt.Errorf("device name is required")
	}
	if !validDeviceName.MatchString(name) {
		return fmt.Errorf("invalid device name: %s", name)
	}
	// Defense-in-depth: the regex already excludes '.', but a future regex
	// loosening should not silently re-enable traversal.
	if strings.Contains(name, "..") {
		return fmt.Errorf("invalid device name: path traversal not allowed")
	}
	return nil
}

// mapperDir is where device-mapper names live. A var so tests can stand one in.
var mapperDir = "/dev/mapper"

var dmNodeRe = regexp.MustCompile(`^dm-[0-9]+$`)

// deviceNode finds the device a validated name stands for: the kernel's name
// for it, which sysfs and the guards go by, and the path to give to tools. A
// logical volume is listed by its mapper name, vg1-lv1, and is not in /dev
// under it: a volume made in the panel could be neither formatted nor mounted
// there.
func deviceNode(name string) (kernel, path string) {
	mapped := filepath.Join(mapperDir, name)
	if target, err := os.Readlink(mapped); err == nil && dmNodeRe.MatchString(filepath.Base(target)) {
		return filepath.Base(target), mapped
	}
	return name, "/dev/" + name
}

// statDev stats a device node. A variable so tests, which have no block
// devices, can stand one in.
var statDev = os.Stat

// verifyBlockDevice confirms that the given /dev/<name> path resolves to a
// real block device on this host. Use this in destructive-action handlers
// (CreateRAID, CreatePV, RemovePV, AddRAIDDisk, FormatPartition, …) so a
// regex-valid but non-existent or wrong-type name can't be passed to
// mdadm / pvcreate / mkfs by accident.
func verifyBlockDevice(devPath string) error {
	info, err := statDev(devPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("device not found: %s", devPath)
		}
		return fmt.Errorf("stat %s: %w", devPath, err)
	}
	// Block devices set ModeDevice and clear ModeCharDevice; character
	// devices (e.g. /dev/null) set both.
	mode := info.Mode()
	if mode&os.ModeDevice == 0 || mode&os.ModeCharDevice != 0 {
		return fmt.Errorf("not a block device: %s", devPath)
	}
	return nil
}

// validateLVMName checks that an LVM name is safe for use in commands.
func validateLVMName(name string) error {
	if name == "" {
		return fmt.Errorf("LVM name is required")
	}
	if !validLVMName.MatchString(name) {
		return fmt.Errorf("invalid LVM name: %s", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("invalid LVM name: path traversal not allowed")
	}
	return nil
}

// validateDiskPath checks that a filesystem path is safe for use in disk commands.
func validateDiskPath(path string) error {
	if path == "" {
		return fmt.Errorf("path is required")
	}
	if !validDiskPath.MatchString(path) {
		return fmt.Errorf("invalid path: %s (only alphanumeric, /, ., _, - allowed)", path)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path: path traversal not allowed")
	}
	return nil
}

// validateFsType checks that a filesystem type is a known safe value.
func validateFsType(fsType string) error {
	allowed := map[string]bool{
		"ext2": true, "ext3": true, "ext4": true,
		"xfs": true, "btrfs": true, "vfat": true,
		"fat32": true, "ntfs": true, "swap": true,
		"linux-swap": true,
	}
	if !allowed[fsType] {
		return fmt.Errorf("unsupported filesystem type: %s", fsType)
	}
	return nil
}

// validatePartitionSize checks that a partition size/offset string is safe.
var validPartitionSize = regexp.MustCompile(`^[0-9]+((\.[0-9]+)?)(s|B|kB|KB|MB|GB|TB|KiB|MiB|GiB|TiB|%)?$`)

func validatePartitionSize(size string) error {
	if size == "" {
		return fmt.Errorf("size is required")
	}
	if !validPartitionSize.MatchString(size) {
		return fmt.Errorf("invalid size/offset: %s", size)
	}
	return nil
}

// validateLVSize checks that an LVM size string is safe (e.g. 10G, 500M, 100%FREE).
var validLVSize = regexp.MustCompile(`^[0-9]+((\.[0-9]+)?)[bBsSkKmMgGtTpPeE]?$|^[0-9]+%[A-Z]+$`)

func validateLVSize(size string) error {
	if size == "" {
		return fmt.Errorf("size is required")
	}
	if !validLVSize.MatchString(size) {
		return fmt.Errorf("invalid LV size: %s", size)
	}
	return nil
}

// validateRAIDLevel checks that a RAID level is valid.
func validateRAIDLevel(level string) error {
	allowed := map[string]bool{
		"0": true, "1": true, "4": true, "5": true,
		"6": true, "10": true, "raid0": true, "raid1": true,
		"raid4": true, "raid5": true, "raid6": true, "raid10": true,
	}
	if !allowed[level] {
		return fmt.Errorf("unsupported RAID level: %s", level)
	}
	return nil
}
