package api

import (
	"os"

	"golang.org/x/sys/unix"
)

// chmodNoFollow changes the mode of path itself: if path is a link, the link (never its target).
func chmodNoFollow(path string, mode os.FileMode) error {
	if err := unix.Fchmodat(unix.AT_FDCWD, path, uint32(mode.Perm()), unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return &os.PathError{Op: "chmod", Path: path, Err: err}
	}
	return nil
}
