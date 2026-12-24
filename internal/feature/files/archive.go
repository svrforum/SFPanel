package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
)

// Archive limits.
//
// Extraction is the dangerous direction, so both a total size and an entry
// count are capped: a "zip bomb" is a few kilobytes on disk that expands to
// gigabytes, and without a ceiling the first one to arrive fills the
// filesystem the panel itself runs on.
const (
	maxArchiveEntries = 20000
	maxExtractedBytes = 4 * 1024 * 1024 * 1024
)

// CreateArchive packs paths into a .tar.gz or .zip.
//
// POST /files/archive  { paths: []string, dest: string, format: "tar.gz"|"zip" }
func (h *Handler) CreateArchive(c echo.Context) error {
	var req struct {
		Paths  []string `json:"paths"`
		Dest   string   `json:"dest"`
		Format string   `json:"format"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}
	if len(req.Paths) == 0 {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Nothing to archive")
	}
	if err := validatePathForWrite(req.Dest); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}
	req.Dest = filepath.Clean(req.Dest)
	for i, p := range req.Paths {
		if err := validatePath(p); err != nil {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
		}
		req.Paths[i] = filepath.Clean(p)
	}
	if _, err := os.Stat(req.Dest); err == nil {
		return response.Fail(c, http.StatusConflict, response.ErrDestinationExists,
			fmt.Sprintf("'%s' already exists", filepath.Base(req.Dest)))
	}

	// Write to a temporary name and rename on success. A half-written archive
	// left under the final name looks like a finished backup, which is the
	// worst possible way for this to fail.
	tmp := req.Dest + ".sfpanel.tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, response.SanitizeOutput(err.Error()))
	}
	cleanup := func() {
		out.Close()
		os.Remove(tmp)
	}

	switch strings.ToLower(req.Format) {
	case "zip":
		err = writeZip(out, req.Paths)
	default:
		err = writeTarGz(out, req.Paths)
	}
	if err != nil {
		cleanup()
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, response.SanitizeOutput(err.Error()))
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, response.SanitizeOutput(err.Error()))
	}
	if err := os.Rename(tmp, req.Dest); err != nil {
		os.Remove(tmp)
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, map[string]interface{}{"dest": req.Dest})
}

// commonParent is the deepest folder that holds every path. Entries are named
// from it: named each from its own parent, files of one name out of several
// folders (a search for docker-compose.yml, all selected) became one entry
// name, and extracting left only the last.
func commonParent(paths []string) string {
	if len(paths) == 0 {
		return string(os.PathSeparator)
	}
	base := filepath.Dir(paths[0])
	for _, p := range paths[1:] {
		for base != string(os.PathSeparator) && !strings.HasPrefix(p, base+string(os.PathSeparator)) {
			base = filepath.Dir(base)
		}
	}
	return base
}

// The archive's last blocks (a zip's whole directory) are written when its
// writers are closed, so those errors are the archive's: dropped, a disk that
// filled there left a broken file under its final name and a "created" toast.
func writeTarGz(w io.Writer, paths []string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := addToTar(tw, paths)
	if closeErr := tw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := gz.Close(); err == nil {
		err = closeErr
	}
	return err
}

func addToTar(tw *tar.Writer, paths []string) error {
	base := commonParent(paths)
	for _, root := range paths {
		err := filepath.Walk(root, func(p string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			// A socket has no place in an archive and a FIFO would be waited on.
			if !info.Mode().IsRegular() && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				return nil
			}
			rel, err := filepath.Rel(base, p)
			if err != nil {
				return err
			}
			// Symlinks are stored as links rather than followed. Following
			// them would silently inline the target — and a link to / would
			// try to pack the whole filesystem.
			link := ""
			if info.Mode()&os.ModeSymlink != 0 {
				if link, err = os.Readlink(p); err != nil {
					return err
				}
			}
			header, err := tar.FileInfoHeader(info, link)
			if err != nil {
				return err
			}
			header.Name = filepath.ToSlash(rel)
			if err := tw.WriteHeader(header); err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(tw, f)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func writeZip(w io.Writer, paths []string) error {
	zw := zip.NewWriter(w)
	err := addToZip(zw, paths)
	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	return err
}

func addToZip(zw *zip.Writer, paths []string) error {
	base := commonParent(paths)
	for _, root := range paths {
		err := filepath.Walk(root, func(p string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			// zip has no portable symlink representation that consumers agree
			// on, so links are skipped rather than silently dereferenced, as is
			// anything else that is neither a file nor a folder.
			if !info.Mode().IsRegular() && !info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(base, p)
			if err != nil {
				return err
			}
			header, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			header.Name = filepath.ToSlash(rel)
			if info.IsDir() {
				header.Name += "/"
			} else {
				header.Method = zip.Deflate
			}
			writer, err := zw.CreateHeader(header)
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(writer, f)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// ExtractArchive unpacks an archive into a directory.
//
// POST /files/extract  { path: string, dest: string }
func (h *Handler) ExtractArchive(c echo.Context) error {
	var req struct {
		Path string `json:"path"`
		Dest string `json:"dest"`
		// Overwrite lets the caller proceed after being told what is in the way.
		Overwrite bool `json:"overwrite,omitempty"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}
	if err := validatePath(req.Path); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}
	if err := validatePathForWrite(req.Dest); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}
	req.Path = filepath.Clean(req.Path)
	req.Dest = filepath.Clean(req.Dest)

	lower := strings.ToLower(req.Path)
	extract, names := extractTar, tarFiles
	switch {
	case strings.HasSuffix(lower, ".zip"):
		extract, names = extractZip, zipFiles
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"), strings.HasSuffix(lower, ".tar"):
	default:
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest,
			"Only .tar, .tar.gz, .tgz and .zip can be extracted")
	}

	// Asked before a byte is written: found out on the way, half of the archive
	// would be there already.
	if !req.Overwrite {
		taken, err := alreadyThere(req.Path, req.Dest, names)
		if err != nil {
			return response.Fail(c, http.StatusBadRequest, response.ErrFileError, response.SanitizeOutput(err.Error()))
		}
		if len(taken) > 0 {
			return response.FailWith(c, http.StatusConflict, response.ErrDestinationExists,
				fmt.Sprintf("%d files of the archive are already in %s", len(taken), req.Dest),
				map[string]string{"count": strconv.Itoa(len(taken)), "names": strings.Join(taken[:min(len(taken), takenNamed)], "\n")})
		}
	}

	if err := os.MkdirAll(req.Dest, 0o755); err != nil {
		if os.IsPermission(err) {
			return response.Fail(c, http.StatusForbidden, response.ErrPermissionDenied, "Permission denied")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrFileError, response.SanitizeOutput(err.Error()))
	}

	got, err := extract(req.Path, req.Dest)
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrFileError, response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, map[string]interface{}{"dest": req.Dest, "entries": got.entries, "skipped": got.skipped})
}

// takenNamed is how many of the files in the way are named in the refusal.
const takenNamed = 3

// alreadyThere lists the files of an archive that extracting it into dest would
// replace, by their name in the archive. Extraction removes what stands at a
// name before it writes there, and neither the trash nor a copy keeps it.
func alreadyThere(archivePath, dest string, names func(string, func(name string)) error) ([]string, error) {
	if entries, err := os.ReadDir(dest); err != nil || len(entries) == 0 {
		return nil, nil // nothing there, or nothing the extraction itself will not report
	}
	var taken []string
	seen := map[string]bool{}
	err := names(archivePath, func(name string) {
		target, err := safeJoin(dest, name)
		if err != nil || seen[target] {
			return // refused when it comes to that entry
		}
		if _, err := os.Lstat(target); err == nil {
			seen[target] = true
			taken = append(taken, name)
		}
	})
	return taken, err
}

func tarFiles(archivePath string, visit func(name string)) error {
	tr, closeTar, err := openTar(archivePath)
	if err != nil {
		return err
	}
	defer closeTar()
	for range maxArchiveEntries {
		header, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if header.Typeflag == tar.TypeReg {
			visit(header.Name)
		}
	}
	return nil // too many: the extraction says so
}

func zipFiles(archivePath string, visit func(name string)) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, entry := range r.File[:min(len(r.File), maxArchiveEntries)] {
		if entry.Mode().IsRegular() {
			visit(entry.Name)
		}
	}
	return nil
}

// mkdirAllContained creates a directory chain, refusing to traverse a symlink.
//
// os.MkdirAll follows an existing symlink component without comment, so a link
// planted anywhere between dest and the target redirects everything written
// underneath it. Each component is lstat'd on the way down; an existing
// symlink is refused rather than followed, which closes the path the archive
// itself cannot create any more but that an earlier extraction — or anything
// else on the box — may already have left behind.
func mkdirAllContained(dest, target string) error {
	rel, err := filepath.Rel(dest, target)
	if err != nil {
		return fmt.Errorf("cannot place %q under the destination", target)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("archive entry would be written outside the destination")
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	current := dest
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		info, lerr := os.Lstat(current)
		switch {
		case lerr == nil && info.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("refusing to extract through the symlink %q", current)
		case lerr == nil && !info.IsDir():
			return fmt.Errorf("%q exists and is not a directory", current)
		case os.IsNotExist(lerr):
			if err := os.Mkdir(current, 0o755); err != nil {
				return err
			}
		case lerr != nil:
			return lerr
		}
	}
	return nil
}

// safeJoin resolves an archive entry name against the destination and refuses
// anything that would land outside it.
//
// This is the Zip Slip defence, and it is the whole reason extraction needs
// care: an entry named ../../etc/cron.d/x writes outside the directory the
// operator chose, and an absolute name does the same. Checked with a separator
// appended so /tmp/dest-evil cannot pass as a child of /tmp/dest.
func safeJoin(dest, name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("archive contains an entry with no name")
	}
	cleaned := filepath.Clean(filepath.Join(dest, name))
	if cleaned != dest && !strings.HasPrefix(cleaned, dest+string(os.PathSeparator)) {
		return "", fmt.Errorf("archive entry %q would be written outside the destination", name)
	}
	return cleaned, nil
}

// extracted counts what an archive left behind: entries written, and entries
// not made (links and devices, which are refused below), which the answer has
// to name — they used to be counted as extracted.
type extracted struct{ entries, skipped int }

// openTar opens a tar that may be gzipped.
func openTar(archivePath string) (tr *tar.Reader, closeTar func(), err error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, nil, err
	}
	lower := strings.ToLower(archivePath)
	if !strings.HasSuffix(lower, ".gz") && !strings.HasSuffix(lower, ".tgz") {
		return tar.NewReader(f), func() { f.Close() }, nil
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return tar.NewReader(gz), func() { gz.Close(); f.Close() }, nil
}

func extractTar(archivePath, dest string) (extracted, error) {
	tr, closeTar, err := openTar(archivePath)
	if err != nil {
		return extracted{}, err
	}
	defer closeTar()

	// seen bounds the archive; got.entries is what was written.
	var seen int
	var got extracted
	var written int64
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return got, err
		}
		seen++
		if seen > maxArchiveEntries {
			return got, fmt.Errorf("archive has more than %d entries", maxArchiveEntries)
		}
		target, err := safeJoin(dest, header.Name)
		if err != nil {
			return got, err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := mkdirAllContained(dest, target); err != nil {
				return got, err
			}
			if err := os.Chmod(target, os.FileMode(header.Mode).Perm()); err != nil {
				return got, err
			}
			got.entries++
		case tar.TypeSymlink, tar.TypeLink:
			// Refused, not created.
			//
			// An earlier version created them and reasoned that a link is
			// harmless because nothing follows it "during extraction". That is
			// exactly backwards, and it was exploitable: an archive holds
			//
			//     entry 1:  evil        -> /etc/sfpanel   (symlink)
			//     entry 2:  evil/config.yaml              (regular file)
			//
			// Both pass the containment check, because dest/evil and
			// dest/evil/config.yaml are lexically inside dest. Writing the
			// second follows the first and lands in /etc/sfpanel. Verified by
			// building that tarball and watching the bytes appear outside the
			// destination.
			//
			// Hard links are refused for the same family of reason: one
			// pointing at /etc/shadow would expose its contents under a name
			// inside the destination.
			got.skipped++
			continue
		case tar.TypeReg:
			if err := mkdirAllContained(dest, filepath.Dir(target)); err != nil {
				return got, err
			}
			n, err := writeExtracted(target, tr, os.FileMode(header.Mode).Perm(), maxExtractedBytes-written)
			written += n
			if err != nil {
				return got, err
			}
			got.entries++
		default:
			// Devices, FIFOs and sockets are skipped: an archive should not be
			// able to create a device node through a file manager.
			got.skipped++
			continue
		}
	}
	return got, nil
}

func extractZip(archivePath, dest string) (extracted, error) {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return extracted{}, err
	}
	defer r.Close()

	if len(r.File) > maxArchiveEntries {
		return extracted{}, fmt.Errorf("archive has more than %d entries", maxArchiveEntries)
	}

	var got extracted
	var written int64
	for _, entry := range r.File {
		target, err := safeJoin(dest, entry.Name)
		if err != nil {
			return got, err
		}
		if entry.FileInfo().IsDir() {
			if err := mkdirAllContained(dest, target); err != nil {
				return got, err
			}
			got.entries++
			continue
		}
		// A zip entry can also declare a symlink. Writing its body as a plain
		// file is harmless, but a pre-existing link anywhere in the path is
		// not, which is what the contained mkdir below checks.
		if entry.Mode()&os.ModeSymlink != 0 {
			got.skipped++
			continue
		}
		if err := mkdirAllContained(dest, filepath.Dir(target)); err != nil {
			return got, err
		}
		rc, err := entry.Open()
		if err != nil {
			return got, err
		}
		n, err := writeExtracted(target, rc, entry.Mode().Perm(), maxExtractedBytes-written)
		rc.Close()
		written += n
		if err != nil {
			return got, err
		}
		got.entries++
	}
	return got, nil
}

// writeExtracted copies one entry, bounded.
//
// The budget is what stops a zip bomb: a few kilobytes on disk can declare
// gigabytes of content, and without a ceiling the first one fills the
// filesystem the panel runs on. The limit is on the total across the archive,
// not per entry, so it cannot be evaded by splitting.
func writeExtracted(target string, src io.Reader, mode os.FileMode, budget int64) (int64, error) {
	if budget <= 0 {
		return 0, fmt.Errorf("archive expands beyond the %d byte extraction limit", int64(maxExtractedBytes))
	}
	if mode == 0 {
		mode = 0o644
	}
	// Remove whatever is there and refuse to follow a link at the leaf.
	//
	// O_NOFOLLOW is the kernel-level half of the symlink defence: even if a
	// link is planted between the containment check and this open, the write
	// fails rather than landing on the target. The unlink first means an
	// existing regular file is replaced as expected while a link is simply
	// gone before the open.
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return 0, err
	}
	written, err := io.Copy(f, io.LimitReader(src, budget))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return written, err
	}
	if written == budget {
		// Hit the ceiling exactly: treat it as an overrun rather than a
		// coincidence, since the alternative is a silently truncated file.
		return written, fmt.Errorf("archive expands beyond the %d byte extraction limit", int64(maxExtractedBytes))
	}
	return written, nil
}
