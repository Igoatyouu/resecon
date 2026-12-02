package update

import (
	"crypto/sha256"
	"encoding/hex"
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

// releaseZip builds a release-like zip: an ad hoc signed resecon.app of version, with bundle id
// bundle. It returns the zip and its SHA-256.
func releaseZip(t *testing.T, bundle, version string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	app := filepath.Join(dir, "resecon.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + bundle + `</string>
<key>CFBundleShortVersionString</key><string>` + version + `</string>
<key>CFBundleExecutable</key><string>resecon</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "resecon"), bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Zipped like the release workflow does (Info-ZIP, links kept, no extra attributes)
	for _, c := range [][]string{
		{"/usr/bin/codesign", "--force", "--sign", "-", app},
		{"/usr/bin/zip", "-q", "-r", "-y", "-X", "r.zip", "resecon.app"},
	} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "r.zip"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return filepath.Join(dir, "r.zip"), hex.EncodeToString(sum[:])
}

func runInstallScript(t *testing.T, zip, sum, version, target string) error {
	t.Helper()
	out, err := exec.Command("/bin/sh", "-c", installScript(zip, sum, version, target, false)).CombinedOutput()
	if err != nil {
		t.Logf("script: %v: %s", err, out)
	}
	return err
}

func plistVersion(t *testing.T, app string) string {
	t.Helper()
	out, _ := exec.Command("/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist")).Output()
	return strings.TrimSpace(string(out))
}

func TestInstallScriptSwapsTheApp(t *testing.T) {
	zip, sum := releaseZip(t, bundleID, "9.9.9")
	// A quote in the path must not break out of the shell quoting
	target := mkApp(t, filepath.Join(t.TempDir(), "Appl'ications"), "old")
	if err := runInstallScript(t, zip, sum, "9.9.9", target); err != nil {
		t.Fatal(err)
	}
	if v := plistVersion(t, target); v != "9.9.9" {
		t.Errorf("installed version %q, want 9.9.9", v)
	}
	// The script then runs the new resecon (service install): it must still be executable
	if fi, err := os.Stat(filepath.Join(target, "Contents", "MacOS", "resecon")); err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("installed binary not executable: %v %v", fi, err)
	}
	if _, err := os.Stat(target + ".old-update"); err == nil {
		t.Error("the old app was left behind")
	}
}

// Each check is made again by the script itself, on its own copy of the archive: when it runs as
// root, files a program of the user could have changed after the app checked them are not trusted.
func TestInstallScriptChecksTheArchiveAgain(t *testing.T) {
	zip, sum := releaseZip(t, bundleID, "9.9.9")
	otherZip, otherSum := releaseZip(t, "com.example.other", "9.9.9")
	for name, c := range map[string]struct{ zip, sum, version string }{
		"modified archive": {zip, strings.Repeat("00", 32), "9.9.9"},
		"another version":  {zip, sum, "1.0.0"},
		"another app":      {otherZip, otherSum, "9.9.9"},
	} {
		target := mkApp(t, t.TempDir(), "old")
		if err := runInstallScript(t, c.zip, c.sum, c.version, target); err == nil {
			t.Errorf("%s: installed", name)
		}
		if b, _ := os.ReadFile(filepath.Join(target, "Contents", "Info.plist")); string(b) != "old" {
			t.Errorf("%s: the installed app was replaced", name)
		}
	}
}

func TestInstallScriptRegistersTheDaemonAgain(t *testing.T) {
	s := installScript("/tmp/u.zip", strings.Repeat("ab", 32), "1.0.0", "/Applications/resecon.app", true)
	for _, want := range []string{
		"/Library/LaunchDaemons/io.github.igoatyouu.resecon.plist",
		// The root daemon's binary is copied from the checked copy, which only root can write,
		// not from the installed app
		`/bin/cp "$new/Contents/MacOS/resecon" "$stage/resecon"`,
		`"$stage/resecon" service install -config "$cfg"`,
		"/usr/bin/mktemp -d /private/tmp/resecon-update.",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %s:\n%s", want, s)
		}
	}
	// The user daemon is registered by the app, as the user (never by a script that may run as root)
	if s := installScript("/a.zip", "ab", "1.0.0", "/b.app", false); strings.Contains(s, "service install") {
		t.Errorf("no system daemon, but the script registers one:\n%s", s)
	}
}

// As root, the script writes nothing in the app's folder, which the user may be able to change:
// the app is prepared in the stage and renamed into place, and a link left in its place is
// replaced, not followed.
func TestInstallScriptReplacesALinkInsteadOfFollowingIt(t *testing.T) {
	zip, sum := releaseZip(t, bundleID, "9.9.9")
	dir := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "resecon.app")
	if err := os.Symlink(elsewhere, target); err != nil {
		t.Fatal(err)
	}
	if err := runInstallScript(t, zip, sum, "9.9.9", target); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(target); err != nil || !fi.IsDir() {
		t.Errorf("target is not the new app: %v %v", fi, err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("the script wrote through the link: %v", entries)
	}
}
