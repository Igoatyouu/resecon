package sshroute

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Igoatyouu/resecon/internal/i18n"
)

// IncludeLine is the line that loads the config Write writes, at the top of ~/.ssh/config.
const IncludeLine = "Include ~/.ssh/resecon/config"

// Entry is a profile of the SSH config.
type Entry struct {
	Name string
	Key  string
}

// Entries gives each profile its key, and refuses two profiles with the same key: they would
// share their known_hosts file.
func Entries(ids []ID) ([]Entry, error) {
	var out []Entry
	seen := map[string]string{}
	for _, id := range ids {
		k := id.Key()
		if other, ok := seen[k]; ok {
			return nil, i18n.Errorf("sshcfg.sameKey", other, id.Name, k)
		}
		seen[k] = id.Name
		out = append(out, Entry{Name: id.Name, Key: k})
	}
	return out, nil
}

// Orphans returns the known_hosts files in dir (~/.ssh/resecon) that no profile of es uses any
// more: a profile removed, renamed, or moved to another server or hub.
func Orphans(dir string, es []Entry) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "known_hosts_*"))
	var out []string
	for _, f := range m {
		k := strings.TrimPrefix(filepath.Base(f), "known_hosts_")
		if !slices.ContainsFunc(es, func(e Entry) bool { return e.Key == k }) {
			out = append(out, f)
		}
	}
	return out
}

// safePath is a path that needs no quoting in a shell, in the SSH config, or in its tokens (%).
var safePath = regexp.MustCompile(`^/[A-Za-z0-9/._+-]+$`)

// usualKnownHosts are the files SSH uses when UserKnownHostsFile is not set.
const usualKnownHosts = "~/.ssh/known_hosts ~/.ssh/known_hosts2"

// Config returns the SSH config for the profiles. For each, a Match block applies when 'exe route
// --is <key> <host> <jump>' says the host is reached through that profile's VPN: SSH then compares
// the host key with the profile's own file, then the usual known_hosts. A new key goes to the
// profile's file (the first one). The usual files stay in the list, so that a key pinned there
// before, such as GitHub's, still stops a connection that a hub sends to another machine. Every
// other host gets the usual files only, as without resecon: when resecon cannot tell which VPN
// reaches a host, no VPN's keys count for it. The last block, which sets nothing, runs 'exe route
// --warn <host> <jump>', which says on the terminal why a host in a profile's networks gets no
// profile (see Ambiguity).
//
// UpdateHostKeys stays off, as SSH sets it when UserKnownHostsFile is set: with several files, the
// keys it learns go to the first one and the host's lines are removed from the others, which
// would delete a key pinned through another VPN for the same address (see Overrides).
//
// SSH runs the commands with the user's shell. The key and exe hold no character a shell reads
// (exe is refused otherwise), and %h and %j are quoted: an SSH that passes Probe refuses host
// names with quotes or other shell characters, and the quotes keep a shell from expanding '*'.
// The profile name, which may hold anything, only appears quoted in a comment.
func Config(exe string, es []Entry) (string, error) {
	if !safePath.MatchString(exe) {
		return "", i18n.Errorf("sshcfg.exePath", exe)
	}
	var b strings.Builder
	b.WriteString(`# Written by 'resecon ssh-config'. Run it again after adding, renaming or removing a profile.
#
# Each resecon profile in nic mode has its own known_hosts file, for the hosts reached through
# that profile's VPN, so that machines of two VPNs with the same address do not clash. SSH still
# checks every host key, also against the usual known_hosts. Other hosts use the usual
# known_hosts only.
#
# Load this file at the top of ~/.ssh/config, before any Host or Match line:
#   ` + IncludeLine + "\n")
	for _, e := range es {
		if !ValidKey(e.Key) {
			return "", fmt.Errorf("invalid key %q", e.Key)
		}
		file := "~/.ssh/resecon/known_hosts_" + e.Key
		fmt.Fprintf(&b, "\n# Profile %s\nMatch final exec \"%s route --is %s '%%h' '%%j'\"\n    UserKnownHostsFile %s %s\n",
			strconv.QuoteToASCII(e.Name), exe, e.Key, file, usualKnownHosts)
	}
	if len(es) > 0 {
		fmt.Fprintf(&b, "\n# Other hosts keep the usual known_hosts. This only warns when a host is in a profile's\n# networks but resecon cannot tell which VPN reaches it; it sets nothing.\nMatch final exec \"%s route --warn '%%h' '%%j'\"\n", exe)
	}
	return b.String(), nil
}

// Probe checks that the ssh program at path reads the config Config writes (OpenSSH 9.6 or later:
// Match final, the %j token) and refuses a host name with a quote. Before 9.6, a host name given
// to ssh, by a git URL for example, could hold shell characters that reach the shell of a Match
// exec (CVE-2023-51385). Probing the behaviour rather than the version accepts distributions that
// backported the fix.
func Probe(ctx context.Context, path string) error {
	dir, err := os.MkdirTemp("", "resecon-ssh-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cfg := filepath.Join(dir, "config")
	probe := "Match final exec \"false '%h' '%j'\"\n    UserKnownHostsFile /nonexistent/a /nonexistent/b\nMatch final all\n    UserKnownHostsFile /nonexistent/c\n"
	if err := os.WriteFile(cfg, []byte(probe), 0o600); err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, path, "-F", cfg, "-G", "probe.example").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "userknownhostsfile /nonexistent/c") {
		return i18n.Errorf("sshcfg.sshUnusable", firstLine(out, err))
	}
	out, err = exec.CommandContext(ctx, path, "-F", cfg, "-G", "probe'example").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "invalid characters") {
		return i18n.Errorf("sshcfg.sshUnsafe")
	}
	return nil
}

func firstLine(out []byte, err error) string {
	if l, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); l != "" {
		return l
	}
	if err != nil {
		return err.Error()
	}
	return "unexpected output"
}

// CheckExecutable checks that no one but the user and root can replace the resecon at exe, which
// SSH would run at each connection: the file and every folder above it (through links too) belong
// to the user or root, and others cannot write to them. A folder others can write to is accepted
// with the sticky bit (/tmp), where they cannot replace what they do not own; one its group can
// write to is accepted for the groups of root (wheel) and, on macOS, admin (/Applications), whose
// members can become root anyway.
func CheckExecutable(exe string) error {
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	for _, p := range []string{exe, real} {
		for d := p; ; d = filepath.Dir(d) {
			fi, err := os.Lstat(d)
			if err != nil {
				return err
			}
			if !trustedEntry(fi) {
				return i18n.Errorf("sshcfg.exeUnsafe", exe, d)
			}
			if d == "/" || d == "." {
				break
			}
		}
	}
	return nil
}

func trustedEntry(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	if uid := int(st.Uid); uid != 0 && uid != os.Getuid() {
		return false
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return true // what matters is who can replace it: the folder holding it
	}
	if fi.IsDir() && fi.Mode()&fs.ModeSticky != 0 {
		return true // others can add files, not replace this user's or root's
	}
	perm := fi.Mode().Perm()
	if perm&0o002 != 0 {
		return false
	}
	if perm&0o020 != 0 && st.Gid != 0 && !(runtime.GOOS == "darwin" && st.Gid == 80) {
		return false
	}
	return true
}

// Overrides returns the lines of an SSH config that defeat the resecon config: UserKnownHostsFile,
// since SSH keeps the first value it finds and the resecon blocks only apply at the end (Match
// final), and UpdateHostKeys yes or ask, which removes a host's lines from every known_hosts file
// but the first, such as the key another VPN's machine with the same address has there.
func Overrides(sshConfig string) []string {
	var out []string
	for _, line := range strings.Split(sshConfig, "\n") {
		f := sshFields(line)
		switch {
		case len(f) == 0:
		case strings.EqualFold(f[0], "UserKnownHostsFile"):
			out = append(out, strings.TrimSpace(line))
		case strings.EqualFold(f[0], "UpdateHostKeys") && len(f) > 1 && !strings.EqualFold(f[1], "no"):
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

// Includes returns the files an SSH config loads with Include, relative paths being in ~/.ssh.
func Includes(sshConfig, home string) []string {
	var out []string
	for _, line := range strings.Split(sshConfig, "\n") {
		f := sshFields(line)
		if len(f) < 2 || !strings.EqualFold(f[0], "Include") {
			continue
		}
		for _, arg := range f[1:] {
			arg = strings.Trim(arg, `"`)
			switch {
			case strings.HasPrefix(arg, "~/"):
				arg = filepath.Join(home, arg[2:])
			case !filepath.IsAbs(arg):
				arg = filepath.Join(home, ".ssh", arg)
			}
			m, _ := filepath.Glob(arg)
			out = append(out, m...)
		}
	}
	return out
}

// sshFields splits a line of an SSH config into its keyword and arguments ("Key=value" too); a
// comment gives none.
func sshFields(line string) []string {
	f := strings.FieldsFunc(strings.TrimSpace(line), func(r rune) bool { return r == ' ' || r == '\t' || r == '=' })
	if len(f) > 0 && strings.HasPrefix(f[0], "#") {
		return nil
	}
	return f
}

// Write writes the SSH config into ~/.ssh/resecon/config, creating the folder (only its owner can
// open it), and returns the file's path. The file is replaced through a new file, never written
// through a link. home is the user's home folder.
func Write(home, content string) (string, error) {
	sshDir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(sshDir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	// ~/.ssh may be a link (dotfiles), as SSH allows
	if err := checkDir(sshDir, true); err != nil {
		return "", err
	}
	dir := filepath.Join(sshDir, "resecon")
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	if err := checkDir(dir, false); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".config-*") // mode 0600
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // after the rename, nothing is there any more
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "config")
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// checkDir checks that path is a folder of the user that no one else can write to: SSH reads the
// config and known_hosts files in it. A link is refused unless follow is set.
func checkDir(path string, follow bool) error {
	fi, err := os.Lstat(path)
	if err == nil && follow && fi.Mode()&fs.ModeSymlink != 0 {
		fi, err = os.Stat(path)
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return i18n.Errorf("sshcfg.notDir", path)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return i18n.Errorf("sshcfg.notOwner", path)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return i18n.Errorf("sshcfg.writable", path)
	}
	return nil
}

// IncludeState reads the user's ~/.ssh/config: whether it loads the file Write writes, and whether
// that Include comes after a Host or Match line, where it would only apply to that block's hosts.
func IncludeState(sshConfig string) (included, misplaced bool) {
	inBlock := false
	for _, line := range strings.Split(sshConfig, "\n") {
		f := sshFields(line)
		if len(f) == 0 {
			continue
		}
		switch strings.ToLower(f[0]) {
		case "host", "match":
			inBlock = true
		case "include":
			for _, arg := range f[1:] {
				arg = strings.Trim(arg, `"`)
				if arg == "resecon/config" || strings.HasSuffix(arg, "/.ssh/resecon/config") {
					if !included {
						included, misplaced = true, inBlock
					}
				}
			}
		}
	}
	return included, misplaced
}
