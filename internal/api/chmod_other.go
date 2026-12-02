//go:build !darwin && !linux

package api

import "os"

func chmodNoFollow(path string, mode os.FileMode) error { return os.Chmod(path, mode) }
