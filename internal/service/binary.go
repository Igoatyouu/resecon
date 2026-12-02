//go:build darwin || linux

package service

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// InstallBinary copies the resecon executable src to SystemBinary, owned by root and writable only
// by root, and returns that path. The system daemon runs as root, so it must never run a file the
// user can write (an app in /Applications or a Homebrew binary): anything running as that user
// could replace it and get root the next time the daemon starts.
func InstallBinary(src string) (string, error) {
	if os.Geteuid() != 0 {
		return "", errors.New("installing the daemon binary requires root")
	}
	dir := filepath.Dir(SystemBinary)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := checkRootOnly(dir); err != nil {
		return "", err
	}
	if same, _ := sameFile(src, SystemBinary); same {
		return SystemBinary, os.Chmod(SystemBinary, 0o755)
	}

	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dir, ".resecon-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chown(tmp.Name(), 0, 0); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), SystemBinary); err != nil {
		return "", err
	}
	return SystemBinary, nil
}

// RemoveBinary removes the copy made by InstallBinary.
func RemoveBinary() error {
	err := os.Remove(SystemBinary)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// CheckRootOnly fails unless path (if it exists), the directory it is in and every parent, links
// resolved, belong to root and only root can write them. A process running as root uses it before
// reading or writing a file whose content gives power over the system, such as the root daemon's
// config file: a file a user can change would let that user steer the daemon, and a directory a
// user can write would let them swap the file or plant links.
func CheckRootOnly(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return CheckRootOnly(filepath.Dir(path))
	}
	// Where path is (a user could replace a link there), then where it leads
	if err := checkRootOnly(filepath.Dir(path)); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	return checkRootOnly(real)
}

// checkRootOnly fails unless dir and every parent are owned by root and not writable by group or
// others. Otherwise a user could rename the directory away and put their own binary in its place.
func checkRootOnly(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for {
		fi, err := os.Stat(dir)
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s: cannot read the owner", dir)
		}
		if st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s must be owned by root and writable only by root (owner uid %d, mode %v)", dir, st.Uid, fi.Mode().Perm())
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func sameFile(a, b string) (bool, error) {
	fa, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	fb, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(fa, fb), nil
}
