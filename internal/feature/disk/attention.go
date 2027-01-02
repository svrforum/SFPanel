package disk

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// What the disks have to say for themselves, read often and by itself
// (internal/feature/attention): cheap, without a tool the host may lack, and
// without waiting for a mount that does not answer.

// sealed are filesystems that are full by design.
var sealed = []string{"squashfs", "iso9660", "udf", "erofs"}

// LocalFilesystems are the local ones that can fill up. A ZFS dataset is not
// among them: df counts what the dataset holds, not what the pool has left, and
// says 25 % on a pool that is full (Pools). df ends with an error when a single
// mount refuses to answer; what it printed of the others is true.
func LocalFilesystems(ctx context.Context, cmd exec.Commander) ([]Filesystem, error) {
	out, err := cmd.RunCtx(ctx, "df", "-B1", "-l", "--output=source,fstype,size,used,avail,pcent,target")
	all, perr := parseDfOutput(out)
	if err != nil && len(all) == 0 || perr != nil {
		return nil, fmt.Errorf("df: %w", errorsFirst(err, perr))
	}
	fill := []Filesystem{}
	seen := map[string]bool{}
	for _, fs := range all {
		// A device mounted in several places, as Docker does, is one that fills up.
		if fs.Size <= 0 || !strings.HasPrefix(fs.Source, "/dev/") || slices.Contains(sealed, fs.FsType) || seen[fs.Source] {
			continue
		}
		seen[fs.Source] = true
		fill = append(fill, fs)
	}
	return fill, nil
}

func errorsFirst(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// Pool is a ZFS pool as zpool sums it up.
type Pool struct {
	Name     string
	Capacity float64 // percent
	Health   string  // "ONLINE", "DEGRADED", …
}

// Pools are the host's ZFS pools, none without zpool.
func Pools(ctx context.Context, cmd exec.Commander) ([]Pool, error) {
	if !cmd.Exists("zpool") {
		return nil, nil
	}
	out, err := cmd.RunCtx(ctx, "zpool", "list", "-Hp", "-o", "name,capacity,health")
	if err != nil {
		return nil, fmt.Errorf("zpool list: %w", err)
	}
	var pools []Pool
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		capacity, err := strconv.ParseFloat(strings.TrimSuffix(f[1], "%"), 64)
		if err != nil {
			capacity = 0 // "-" of a pool that is not there
		}
		pools = append(pools, Pool{Name: f[0], Capacity: capacity, Health: f[2]})
	}
	return pools, nil
}

// mdstatPath is a var so tests can stand in for the kernel.
var mdstatPath = "/proc/mdstat"

var mdstatCountRe = regexp.MustCompile(`\[(\d+)/(\d+)\]`)

// BrokenArrays are the md arrays with a member missing, by /proc/mdstat's own
// count: "[3/2]" is one short, and "[3/3]" is whole whatever it resyncs. One
// that is inactive has too few members left to start.
func BrokenArrays() ([]string, error) {
	data, err := os.ReadFile(mdstatPath)
	if os.IsNotExist(err) {
		return nil, nil // a kernel without md
	}
	if err != nil {
		return nil, err
	}
	var broken []string
	name := ""
	for _, line := range strings.Split(string(data), "\n") {
		if m := mdstatArrayRe.FindStringSubmatch(line); m != nil {
			if name = m[1]; m[2] == "inactive" {
				broken = append(broken, name)
				name = ""
			}
			continue
		}
		if m := mdstatCountRe.FindStringSubmatch(line); m != nil && name != "" {
			want, _ := strconv.Atoi(m[1])
			have, _ := strconv.Atoi(m[2])
			if have < want {
				broken = append(broken, name)
			}
			name = ""
		}
	}
	return broken, nil
}

// ShareState is a network drive of /etc/fstab that is not there.
type ShareState struct {
	Mount string
	State string // "unmounted" or "silent"
}

// wantedShares are the network drives that /etc/fstab wants mounted. One marked
// noauto is mounted when somebody wants it.
func wantedShares() ([]mountEntry, error) {
	doc, err := os.ReadFile(fstabPath)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var want []mountEntry
	for _, l := range parseFstab(string(doc)) {
		m := mountEntry{source: fstabUnescape(l.spec), mountPoint: fstabUnescape(l.target), fstype: l.fstype}
		options := strings.Split(l.options, ",")
		if l.isEntry && isRemoteMount(m) && !slices.Contains(options, "noauto") && !slices.Contains(options, "x-systemd.automount") {
			want = append(want, m)
		}
	}
	return want, nil
}

// Shares are the network drives that /etc/fstab wants mounted and that are not,
// or do not answer.
func Shares(ctx context.Context, cmd exec.Commander) ([]ShareState, error) {
	want, err := wantedShares()
	if err != nil || len(want) == 0 {
		return nil, err
	}
	mounts, err := readMountTable()
	if err != nil {
		return nil, err
	}
	states := make([]string, len(want))
	var wg sync.WaitGroup
	for i, w := range want {
		at := slices.IndexFunc(mounts, func(m mountEntry) bool { return m.mountPoint == w.mountPoint && isRemoteMount(m) })
		if at < 0 {
			states[i] = "unmounted"
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if probeRemoteMount(ctx, cmd, mounts[at], "--output=source,fstype,size,used,avail,pcent,target").Unresponsive {
				states[i] = "silent"
			}
		}()
	}
	wg.Wait()
	var down []ShareState
	for i, w := range want {
		if states[i] != "" {
			down = append(down, ShareState{Mount: w.mountPoint, State: states[i]})
		}
	}
	return down, nil
}
