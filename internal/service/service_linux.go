package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const unitName = "resecon.service"

func unitPath(user bool) string {
	if user {
		dir, err := os.UserConfigDir()
		if err != nil {
			dir = filepath.Join(os.Getenv("HOME"), ".config")
		}
		return filepath.Join(dir, "systemd", "user", unitName)
	}
	return filepath.Join("/etc/systemd/system", unitName)
}

func systemctl(user bool, args ...string) error {
	if user {
		args = append([]string{"--user"}, args...)
	}
	return run("systemctl", args...)
}

// Install は systemd に登録して起動する。
func Install(o Options) (string, error) {
	if err := checkRoot(o.User); err != nil {
		return "", err
	}
	if hasControl(o.Executable) || hasControl(o.Config) {
		return "", errors.New("the paths of the executable and the config file must not hold control characters")
	}
	unit := unitFile(o)
	path := unitPath(o.User)
	if err := writeFile(path, unit); err != nil {
		return "", err
	}
	if err := systemctl(o.User, "daemon-reload"); err != nil {
		return "", err
	}
	if err := systemctl(o.User, "enable", "--now", unitName); err != nil {
		return "", err
	}
	// 既に動いていた場合に新しい設定で起動し直す
	return path, systemctl(o.User, "restart", unitName)
}

// unitFile is the systemd unit of the daemon. The system daemon runs as root, but with only the
// capabilities it needs (network settings, the socket's group, ports below 1024) and a read-only
// system, except its config folder and /run (the socket, the record of routes to remove).
func unitFile(o Options) string {
	target := "multi-user.target"
	hardening := ""
	policy := ""
	if o.Managed {
		policy = " -managed"
	}
	if o.User {
		target = "default.target"
	} else {
		hardening = fmt.Sprintf(`UMask=0077
NoNewPrivileges=yes
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_CHOWN
ProtectSystem=strict
ReadWritePaths=%s /run
ProtectHome=yes
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallErrorNumber=EPERM
`, systemdPathQuote("-"+filepath.Dir(o.Config)))
	}
	return fmt.Sprintf(`[Unit]
Description=resecon SoftEther VPN client
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=%s daemon%s -config %s
ExecReload=/bin/kill -HUP $MAINPID
Restart=always
RestartSec=3
%s
[Install]
WantedBy=%s
`, systemdQuote(o.Executable), policy, systemdQuote(o.Config), hardening, target)
}

// systemdQuote quotes s for a unit file: a path with a space, a quote, a '%' (a specifier for
// systemd) or a '$' (an environment variable) stays one argument, as written. A control character
// cannot be written in a unit file line: Install refuses such paths.
func systemdQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(s) + `"`
}

// systemdPathQuote quotes s for a directive that takes a list of paths (ReadWritePaths): like
// systemdQuote, but '$' is kept, such directives do not expand variables.
func systemdPathQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(s) + `"`
}

// hasControl reports whether s holds a control character (a line break would start a new
// directive in the unit file).
func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f })
}

// Uninstall は systemd から外して停止する。
func Uninstall(o Options) (string, error) {
	if err := checkRoot(o.User); err != nil {
		return "", err
	}
	path := unitPath(o.User)
	systemctl(o.User, "disable", "--now", unitName)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return path, systemctl(o.User, "daemon-reload")
}

// Installed は登録済み (ユニットファイルがある) かを返す。
func Installed(user bool) bool {
	_, err := os.Stat(unitPath(user))
	return err == nil
}

// Start は登録済みのデーモンを起動する。
func Start(user bool) error { return systemctl(user, "start", unitName) }

// Managed はこのプロセスが systemd のユニット (resecon.service) として動いているかを返す。
func Managed() bool {
	b, _ := os.ReadFile("/proc/self/cgroup")
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasSuffix(line, "/"+unitName) {
			return true
		}
	}
	return false
}

// StopSelf は systemd に自分を止めてもらう (Restart=always で起動し直されないように)。
// 有効化は残すので次回起動時には動く。完了を待つと自分が止められて戻れないので --no-block にする。
func StopSelf(user bool) error {
	return systemctl(user, "--no-block", "stop", unitName)
}

// StartSystem はシステムデーモンを pkexec の認証付きで起動する (prompt は使わない)。
func StartSystem(prompt string) error {
	out, err := exec.Command("pkexec", "systemctl", "start", unitName).CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 126 { // 認証ダイアログが閉じられた
		return ErrCanceled
	}
	if err != nil {
		return fmt.Errorf("pkexec systemctl start: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// OnDemand は macOS のソケット起動用。Linux では常に false。
func OnDemand() bool { return false }

// SystemBinary is where 'resecon service install' copies the executable the root daemon runs
// (see InstallBinary).
const SystemBinary = "/usr/local/libexec/resecon/resecon"

// legacyUnit is the systemd unit secon registered.
const legacyUnit = "secon.service"

// RemoveLegacy stops, disables and removes the systemd unit secon registered (system, or the
// user's with user) and returns the unit file it removed, or "" if there was none.
func RemoveLegacy(user bool) (string, error) {
	path := filepath.Join(filepath.Dir(unitPath(user)), legacyUnit)
	if _, err := os.Stat(path); err != nil {
		return "", nil
	}
	systemctl(user, "disable", "--now", legacyUnit) // already stopped is fine
	if err := os.Remove(path); err != nil {
		return "", err
	}
	return path, systemctl(user, "daemon-reload")
}
