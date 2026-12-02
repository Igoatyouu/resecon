//go:build darwin || linux

package service

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckRootOnlyPath(t *testing.T) {
	// System files: root's, all the way up
	for _, p := range []string{"/usr/bin/true", "/usr/bin", "/usr/bin/no-such-file-resecon"} {
		if err := CheckRootOnly(p); err != nil {
			t.Errorf("CheckRootOnly(%s) = %v", p, err)
		}
	}
	if os.Geteuid() == 0 {
		t.Skip("the rest needs files that do not belong to root")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, file, filepath.Join(dir, "missing.toml")} {
		if err := CheckRootOnly(p); err == nil {
			t.Errorf("CheckRootOnly(%s) accepted a path this user owns", p)
		}
	}
	// A link from a root path to a user's file is followed
	link := filepath.Join(dir, "link")
	if err := os.Symlink("/usr/bin/true", link); err != nil {
		t.Fatal(err)
	}
	if err := CheckRootOnly(link); err == nil {
		t.Error("a link in a directory this user owns was accepted")
	}
}
