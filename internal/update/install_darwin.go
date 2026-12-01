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

// Install replaces target (the installed resecon.app) with newApp, then registers the daemon again
// so the root daemon runs the new binary ('resecon service install' copies it to a root-owned
// path). That stops the daemon, so VPN connections drop. Administrator rights are asked for (with
// prompt) when the system daemon is installed or target is not the user's. A dismissed password
// dialog returns service.ErrCanceled.
func Install(newApp, target, prompt string) error {
	if newApp == "" || target == "" || !strings.HasSuffix(target, ".app") {
		return errors.New("update: nothing to install")
	}
	system := service.Installed(false)
	user := !system && service.Installed(true)
	script := installScript(newApp, target, system, user)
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

// installScript swaps the app (restoring the old one if the copy fails, keeping its owner) and
// registers the daemon again with the config file it already used.
func installScript(newApp, target string, system, user bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "set -e\nnew=%s\ntarget=%s\nold=\"$target.old-update\"\n", shellQuote(newApp), shellQuote(target))
	b.WriteString(`[ -f "$new/Contents/Info.plist" ]
owner=$(/usr/bin/stat -f %u:%g "$target")
rm -rf "$old"
mv "$target" "$old"
if ! /usr/bin/ditto "$new" "$target"; then rm -rf "$target"; mv "$old" "$target"; exit 1; fi
if [ "$(id -u)" = 0 ]; then /usr/sbin/chown -R "$owner" "$target"; fi
rm -rf "$old"
`)
	if !system && !user {
		return b.String()
	}
	plist := "/Library/LaunchDaemons/" + service.Label + ".plist"
	flag := ""
	if user {
		home, _ := os.UserHomeDir()
		plist = filepath.Join(home, "Library", "LaunchAgents", service.Label+".plist")
		flag = " --user"
	}
	fmt.Fprintf(&b, "cfg=$(/usr/bin/plutil -extract ProgramArguments.3 raw %s 2>/dev/null || true)\n", shellQuote(plist))
	fmt.Fprintf(&b, "if [ -n \"$cfg\" ]; then \"$target/Contents/MacOS/resecon\" service install%s -config \"$cfg\"; else \"$target/Contents/MacOS/resecon\" service install%s; fi\n", flag, flag)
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
