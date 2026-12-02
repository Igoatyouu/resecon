package api

import (
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// chmodNoFollow changes the mode of path itself, which must not be a link. Linux cannot change
// the mode of a link: path is opened without following a link, then changed through that handle.
func chmodNoFollow(path string, mode os.FileMode) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return fmt.Errorf("%s is a link", path)
	}
	// /proc/self/fd/N names the opened file, not what path names now
	return os.Chmod("/proc/self/fd/"+strconv.Itoa(fd), mode)
}
