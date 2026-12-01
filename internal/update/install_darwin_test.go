package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func mkApp(t *testing.T, dir, marker string) string {
	t.Helper()
	app := filepath.Join(dir, "resecon.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(marker), 0o644)
	return app
}

func TestInstallScriptSwapsTheApp(t *testing.T) {
	root := t.TempDir()
	// A quote in the path must not break out of the shell quoting
	target := mkApp(t, filepath.Join(root, "Appl'ications"), "old")
	newApp := mkApp(t, filepath.Join(root, "new"), "new")
	out, err := exec.Command("/bin/sh", "-c", installScript(newApp, target, false, false)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(target, "Contents", "Info.plist")); string(b) != "new" {
		t.Errorf("target has %q, want the new app", b)
	}
	if _, err := os.Stat(target + ".old-update"); err == nil {
		t.Error("the old app was left behind")
	}
}

func TestInstallScriptRegistersTheDaemonAgain(t *testing.T) {
	s := installScript("/tmp/new/resecon.app", "/Applications/resecon.app", true, false)
	for _, want := range []string{
		"/Library/LaunchDaemons/io.github.igoatyouu.resecon.plist",
		`"$target/Contents/MacOS/resecon" service install -config "$cfg"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %s:\n%s", want, s)
		}
	}
	if s := installScript("/a", "/b.app", false, true); !strings.Contains(s, "service install --user") {
		t.Errorf("user service not registered again:\n%s", s)
	}
	if s := installScript("/a", "/b.app", false, false); strings.Contains(s, "service install") {
		t.Errorf("no service installed, but the script registers one:\n%s", s)
	}
}
