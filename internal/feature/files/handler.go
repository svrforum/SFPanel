package files

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
)

// maxReadSize is the maximum file size (5 MB) that ReadFile will return.
const maxReadSize = 5 * 1024 * 1024

// maxWriteSize is the maximum body size (10 MB) for WriteFile.
const maxWriteSize = 10 * 1024 * 1024

// maxDownloadSize is the maximum file size (2 GB) for DownloadFile.
const maxDownloadSize = 2 * 1024 * 1024 * 1024

// systemFatalPaths are the directories whose removal kills the running machine
// outright — no reboot, no recovery, no "reinstall the package".
//
// This list is NOT a security control and must not be mistaken for one. The
// same panel hands out a root terminal in the next tab and the compose module
// already writes into /opt/stacks, so a caller who wants to damage the host has
// easier routes. What this defends against is a mis-click: `rm -rf /lib` takes
// deliberate typing, while a checkbox and a Delete button take one slip.
//
// It deliberately does NOT list /etc, /opt, /home, /var, /srv or /root. Those
// are where operators actually work, and an earlier prefix rule over them made
// every write in the file manager fail — you could open
// /opt/stacks/<app>/docker-compose.yml, edit it, press Save, and be refused.
var systemFatalPaths = map[string]bool{
	"/":         true,
	"/bin":      true,
	"/sbin":     true,
	"/lib":      true,
	"/lib64":    true,
	"/boot":     true,
	"/proc":     true,
	"/sys":      true,
	"/dev":      true,
	"/run":      true,
	"/usr":      true,
	"/usr/bin":  true,
	"/usr/lib":  true,
	"/usr/sbin": true,
}

// FileEntry represents a single file or directory in a listing.
type FileEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"modTime"`
	IsDir   bool      `json:"isDir"`
	// Kind lets the UI route a click to the right viewer. Derived from the
	// name only — listing a directory must not open every file in it — so it
	// is a hint; ReadFile sniffs the bytes and is the authority.
	Kind Kind `json:"kind"`
	// Owner answers "who does this belong to", which a permission string never
	// did. A container writing as a uid with no passwd entry is the most
	// common cause of a file the operator cannot touch, and the panel could
	// show the symptom without ever showing the cause.
	Owner *OwnerInfo `json:"owner,omitempty"`
	// Symlink target, when this entry is one. A link to a directory reports
	// IsDir false because the listing lstats rather than follows, so without
	// this the UI drew a file icon and tried to open the editor.
	LinkTarget string `json:"linkTarget,omitempty"`
	// TargetIsDir says whether the link resolves to a directory, so a click
	// can navigate into it instead of failing.
	TargetIsDir bool `json:"targetIsDir,omitempty"`
	// LinkPath is the file a link leads to. Reading, saving and downloading
	// refuse a link itself, so it is this path they are asked for.
	LinkPath string `json:"linkPath,omitempty"`
}

// Handler exposes REST handlers for server-side file management.
type Handler struct {
	DB *sql.DB
}

// ---------- helpers ----------

// validatePath ensures the path is absolute and free of traversal / redundant
// segments. The previous implementation used strings.Contains(p, "..") which
// produced false positives on legitimate filenames like "app..log" while
// missing edge cases like "/etc/./shadow" and "//etc/passwd".
//
// The rule we actually want is: the cleaned form of the path equals the input
// (modulo trailing slash). filepath.Clean normalizes "..", ".", and "//" but
// leaves filenames containing literal ".." intact, because path-segment
// processing operates on /-separated tokens.
func validatePath(p string) error {
	if p == "" {
		return fmt.Errorf("path is required")
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("path must be absolute")
	}
	cleaned := filepath.Clean(p)
	// Allow a trailing slash on the input — Clean strips it, but operators
	// commonly type "/etc/" when listing a directory.
	trimmed := strings.TrimRight(p, "/")
	if trimmed == "" {
		trimmed = "/"
	}
	if cleaned != trimmed {
		return fmt.Errorf("path contains traversal or redundant segments")
	}
	return nil
}

// validatePathForWrite checks symlink resolution for write/delete operations.
// validatePathForWrite validates a path a write is about to target.
//
// It no longer refuses whole subtrees. The only structural rule left is that a
// symlink must not be used to reach somewhere the caller did not name — the
// path is resolved and the resolved form is what later checks see.
func validatePathForWrite(p string) error {
	if err := validatePath(p); err != nil {
		return err
	}
	// A symlink in a permissive directory must not be a way to reach a
	// protected one, so every form the write could land on is checked: the
	// literal path, the fully resolved path, and — crucially — the raw link
	// target when resolution fails.
	//
	// That last one is not belt-and-braces. EvalSymlinks returns an error when
	// the target does not exist yet, and falling back to the literal path there
	// means a symlink pointing at a not-yet-created credential file sails
	// through: mkdir would then create the directory chain and the write would
	// land exactly where it was refused. A dangling link is the easy case to
	// plant, so it is the one to check hardest.
	candidates := []string{filepath.Clean(p)}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		candidates = append(candidates, resolved)
	} else if target, rerr := os.Readlink(p); rerr == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(p), target)
		}
		candidates = append(candidates, filepath.Clean(target))
	}
	// Neither of those sees a symlink in a parent of a path not created yet:
	// EvalSymlinks fails on the missing leaf and the leaf is no link, so
	// <dir>/link/new with link -> /etc/sudoers.d passed as its literal self,
	// and MkdirAll and the write then followed the link. The path the kernel
	// would reach — every link on the way followed, the missing rest joined
	// on as written — is checked as well.
	reached, err := resolveForWrite(p)
	if err != nil {
		return err
	}
	candidates = append(candidates, reached)
	for _, c := range candidates {
		if isWriteProtectedPath(c) {
			return fmt.Errorf("this path holds panel credentials and cannot be written through the file API")
		}
	}
	return nil
}

// maxWriteLinkHops bounds the links resolveForWrite follows, as the kernel's
// ELOOP limit does.
const maxWriteLinkHops = 40

// resolveForWrite resolves p the way the kernel does when a write creates it:
// component by component, following every symlink on the way — one in a
// parent, one whose target does not exist yet, a chain of them — and joining
// the part that does not exist (or cannot be looked at) on as written. It is
// EvalSymlinks of the deepest existing ancestor joined with the rest, done by
// hand so a dangling or unreadable link in the middle is followed too rather
// than ending the resolution.
func resolveForWrite(p string) (string, error) {
	rest := strings.Split(filepath.Clean(p), "/")
	cur := "/"
	hops := 0
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, name)
		fi, err := os.Lstat(next)
		if err != nil {
			return filepath.Join(append([]string{next}, rest...)...), nil
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		if hops++; hops > maxWriteLinkHops {
			return "", fmt.Errorf("too many levels of symbolic links")
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", fmt.Errorf("read the symbolic link %s: %w", next, err)
		}
		if filepath.IsAbs(target) {
			cur = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
	return cur, nil
}

// ValidatePathForWrite is validatePathForWrite for a task job's file step:
// the file manager's own write guard, so both refuse the same paths for the
// same reasons.
func ValidatePathForWrite(p string) error {
	return validatePathForWrite(p)
}

// writeProtectedPrefixes are the few subtrees the file API must not write into
// even though it may write everywhere else.
//
// This is a genuine boundary rather than a mis-click guard: /etc/sfpanel holds
// the JWT signing secret and the cluster CA key, and the read side already
// refuses to serve them. A file API that could overwrite them would let anyone
// who reaches this one route mint tokens and node certificates — a strictly
// larger capability than the route is supposed to grant, and one the root
// terminal argument does not excuse, because the terminal is not what an
// attacker who found a hole in THIS handler would have.
//
// Everything else that a previous revision blocked — /etc/cron.d, /etc/systemd,
// /usr/local/bin and the rest — is unblocked deliberately. Those are ordinary
// administration for an authenticated operator, and blocking them bought
// nothing against an attacker who already has the panel's own root shell.
var writeProtectedPrefixes = []string{
	"/etc/sfpanel/",
	"/root/.ssh/",
	"/etc/sudoers.d/",
}

// isWriteProtectedPath reports whether a write must be refused outright.
func isWriteProtectedPath(p string) bool {
	cleaned := filepath.Clean(p)
	if readProtectedPaths[cleaned] {
		return true
	}
	for _, prefix := range writeProtectedPrefixes {
		if cleaned == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(cleaned, prefix) {
			return true
		}
	}
	return false
}

// isSystemFatalPath reports whether removing this path would kill the running
// machine. Exact match only: /bin is fatal, /bin/ls is the operator's business.
//
// The predecessor of this function matched by PREFIX over a list that included
// /etc, /opt, /home, /var, /srv and /usr, and it gated every write in the
// module — save, mkdir, rename, copy destination, upload and delete alike. The
// result was a file manager that could read the whole filesystem and write
// almost none of it, failing only after the operator had done the work.
func isSystemFatalPath(p string) bool {
	return systemFatalPaths[filepath.Clean(p)]
}

// readProtectedPaths are files that must not be readable via the file API.
// These are exact-match entries; prefix-based rules live in isReadProtectedPath.
var readProtectedPaths = map[string]bool{
	"/etc/shadow":              true,
	"/etc/gshadow":             true,
	"/etc/sudoers":             true,
	"/etc/sfpanel/config.yaml": true,
	// SFPanel SQLite live DB + WAL/SHM — exposing these to /files/read would
	// leak admin password hashes, JWT secret, refresh tokens, and audit logs.
	"/var/lib/sfpanel/sfpanel.db":     true,
	"/var/lib/sfpanel/sfpanel.db-wal": true,
	"/var/lib/sfpanel/sfpanel.db-shm": true,
}

// readProtectedPrefixes block every file underneath one of these roots.
// Use when the protection applies to a whole subtree (TLS certs, sudoers
// fragments, root's home directory).
var readProtectedPrefixes = []string{
	"/etc/sfpanel/cluster/",     // TLS CA + node certs and keys
	"/etc/sudoers.d/",           // sudoers fragments — same impact as /etc/sudoers
	"/root/.ssh/",               // root's SSH keys + authorized_keys
	"/var/lib/sfpanel/cluster/", // Raft log + snapshots: the replicated state — JWT secret, CA key, agents' keys, saved logins
}

// isReadProtectedPath returns true if the (symlink-resolved) path is one we
// refuse to serve via the file API. Resolution prevents the classic bypass
// where an attacker who can write a symlink in a permissive directory
// (e.g. /tmp) points it at a sensitive target.
//
// Resolution is best-effort: if EvalSymlinks fails (broken symlink, ENOENT
// at intermediate component) we fall back to the literal cleaned path, which
// still blocks attempts to read sensitive paths directly. That is the more
// permissive direction — a non-existent path can't leak data anyway, so a
// false negative on EvalSymlinks is acceptable; the false-positive direction
// (blocking a legitimate read) is what we avoid.
func isReadProtectedPath(p string) bool {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		resolved = filepath.Clean(p)
	}

	if readProtectedPaths[resolved] {
		return true
	}
	for _, prefix := range readProtectedPrefixes {
		if strings.HasPrefix(resolved, prefix) {
			return true
		}
	}
	// Generic /etc/ssh/*_key (private host keys). The .pub variants are
	// public and remain readable so operators can inspect/copy them.
	if strings.HasPrefix(resolved, "/etc/ssh/") &&
		strings.HasSuffix(resolved, "_key") {
		return true
	}
	// Generic /home/<user>/.ssh/<anything>. We protect the whole subtree
	// the same way as /root/.ssh — id_*, authorized_keys, known_hosts all
	// have sensitive content (or footprints) we don't expose.
	if strings.HasPrefix(resolved, "/home/") {
		// "/home/<user>/.ssh/..." — the ".ssh" segment must follow the
		// username and be inside that user's home root.
		rest := strings.TrimPrefix(resolved, "/home/")
		if idx := strings.Index(rest, "/"); idx > 0 {
			if strings.HasPrefix(rest[idx:], "/.ssh/") || rest[idx:] == "/.ssh" {
				return true
			}
		}
	}
	return false
}

// ---------- ListDir ----------

// kernelDirs are what the kernel shows as files.
var kernelDirs = []string{"/proc", "/sys", "/dev"}

// describeEntry is one row of a listing or of what a search found; false for
// a file that may not be read (TLS keys, /etc/shadow, the panel's own
// configuration), whose size and time are not given away either.
func describeEntry(fullPath string, info os.FileInfo, owners *ownerLookup) (FileEntry, bool) {
	if isReadProtectedPath(fullPath) {
		return FileEntry{}, false
	}
	fe := FileEntry{
		Name:    info.Name(),
		Path:    fullPath,
		Size:    info.Size(),
		Mode:    info.Mode().String(),
		ModTime: info.ModTime(),
		IsDir:   info.IsDir(),
		Kind:    KindForName(info.Name(), info.IsDir()),
		Owner:   owners.describe(info),
	}
	// Resolve a symlink enough to say where it goes and whether following
	// it lands in a directory. Stat (not Lstat) follows; a broken link
	// simply reports no target rather than failing the whole listing.
	if info.Mode()&os.ModeSymlink != 0 {
		if target, err := os.Readlink(fullPath); err == nil {
			fe.LinkTarget = target
		}
		if resolved, err := os.Stat(fullPath); err == nil {
			fe.TargetIsDir = resolved.IsDir()
			if fe.TargetIsDir {
				fe.Kind = KindDir
			} else if real, err := filepath.EvalSymlinks(fullPath); err == nil && resolved.Mode().IsRegular() {
				fe.LinkPath = real
				fe.Size = resolved.Size()
			}
		}
	}
	return fe, true
}

// ListDir returns the contents of a directory.
// GET /files?path=/some/path
func (h *Handler) ListDir(c echo.Context) error {
	dirPath := c.QueryParam("path")
	if dirPath == "" {
		dirPath = "/"
	}

	if err := validatePath(dirPath); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	dirPath = filepath.Clean(dirPath)

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Directory not found")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	// Cap the number of entries we materialise. /var/lib/docker/overlay2,
	// /tmp on a busy system, or accidentally-shared cache directories can
	// contain millions of entries; allocating them all into one JSON
	// response stalls the panel UI and OOM-risks the panel process.
	// 10000 covers every legitimate operator workflow (the UI paginates
	// after that anyway) without DoSing on pathological inputs.
	const listDirCap = 10000
	filesList := make([]FileEntry, 0, len(entries))
	truncated := false
	owners := newOwnerLookup()
	for _, entry := range entries {
		if len(filesList) >= listDirCap {
			truncated = true
			break
		}
		info, err := entry.Info()
		if err != nil {
			// Skip entries whose metadata cannot be read.
			continue
		}
		fullPath := filepath.Join(dirPath, entry.Name())
		fe, ok := describeEntry(fullPath, info, owners)
		if !ok {
			continue
		}
		filesList = append(filesList, fe)
	}

	// Sort: directories first, then alphabetical by name.
	sort.Slice(filesList, func(i, j int) bool {
		if filesList[i].IsDir != filesList[j].IsDir {
			return filesList[i].IsDir
		}
		return strings.ToLower(filesList[i].Name) < strings.ToLower(filesList[j].Name)
	})

	if truncated {
		slog.Warn("ListDir truncated — directory exceeds entry cap",
			"component", "files", "path", dirPath, "limit", listDirCap)
	}
	return response.OK(c, filesList)
}

// ---------- ReadFile ----------

// ReadFile returns the text content of a file (up to 5 MB).
// GET /files/read?path=/etc/hostname
func (h *Handler) ReadFile(c echo.Context) error {
	filePath := c.QueryParam("path")

	if err := validatePath(filePath); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	filePath = filepath.Clean(filePath)

	if isReadProtectedPath(filePath) {
		return response.Fail(c, http.StatusForbidden, response.ErrReadProtected, "Access to this file is not allowed")
	}

	info, err := os.Stat(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "File not found")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	if info.IsDir() {
		return response.Fail(c, http.StatusBadRequest, response.ErrIsDirectory, "Path is a directory, not a file")
	}

	if info.Size() > maxReadSize {
		return response.Fail(c, http.StatusBadRequest, response.ErrFileTooLarge,
			fmt.Sprintf("File size %d bytes exceeds the maximum of %d bytes", info.Size(), maxReadSize))
	}

	// Open with O_NOFOLLOW to refuse a leaf symlink. isReadProtectedPath
	// above resolves symlinks at *check* time, but a local attacker can swap
	// the symlink target between the check and the open (TOCTOU). O_NOFOLLOW
	// closes that race by refusing to traverse a final-component symlink at
	// kernel level. Note: only the LAST component is protected — intermediate
	// symlinks (e.g. /var/log being a symlink to /data/log) are still followed,
	// which matches the read-path's intent.
	f, err := os.OpenFile(filePath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath,
				"refusing to follow symlink")
		}
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "File not found")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, maxReadSize))
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	// Sniff before answering. Handing a binary back as a JSON string is not
	// merely useless: Go replaces the invalid bytes with U+FFFD, the editor
	// shows mojibake with an enabled Save button, and saving writes the
	// replacement characters over the original. Two clicks, file destroyed.
	//
	// The whole of it, too: the classifier reads the first 8 KB, and a long
	// config whose one EUC-KR comment came after that opened as text.
	kind := KindForContent(filePath, content)
	if kind != KindText || !utf8.Valid(content) {
		return response.Fail(c, http.StatusUnsupportedMediaType, response.ErrNotTextFile,
			"This file is not text; open a preview or download it instead")
	}

	return response.OK(c, map[string]interface{}{
		"content": string(content),
		"size":    info.Size(),
		"kind":    kind,
		// The editor sends this back on save so a write can refuse to clobber
		// a change made since the read.
		"modTime": info.ModTime().UTC(),
	})
}

// ---------- WriteFile ----------

// WriteFile writes (or overwrites) a file with the provided content.
// POST /files/write  JSON body: { path: string, content: string }
func (h *Handler) WriteFile(c echo.Context) error {
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, maxWriteSize)

	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		// ExpectModTime is the modification time the caller last read. When
		// set, the write is refused if the file changed since — two browser
		// tabs, or two operators, would otherwise silently last-write-wins and
		// the loser would never learn their edit was discarded.
		ExpectModTime *time.Time `json:"expect_mod_time,omitempty"`
		// CreateOnly refuses to touch an existing file. "New file" used to
		// share this route with Save, so typing the name of an existing file
		// TRUNCATED it — the dialog said create and the effect was erase.
		CreateOnly bool `json:"create_only,omitempty"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if err := validatePathForWrite(req.Path); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	req.Path = filepath.Clean(req.Path)

	if existing, statErr := os.Stat(req.Path); statErr == nil {
		if req.CreateOnly {
			return response.Fail(c, http.StatusConflict, response.ErrDestinationExists,
				"A file with that name already exists")
		}
		// Compare at second resolution: JSON round-trips RFC3339 and most
		// filesystems report whole seconds anyway, so a finer comparison would
		// reject writes that are in fact unchanged.
		if req.ExpectModTime != nil && !existing.ModTime().UTC().Truncate(time.Second).Equal(req.ExpectModTime.UTC().Truncate(time.Second)) {
			return response.Fail(c, http.StatusConflict, response.ErrStaleWrite,
				"This file changed on disk since you opened it")
		}
	} else if req.ExpectModTime != nil && os.IsNotExist(statErr) {
		return response.Fail(c, http.StatusConflict, response.ErrStaleWrite,
			"This file no longer exists")
	}

	// Create parent directories if they do not exist.
	dir := filepath.Dir(req.Path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	var was os.FileInfo
	if info, err := os.Stat(req.Path); err == nil {
		was = info
		keepBackup(req.Path, info)
	}
	if _, err := replaceFile(req.Path, strings.NewReader(req.Content), was); err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	answer := map[string]any{"message": "file written", "path": req.Path}
	// What the next save of the same text is held against.
	if info, err := os.Stat(req.Path); err == nil {
		answer["modTime"] = info.ModTime()
	}
	return response.OK(c, answer)
}

// ---------- MkDir ----------

// MkDir creates a directory (and any missing parents).
// POST /files/mkdir  JSON body: { path: string }
func (h *Handler) MkDir(c echo.Context) error {
	var req struct {
		Path string `json:"path"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if err := validatePathForWrite(req.Path); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	req.Path = filepath.Clean(req.Path)

	if err := os.MkdirAll(req.Path, 0755); err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	return response.OK(c, map[string]string{"message": "directory created", "path": req.Path})
}

// ---------- DeletePath ----------

// DeletePath removes a file or directory (recursively for directories).
// DELETE /files?path=/some/file
func (h *Handler) DeletePath(c echo.Context) error {
	targetPath := c.QueryParam("path")

	if err := validatePathForWrite(targetPath); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	targetPath = filepath.Clean(targetPath)

	// The one place a guard survives. Delete is an unbounded os.RemoveAll, and
	// losing one of these takes the running machine down immediately — not on
	// the next boot, now. Everywhere else writes freely.
	if isSystemFatalPath(targetPath) {
		return response.Fail(c, http.StatusForbidden, response.ErrCriticalPath,
			fmt.Sprintf("Refusing to delete '%s': removing it would stop this server immediately", targetPath))
	}

	// Lstat: a link whose target is gone is deleted as the link it is.
	if _, err := os.Lstat(targetPath); err != nil {
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Path not found")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	// Move to the trash rather than removing outright, unless the caller asked
	// for a permanent delete.
	//
	// Delete was immediate and total: os.RemoveAll on a directory tree with no
	// undo and no way to see what had just gone. On a mounted disk or a network
	// share that is somebody's only copy.
	//
	// A failed move is not a failed delete. The trash lives on the panel's own
	// filesystem, so an entry on a different mount cannot be renamed into it —
	// refusing to delete something because it cannot be UNdeleted would be a
	// worse trade than proceeding without the safety net.
	trashed := false
	if c.QueryParam("permanent") != "true" {
		ok, err := moveToTrash(targetPath)
		if err != nil && os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		trashed = ok
	}

	if !trashed {
		if err := os.RemoveAll(targetPath); err != nil {
			if os.IsPermission(err) {
				return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
			}
			return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
		}
	}

	return response.OK(c, map[string]interface{}{
		"message": "path deleted",
		"path":    targetPath,
		// So the UI can offer an undo only when there is something to undo.
		"trashed": trashed,
	})
}

// ---------- RenamePath ----------

// RenamePath renames (moves) a file or directory.
// POST /files/rename  JSON body: { old_path: string, new_path: string }
func (h *Handler) RenamePath(c echo.Context) error {
	var req struct {
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
		// Overwrite lets the caller proceed after being told the destination
		// exists. Absent it, an existing destination is a 409.
		Overwrite bool `json:"overwrite,omitempty"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	if err := validatePathForWrite(req.OldPath); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, fmt.Sprintf("old_path: %s", err.Error()))
	}
	if err := validatePathForWrite(req.NewPath); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, fmt.Sprintf("new_path: %s", err.Error()))
	}

	req.OldPath = filepath.Clean(req.OldPath)
	req.NewPath = filepath.Clean(req.NewPath)

	// Moving one of these away is the same as deleting it. The DESTINATION is
	// deliberately unguarded: placing a file into /usr/local/bin is ordinary
	// administration, and refusing it was half of why this module could not
	// write anywhere useful.
	if isSystemFatalPath(req.OldPath) {
		return response.Fail(c, http.StatusForbidden, response.ErrCriticalPath,
			fmt.Sprintf("Refusing to move '%s': it would stop this server immediately", req.OldPath))
	}

	if _, err := os.Lstat(req.OldPath); err != nil {
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Source path not found")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	// Refuse a silent clobber. os.Rename overwrites without a word, so a
	// rename onto an existing name destroyed it — while Copy, on the same
	// screen, refused the same collision with a 409. Same operation, opposite
	// outcome, no way for the operator to know which they were about to get.
	if _, err := os.Stat(req.NewPath); err == nil && !req.Overwrite {
		return response.Fail(c, http.StatusConflict, response.ErrDestinationExists,
			fmt.Sprintf("'%s' already exists", filepath.Base(req.NewPath)))
	}

	// Ensure the parent directory of the new path exists.
	newDir := filepath.Dir(req.NewPath)
	if err := os.MkdirAll(newDir, 0755); err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	if err := os.Rename(req.OldPath, req.NewPath); err != nil {
		if errors.Is(err, syscall.EXDEV) {
			return response.Fail(c, http.StatusConflict, response.ErrCrossDevice,
				"The destination is on another file system; copy it there and delete the original")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	return response.OK(c, map[string]string{
		"message":  "path renamed",
		"old_path": req.OldPath,
		"new_path": req.NewPath,
	})
}

// ---------- CopyPath ----------

// copyRecursive copies src to dst. Directories are recreated and their regular
// file contents copied. A symlink is copied as the link it is, never read
// through, so a copy can't be led to a critical path by one; devices and
// sockets are skipped.
func copyRecursive(src, dst string, info os.FileInfo, overwrite bool) error {
	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			ci, err := e.Info()
			if err != nil {
				return err
			}
			if err := copyRecursive(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), ci, overwrite); err != nil {
				return err
			}
		}
		return nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if overwrite {
			if old, err := os.Lstat(dst); err == nil && !old.IsDir() {
				_ = os.Remove(dst)
			}
		}
		return os.Symlink(target, dst)
	}
	if !info.Mode().IsRegular() {
		return nil // devices, sockets, FIFOs
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// O_EXCL unless the caller asked to overwrite. Kept as the default so a
	// tree copy still refuses to clobber file by file — the handler's own
	// check only sees the top-level destination.
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	out, err := os.OpenFile(dst, flags, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	// A full disk may only be reported here.
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// CopyPath copies a file or directory tree to a new location.
// POST /files/copy  JSON body: { src: string, dst: string }
func (h *Handler) CopyPath(c echo.Context) error {
	var req struct {
		Src string `json:"src"`
		Dst string `json:"dst"`
		// Overwrite matches rename's flag. Copy refused a collision with no
		// way through at all, so the operator's only route was to delete the
		// destination first — a strictly more dangerous operation than the
		// one they asked for.
		Overwrite bool `json:"overwrite,omitempty"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}
	if err := validatePath(req.Src); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, fmt.Sprintf("src: %s", err.Error()))
	}
	if err := validatePathForWrite(req.Dst); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, fmt.Sprintf("dst: %s", err.Error()))
	}
	req.Src = filepath.Clean(req.Src)
	req.Dst = filepath.Clean(req.Dst)

	srcInfo, err := os.Stat(req.Src)
	if err != nil {
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Source path not found")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}
	// Refuse to clobber unless asked. This answered ErrInvalidRequest where
	// rename and upload both answer ErrDestinationExists — the same collision,
	// the same status, a different code — and the frontend picks its message
	// by code, so the one case the operator meets most often was the one it
	// could not name.
	if _, err := os.Stat(req.Dst); err == nil && !req.Overwrite {
		return response.Fail(c, http.StatusConflict, response.ErrDestinationExists,
			fmt.Sprintf("'%s' already exists", filepath.Base(req.Dst)))
	}
	// Block copying a directory into its own subtree (would recurse forever).
	if srcInfo.IsDir() && strings.HasPrefix(req.Dst+string(filepath.Separator), req.Src+string(filepath.Separator)) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Cannot copy a directory into itself")
	}

	if err := os.MkdirAll(filepath.Dir(req.Dst), 0755); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}
	if err := copyRecursive(req.Src, req.Dst, srcInfo, req.Overwrite); err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	return response.OK(c, map[string]string{"message": "path copied", "src": req.Src, "dst": req.Dst})
}

// ---------- SearchFiles ----------

const maxSearchResults = 1000
const maxSearchDuration = 10 * time.Second

// SearchFiles recursively searches under a root directory for entries whose
// name contains the query (case-insensitive). Bounded by a result cap and a
// wall-clock deadline so a search rooted at a huge tree can't hang the request
// or exhaust memory; the response flags whether it was truncated.
// GET /files/search?path=/root&q=needle&limit=200
func (h *Handler) SearchFiles(c echo.Context) error {
	root := c.QueryParam("path")
	query := strings.TrimSpace(c.QueryParam("q"))
	if err := validatePath(root); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}
	if query == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "search query is required")
	}
	limit := 200
	if l, err := strconv.Atoi(c.QueryParam("limit")); err == nil && l > 0 {
		limit = l
	}
	if limit > maxSearchResults {
		limit = maxSearchResults
	}
	root = filepath.Clean(root)

	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Path not found")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}
	if !info.IsDir() {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Search path must be a directory")
	}

	matches := NewMatcher(query)
	deadline := time.Now().Add(maxSearchDuration)
	results := make([]FileEntry, 0, limit)
	owners := newOwnerLookup()
	truncated, late := false, false

	// WalkDir does not follow a root that is itself a link (/bin); the
	// trailing separator names the folder it points to.
	walkRoot := strings.TrimSuffix(root, string(os.PathSeparator)) + string(os.PathSeparator)
	_ = filepath.WalkDir(walkRoot, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // skip dirs/files we can't read rather than aborting
		}
		if len(results) >= limit || time.Now().After(deadline) {
			truncated, late = true, len(results) < limit
			return filepath.SkipAll
		}
		if p == walkRoot {
			return nil
		}
		// Not files, and the time a search has was gone in them before it came
		// to /srv or /var. Searched from inside, they are what was asked for.
		if d.IsDir() && slices.Contains(kernelDirs, p) {
			return filepath.SkipDir
		}
		if matches(d.Name()) {
			if fi, ierr := d.Info(); ierr == nil {
				if fe, ok := describeEntry(p, fi, owners); ok {
					results = append(results, fe)
				}
			}
		}
		return nil
	})

	return response.OK(c, map[string]interface{}{
		"results":   results,
		"count":     len(results),
		"truncated": truncated,
		// The search ended for want of time: what was not found may be there.
		"timed_out": late,
	})
}

// ---------- DownloadFile ----------

// DownloadFile serves a file as an attachment download.
// GET /files/download?path=/some/file
func (h *Handler) DownloadFile(c echo.Context) error {
	filePath := c.QueryParam("path")

	if err := validatePath(filePath); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	filePath = filepath.Clean(filePath)

	if isReadProtectedPath(filePath) {
		return response.Fail(c, http.StatusForbidden, response.ErrReadProtected, "Access to this file is not allowed")
	}

	// Refuse a leaf symlink before handing off to c.File / http.ServeContent.
	// Same TOCTOU rationale as ReadFile: an attacker who can swap the link
	// target between isReadProtectedPath and the file open would otherwise
	// leak a protected path's content via the download endpoint.
	if linfo, err := os.Lstat(filePath); err == nil && linfo.Mode()&os.ModeSymlink != 0 {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath,
			"refusing to follow symlink")
	}

	info, err := os.Stat(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "File not found")
		}
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	if info.IsDir() {
		return response.Fail(c, http.StatusBadRequest, response.ErrIsDirectory, "Cannot download a directory")
	}
	if !info.Mode().IsRegular() {
		return response.Fail(c, http.StatusBadRequest, response.ErrFileError, "Cannot download special files")
	}
	if info.Size() > maxDownloadSize {
		return response.Fail(c, http.StatusBadRequest, response.ErrFileTooLarge,
			fmt.Sprintf("File size %d bytes exceeds the download limit", info.Size()))
	}

	encoded := url.PathEscape(filepath.Base(filePath))
	c.Response().Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename*=UTF-8''%s`, encoded))

	return c.File(filePath)
}

// ---------- UploadFile ----------

// UploadFile receives a multipart file upload and saves it to the specified directory.
// POST /files/upload  multipart form: file (uploaded file), path (destination directory)
func (h *Handler) UploadFile(c echo.Context) error {
	// Enforce upload size limit from settings (default 1024 MB). Read the
	// row directly so this module doesn't have to import the settings
	// feature package — keeping the feature/* layer free of sibling imports.
	var maxMBStr string
	if h.DB != nil {
		_ = h.DB.QueryRow("SELECT value FROM settings WHERE key = ?", "max_upload_size").Scan(&maxMBStr)
	}
	maxMB, _ := strconv.ParseInt(maxMBStr, 10, 64)
	if maxMB <= 0 {
		maxMB = 1024
	}
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, maxMB*1024*1024)

	// Parse the form here, where its error can be read. FormValue parses it
	// too but drops the error, so a body cut short at the limit read as a
	// missing path and was refused as INVALID_PATH.
	if err := c.Request().ParseMultipartForm(32 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			// limit_mb: the panel words the refusal itself, and tells a
			// limit it can raise from the most a server takes.
			return response.FailWith(c, http.StatusRequestEntityTooLarge, response.ErrFileTooLarge,
				fmt.Sprintf("File exceeds the upload limit of %d MB", maxMB),
				map[string]string{"limit_mb": strconv.FormatInt(maxMB, 10)})
		}
		// The parts are kept in the temporary directory until they are all in.
		// Full, it failed here and was answered as "path is required".
		if errors.Is(err, syscall.ENOSPC) || errors.Is(err, os.ErrPermission) {
			return response.Fail(c, http.StatusInsufficientStorage, response.ErrFileError,
				"The upload could not be kept in "+os.TempDir()+": "+response.SanitizeOutput(err.Error()))
		}
	}

	destDir := c.FormValue("path")
	if err := validatePathForWrite(destDir); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}

	destDir = filepath.Clean(destDir)

	// Ensure the destination directory exists.
	if err := os.MkdirAll(destDir, 0755); err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFile, "No file provided in the 'file' field")
	}

	src, err := fileHeader.Open()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}
	defer src.Close()

	// Sanitise the filename: use only the base name to prevent directory traversal
	// embedded in the uploaded filename.
	filename := filepath.Base(fileHeader.Filename)
	if filename == "." || filename == "/" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidFilename, "Invalid file name")
	}

	destPath := filepath.Join(destDir, filename)

	// Re-validate the JOINED path, not just the directory it goes into.
	//
	// The two halves were checked separately and the result never was, so a
	// permitted directory plus an ordinary-looking filename could land on a
	// protected file: /var/lib/sfpanel + sfpanel.db overwrites the panel's live
	// database, and with it the admin account row. filepath.Base above already
	// strips separators and "..", so this is not traversal — it is that the
	// destination only exists once the two are joined.
	if err := validatePathForWrite(destPath); err != nil {
		return response.Fail(c, http.StatusForbidden, response.ErrCriticalPath, err.Error())
	}

	// Protection first, then existence. The other order answers "it already
	// exists" for a protected path, which is both the wrong reason and a
	// needless confirmation that the file is there.
	//
	// Upload overwrote an existing file with no prompt, no 409 and no .bak —
	// the one write path in the module with no safety net at all.
	if _, statErr := os.Stat(destPath); statErr == nil && c.FormValue("overwrite") != "true" {
		return response.Fail(c, http.StatusConflict, response.ErrDestinationExists,
			fmt.Sprintf("'%s' already exists in that folder", filename))
	}

	// Per-extension blocklist for known web-serving directories. The intent
	// is to keep an operator from accidentally dropping an executable script
	// into a path the host serves (Apache/Nginx will then run it). Outside
	// these prefixes there's no restriction — operators frequently upload
	// .sh files into /opt/* or /home/* for legitimate use.
	if isWebServedPath(destPath) && hasWebExecutableExtension(filename) {
		return response.Fail(c, http.StatusForbidden, response.ErrCriticalPath,
			fmt.Sprintf("Refusing to upload server-executable file (%s) into a web-served directory", filename))
	}

	was, _ := os.Stat(destPath)
	written, err := replaceFile(destPath, src, was)
	if err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, err.Error())
	}

	return response.OK(c, map[string]interface{}{
		"message":  "file uploaded",
		"path":     destPath,
		"filename": filename,
		"size":     written,
	})
}
