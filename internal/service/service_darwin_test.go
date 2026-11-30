package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemPlistIsOnDemand(t *testing.T) {
	p := systemPlist("/Applications/secon.app/Contents/MacOS/secon", "/etc/secon/config.toml", "/var/log/secon.log", 80)
	for _, want := range []string{
		"<key>Sockets</key>",
		"<key>Listeners</key>",
		"<string>/var/run/secon.sock</string>",
		"<key>SockPathMode</key><integer>432</integer>",
		"<key>SockPathOwner</key><integer>0</integer>",
		"<key>SockPathGroup</key><integer>80</integer>",
		"<string>/Applications/secon.app/Contents/MacOS/secon</string>",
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
	f := filepath.Join(t.TempDir(), "secon.plist")
	if err := os.WriteFile(f, []byte(p), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("plutil", "-lint", f).CombinedOutput(); err != nil {
		t.Fatalf("plutil: %v: %s", err, out)
	}
}
