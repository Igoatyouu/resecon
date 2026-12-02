package update

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Igoatyouu/resecon/internal/service"
)

// CanInstall reports whether this platform installs updates itself (macOS) or only links to them.
const CanInstall = true

// bundleID is the CFBundleIdentifier every resecon.app must have.
const bundleID = "io.github.igoatyouu.resecon"

// CurrentApp returns the resecon.app the running executable belongs to ("" outside a bundle,
// such as a development build).
func CurrentApp() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	exe, _ = filepath.EvalSymlinks(exe)
	i := strings.Index(exe, ".app/Contents/MacOS/")
	if i < 0 {
		return ""
	}
	return exe[:i+len(".app")]
}

// VerifyApp checks an extracted resecon.app before it replaces the installed one: bundle id,
// version, an intact code signature, and the CLI inside reporting that version.
func VerifyApp(app, version string) error {
	plist := filepath.Join(app, "Contents", "Info.plist")
	for key, want := range map[string]string{"CFBundleIdentifier": bundleID, "CFBundleShortVersionString": version} {
		out, err := exec.Command("/usr/bin/plutil", "-extract", key, "raw", "-o", "-", plist).Output()
		if got := strings.TrimSpace(string(out)); err != nil || got != want {
			return fmt.Errorf("update: %s is %q, expected %q", key, got, want)
		}
	}
	if out, err := exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", app).CombinedOutput(); err != nil {
		return fmt.Errorf("update: code signature: %v: %s", err, strings.TrimSpace(string(out)))
	}
	out, err := exec.Command(filepath.Join(app, "Contents", "MacOS", "resecon"), "version").Output()
	if got := strings.TrimSpace(string(out)); err != nil || got != "resecon "+version {
		return fmt.Errorf("update: the new resecon reports %q, expected %q", got, "resecon "+version)
	}
	return nil
}

// Install replaces target (the installed resecon.app) with the app in the release zip zipPath, whose
// SHA-256 must be sum and whose version must be version, then registers the daemon again so it runs
// the new binary ('resecon service install' copies it to a root-owned path for the root daemon).
// That stops the daemon, so VPN connections drop. Administrator rights are asked for (with prompt)
// when the system daemon is installed or target is not the user's. A dismissed password dialog
// returns service.ErrCanceled.
//
// The app has checked the download already, but as the user: a program running as the user could
// change the files afterwards. So the script checks everything again on its own copy of the zip,
// which only it can write (only root, when it runs as root), prepares the new app in that copy and
// moves it into place with two renames: as root, it writes nothing in the folder of the app, which
// the user may be able to change (an administrator can write /Applications). The root daemon is
// registered from that copy too. The user daemon is registered by this process afterwards, as the
// user: it runs as the user anyway.
func Install(zipPath, sum, version, target, prompt string) error {
	if zipPath == "" || !digestRe.MatchString("sha256:"+sum) || target == "" || !strings.HasSuffix(target, ".app") {
		return errors.New("update: nothing to install")
	}
	system := service.Installed(false)
	script := installScript(zipPath, sum, version, target, system)
	if system || !writableByMe(target) {
		cmd := fmt.Sprintf("do shell script %s with prompt %s with administrator privileges", appleScript(script), appleScript(prompt))
		out, err := exec.Command("/usr/bin/osascript", "-e", cmd).CombinedOutput()
		if err != nil {
			if strings.Contains(string(out), "(-128)") {
				return service.ErrCanceled
			}
			return fmt.Errorf("update: %v: %s", err, strings.TrimSpace(string(out)))
		}
	} else if out, err := exec.Command("/bin/sh", "-c", script).CombinedOutput(); err != nil {
		return fmt.Errorf("update: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if !system && service.Installed(true) {
		return reinstallUserDaemon(target)
	}
	return nil
}

// reinstallUserDaemon registers the user daemon again from the new app, as this user, with the
// config file it already used.
func reinstallUserDaemon(app string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", service.Label+".plist")
	args := []string{"service", "install", "--user"}
	if out, err := exec.Command("/usr/bin/plutil", "-extract", "ProgramArguments.3", "raw", "-o", "-", plist).Output(); err == nil {
		if cfg := strings.TrimSpace(string(out)); cfg != "" {
			args = append(args, "-config", cfg)
		}
	}
	if out, err := exec.Command(filepath.Join(app, "Contents", "MacOS", "resecon"), args...).CombinedOutput(); err != nil {
		return fmt.Errorf("update: the app is updated, but registering the daemon again failed (run 'resecon service install --user'): %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// installScript checks the zip again on its own copy, prepares the new app there, swaps it in
// (restoring the old one if that fails) and, with system, registers the root daemon again from the
// checked copy with the config file it already used.
func installScript(zipPath, sum, version, target string, system bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "set -eu\nzip=%s\nsum=%s\nversion=%s\ntarget=%s\nbundle=%s\n",
		shellQuote(zipPath), shellQuote(sum), shellQuote(version), shellQuote(target), shellQuote(bundleID))
	b.WriteString(`fail() { echo "update: $1" >&2; exit 1; }
# A new directory only this user (root, with administrator rights) can write. /private/tmp is sticky,
# so no one else can rename it away, unlike a directory inside the user's own temporary folder.
stage=$(/usr/bin/mktemp -d /private/tmp/resecon-update.XXXXXX)
trap '/bin/rm -rf "$stage"' EXIT
/bin/cp "$zip" "$stage/update.zip"
[ "$(/usr/bin/shasum -a 256 "$stage/update.zip" | /usr/bin/cut -d' ' -f1)" = "$sum" ] || fail "the archive does not match its checksum"
/usr/bin/ditto -x -k "$stage/update.zip" "$stage/x"
new="$stage/x/resecon.app"
[ -d "$new" ] && [ ! -L "$new" ] || fail "the archive does not hold resecon.app"
[ "$(/usr/bin/plutil -extract CFBundleIdentifier raw -o - "$new/Contents/Info.plist")" = "$bundle" ] || fail "the archive does not hold resecon"
[ "$(/usr/bin/plutil -extract CFBundleShortVersionString raw -o - "$new/Contents/Info.plist")" = "$version" ] || fail "the archive does not hold version $version"
/usr/bin/codesign --verify --deep --strict "$new" || fail "the code signature of the new app is broken"
# The checked CLI, for registering the root daemon: the app moves out of the stage below
/bin/cp "$new/Contents/MacOS/resecon" "$stage/resecon"
if [ "$(/usr/bin/id -u)" = 0 ]; then
	# Owner set here, in the stage, before the app is moved into place. In a folder that belongs to
	# root (/Applications) the app belongs to root too, so a program running as the user cannot
	# change it; elsewhere it keeps the owner of the app it replaces.
	if [ "$(/usr/bin/stat -f %u "$(/usr/bin/dirname "$target")")" = 0 ]; then
		/usr/sbin/chown -R root:wheel "$new"
	else
		/usr/sbin/chown -R "$(/usr/bin/stat -f %u:%g "$target")" "$new"
	fi
fi
# Two renames (mv -h: a link someone put in their place is replaced, not followed)
old="$target.old-update"
/bin/rm -rf "$old"
/bin/mv -h "$target" "$old"
if ! /bin/mv -h "$new" "$target"; then /bin/mv -h "$old" "$target"; fail "the new app could not be moved into place"; fi
/bin/rm -rf "$old"
`)
	if !system {
		return b.String()
	}
	plist := "/Library/LaunchDaemons/" + service.Label + ".plist"
	fmt.Fprintf(&b, "cfg=$(/usr/bin/plutil -extract ProgramArguments.3 raw %s 2>/dev/null || true)\n", shellQuote(plist))
	b.WriteString(`if [ -n "$cfg" ]; then "$stage/resecon" service install -config "$cfg"; else "$stage/resecon" service install; fi` + "\n")
	return b.String()
}

// Relaunch opens app again once this process has quit (the GUI allows a single instance).
func Relaunch(app string) error {
	cmd := exec.Command("/bin/sh", "-c", `sleep 1; exec /usr/bin/open "$1"`, "sh", app)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// writableByMe reports whether this user can replace target without administrator rights.
func writableByMe(target string) bool {
	fi, err := os.Stat(target)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() {
		return false
	}
	return syscall.Access(filepath.Dir(target), 2 /* W_OK */) == nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func appleScript(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
