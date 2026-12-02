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
// SHA-256 must be sum and whose version must be version, then registers the daemon again so the root
// daemon runs the new binary ('resecon service install' copies it to a root-owned path). That stops
// the daemon, so VPN connections drop. Administrator rights are asked for (with prompt) when the
// system daemon is installed or target is not the user's. A dismissed password dialog returns
// service.ErrCanceled.
//
// The app has checked the download already, but as the user: a program running as the user could
// change the files afterwards. So the script checks everything again on its own copy of the zip,
// which only it can write (only root, when it runs as root), installs from that copy, and registers
// the root daemon from it, never from files the user can write.
func Install(zipPath, sum, version, target, prompt string) error {
	if zipPath == "" || !digestRe.MatchString("sha256:"+sum) || target == "" || !strings.HasSuffix(target, ".app") {
		return errors.New("update: nothing to install")
	}
	system := service.Installed(false)
	user := !system && service.Installed(true)
	script := installScript(zipPath, sum, version, target, system, user)
	if system || !writableByMe(target) {
		cmd := fmt.Sprintf("do shell script %s with prompt %s with administrator privileges", appleScript(script), appleScript(prompt))
		out, err := exec.Command("/usr/bin/osascript", "-e", cmd).CombinedOutput()
		if err != nil {
			if strings.Contains(string(out), "(-128)") {
				return service.ErrCanceled
			}
			return fmt.Errorf("update: %v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if out, err := exec.Command("/bin/sh", "-c", script).CombinedOutput(); err != nil {
		return fmt.Errorf("update: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// installScript checks the zip again on its own copy, swaps the app (restoring the old one if the
// copy fails) and registers the daemon again with the config file it already used.
func installScript(zipPath, sum, version, target string, system, user bool) string {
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
[ "$(/usr/bin/plutil -extract CFBundleIdentifier raw -o - "$new/Contents/Info.plist")" = "$bundle" ] || fail "the archive does not hold resecon"
[ "$(/usr/bin/plutil -extract CFBundleShortVersionString raw -o - "$new/Contents/Info.plist")" = "$version" ] || fail "the archive does not hold version $version"
/usr/bin/codesign --verify --deep --strict "$new" || fail "the code signature of the new app is broken"
owner=$(/usr/bin/stat -f %u:%g "$target")
old="$target.old-update"
/bin/rm -rf "$old"
/bin/mv "$target" "$old"
if ! /usr/bin/ditto "$new" "$target"; then /bin/rm -rf "$target"; /bin/mv "$old" "$target"; exit 1; fi
if [ "$(/usr/bin/id -u)" = 0 ]; then
	# In a folder that belongs to root (/Applications), the app belongs to root too: a program
	# running as the user cannot change it. Elsewhere it keeps its owner.
	if [ "$(/usr/bin/stat -f %u "$(/usr/bin/dirname "$target")")" = 0 ]; then
		/usr/sbin/chown -R root:wheel "$target"
	else
		/usr/sbin/chown -R "$owner" "$target"
	fi
fi
/bin/rm -rf "$old"
`)
	if !system && !user {
		return b.String()
	}
	plist := "/Library/LaunchDaemons/" + service.Label + ".plist"
	flag := ""
	// The root daemon gets a copy of the checked binary, which only root can write. The user daemon
	// runs as the user, from the installed app (the checked copy is deleted when the script ends).
	exe := `"$new/Contents/MacOS/resecon"`
	if user {
		home, _ := os.UserHomeDir()
		plist = filepath.Join(home, "Library", "LaunchAgents", service.Label+".plist")
		flag = " --user"
		exe = `"$target/Contents/MacOS/resecon"`
	}
	fmt.Fprintf(&b, "cfg=$(/usr/bin/plutil -extract ProgramArguments.3 raw %s 2>/dev/null || true)\n", shellQuote(plist))
	fmt.Fprintf(&b, "if [ -n \"$cfg\" ]; then %s service install%s -config \"$cfg\"; else %s service install%s; fi\n", exe, flag, exe, flag)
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
