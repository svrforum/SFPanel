package cluster

import (
	"net/http"
	"strings"
	"time"
)

// longProxyPaths are the operations the target node deliberately allows five
// minutes for.
//
// The proxy capped every ?node= request at thirty seconds and exempted only
// /docker/compose/, so the same work that succeeds locally — mkfs on a large
// volume, an apt install, writing a swap file with dd, tearing down a stack —
// was cut off partway when it was aimed at another node. The subprocess is
// bound to the proxied request, so it died with it: the operator got a
// timeout, the remote host got a half-finished operation, and neither said so.
//
// Matched on substrings rather than exact paths because these carry ids and
// names, and kept as a list rather than "anything that might be slow" so the
// default stays short — a genuinely stuck request should not hold a proxy
// connection for five minutes.
var longProxyPaths = []string{
	"/docker/compose/",
	"/appstore/apps/",
	"/packages/install",
	"/packages/remove",
	"/filesystems/format",
	// Packing or copying a folder, "Run now" of a cron job, a unit that takes
	// its time to stop. None of them ends when the wait for it does: cut off at
	// thirty seconds, they went on behind a "did not answer".
	"/files/archive",
	"/files/extract",
	"/files/copy",
	"/files/chmod",
	"/files/chown",
	"/api/v1/cron/",
	"/system/services/",
	"/filesystems/resize",
	"/swap",
	"/system/restore",
	// runClusterUpdate sends this to each node over gRPC (a browser's ?node=
	// update takes the HTTP relay). update-check matches too; its own 15s
	// client bounds it.
	"/system/update",
	"/disks/network-shares/tools/install",
	// A mount waits for a server that is slow to answer or a journal to be
	// replayed; an unmount for everything still to be written.
	"/disks/network-shares/mount",
	"/disks/network-shares/unmount",
	"/filesystems/mount",
	"/filesystems/unmount",
	"/filesystems/expand",
	"/lvm/lvs/resize",
	// Adding up a folder with millions of files.
	"/disks/usage",
	// apt-get, an update of the package lists included: a repository that does
	// not answer costs thirty seconds a try.
	"/packages/updates",
	"/disks/install-smartmontools",
	"/network/wireguard/install",
	"/fail2ban/install",
	// One question to a registry per image, and gigabytes of layers to delete.
	"/docker/images/updates",
	"/docker/prune/",
	"/system/backup/schedule/run",
	// A group task's preview asks every target node for its verdicts, and a
	// follower sends it on to the leader.
	"/api/v1/cluster/task-runs/plan",
	// A Git import of tasks, and its preview (matched too), which a
	// follower sends on to the leader: it reads up to 50 files from
	// GitHub one after another.
	"/api/v1/cluster/tasks/import",
}

// longProxyWrites are long only for a request that changes something: stopping
// a container with a minute of grace, deleting an image, mkfs on a new
// partition, deleting a folder from another disk than the trash. The reads on
// the same paths are asked every few seconds.
var longProxyWrites = []string{
	"/docker/containers",
	"/docker/images/",
	"/docker/volumes/",
	"/partitions",
	"/api/v1/files",
}

// ProxyTimeoutFor is how long a proxied request may take, on the sending
// node's gRPC call and on the receiving node's loopback hop alike. One list
// for both: the receiver used to keep its own copy holding only
// /docker/compose/, so everything else here was cut off at thirty seconds on
// the far side while the sender waited five minutes.
func ProxyTimeoutFor(path string) time.Duration {
	for _, p := range longProxyPaths {
		if strings.Contains(path, p) {
			return localHTTPLongTimeout
		}
	}
	return localHTTPTimeout
}

// ProxyTimeoutForRequest is ProxyTimeoutFor with the method: see longProxyWrites.
func ProxyTimeoutForRequest(method, path string) time.Duration {
	if method != http.MethodGet && method != http.MethodHead {
		bare, _, _ := strings.Cut(path, "?")
		for _, p := range longProxyWrites {
			if strings.Contains(bare, p) {
				return localHTTPLongTimeout
			}
		}
	}
	return ProxyTimeoutFor(path)
}
