package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemPlistIsOnDemand(t *testing.T) {
	p := systemPlist("/Applications/resecon.app/Contents/MacOS/resecon", "/etc/resecon/config.toml", "/var/log/resecon.log", 80, false)
	for _, want := range []string{
		"<key>Sockets</key>",
		"<key>Listeners</key>",
		"<string>/var/run/resecon.sock</string>",
		"<key>SockPathMode</key><integer>432</integer>",
		"<key>SockPathOwner</key><integer>0</integer>",
		"<key>SockPathGroup</key><integer>80</integer>",
		"<string>/Applications/resecon.app/Contents/MacOS/resecon</string>",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %s", want)
		}
	}
	for _, bad := range []string{"RunAtLoad", "KeepAlive"} {
		if strings.Contains(p, bad) {
			t.Errorf("plist must not contain %s (the daemon starts on demand)", bad)
		}
	}
	f := filepath.Join(t.TempDir(), "resecon.plist")
	if err := os.WriteFile(f, []byte(p), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("plutil", "-lint", f).CombinedOutput(); err != nil {
		t.Fatalf("plutil: %v: %s", err, out)
	}
}

func TestCheckRootOnly(t *testing.T) {
	if err := checkRootOnly("/usr/bin"); err != nil {
		t.Errorf("/usr/bin: %v", err)
	}
	// The test runs as a normal user, so its temp dir is not root-owned
	if os.Geteuid() != 0 {
		if err := checkRootOnly(t.TempDir()); err == nil {
			t.Error("a user-owned directory must be refused")
		}
	}
}

func TestManagedPlistRequiresPolicy(t *testing.T) {
	for _, managed := range []bool{false, true} {
		if strings.Contains(systemPlist("exe", "conf", "log", 80, managed), "<string>-managed</string>") != managed {
			t.Errorf("startup policy mismatch: %v", managed)
		}
	}
}
