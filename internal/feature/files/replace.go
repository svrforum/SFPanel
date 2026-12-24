package files

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const specialBits = os.ModeSetuid | os.ModeSetgid | os.ModeSticky

// replaceFile writes content to path by way of a temporary file beside it, so
// whatever was there stays until the new one is whole.
//
// What replaces an existing file is a new inode, which belongs to the panel
// (root) and has the umask taken off its mode: one saved line took a config
// away from the container it belonged to. was is the file being replaced, whose
// owner and mode the new one takes; nil makes an ordinary 0644 file.
//
// The temporary name is unguessable and made O_EXCL: a fixed one could be
// planted beforehand, as a link to somewhere else, by whoever may write here.
func replaceFile(path string, content io.Reader, was os.FileInfo) (int64, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sfpanel-*.tmp")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name()) // gone already once it is renamed
	written, err := io.Copy(tmp, content)
	if err == nil {
		mode := os.FileMode(0o644)
		if was != nil {
			mode = was.Mode() & (os.ModePerm | specialBits)
			if st, ok := was.Sys().(*syscall.Stat_t); ok {
				// Refused on a file system without owners, where there is
				// nothing to keep.
				_ = tmp.Chown(int(st.Uid), int(st.Gid))
			}
		}
		// After the owner: changing that clears setuid and setgid.
		err = tmp.Chmod(mode)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return written, err
	}
	return written, os.Rename(tmp.Name(), path)
}

// backupName is where a save keeps what the file held: .<name>.sfpanel.bak
// beside it. A name of the panel's own, because <name>.bak is what people call
// the copy they made themselves, and one save used to write over it. Hidden,
// because programs that read every file of a folder (interfaces.d, dnsmasq.d,
// nginx's sites-enabled) read a copy with an ordinary name as well, and the
// address or the server block that was just changed counted again.
func backupName(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".sfpanel.bak")
}

// keepBackup copies the file about to be replaced to its backupName. Best
// effort: a backup that cannot be written does not stop the save.
func keepBackup(path string, was os.FileInfo) {
	src, err := os.Open(path)
	if err != nil {
		return
	}
	defer src.Close()
	if _, err := replaceFile(backupName(path), src, was); err == nil {
		_ = os.Remove(path + ".sfpanel.bak") // where 0.108.0 kept it
	}
}
