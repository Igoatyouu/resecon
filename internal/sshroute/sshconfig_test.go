package sshroute

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEntries(t *testing.T) {
	es, err := Entries([]string{"algo-rdv", "WITBE Paris"})
	if err != nil || len(es) != 2 || es[0].Key != "algo-rdv" || es[1].Key != Key("WITBE Paris") {
		t.Fatalf("Entries = %+v, %v", es, err)
	}
	if _, err := Entries([]string{"same", "same"}); err == nil {
		t.Error("two profiles with the same key: want an error")
	}
}

func TestConfig(t *testing.T) {
	const exe = "/Applications/resecon.app/Contents/MacOS/resecon"
	es, _ := Entries([]string{"algo-rdv", "evil\"\nHost *\n  ProxyCommand touch /tmp/pwned\n#"})
	cfg, err := Config(exe, es)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Match final exec \"" + exe + " route --is algo-rdv '%h' '%j'\"\n    UserKnownHostsFile ~/.ssh/resecon/known_hosts_algo-rdv ~/.ssh/known_hosts ~/.ssh/known_hosts2\n",
		"Match final all\n    UserKnownHostsFile ~/.ssh/known_hosts ~/.ssh/known_hosts2 ~/.ssh/resecon/known_hosts_algo-rdv ~/.ssh/resecon/known_hosts_" + es[1].Key + "\n",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config lacks\n%s\ngot:\n%s", want, cfg)
		}
	}
	// The catch-all block comes last: SSH keeps the first value
	if strings.Index(cfg, "Match final all") < strings.LastIndex(cfg, "Match final exec") {
		t.Error("Match final all is not last")
	}
	// The profile name only appears quoted in a comment
	for _, line := range strings.Split(cfg, "\n") {
		l := strings.TrimSpace(line)
		f := strings.Fields(l)
		ok := l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "Match final exec \""+exe+" route --is ") ||
			l == "Match final all" || len(f) > 0 && f[0] == "UserKnownHostsFile"
		if !ok {
			t.Errorf("unexpected line %q", line)
		}
		if len(f) > 0 && (strings.EqualFold(f[0], "host") || strings.EqualFold(f[0], "proxycommand")) {
			t.Errorf("profile name escaped its comment: %q", line)
		}
	}
	for _, exe := range []string{"/My Apps/resecon", "/x/'resecon", "/x/re%hsecon", "/x/$(id)", "relative/resecon", "/x/\nresecon", "/x/re\"secon"} {
		if _, err := Config(exe, es); err == nil {
			t.Errorf("Config(%q): want an error", exe)
		}
	}
	if _, err := Config(exe, []Entry{{Name: "x", Key: "../x"}}); err == nil {
		t.Error("invalid key: want an error")
	}
	if cfg, _ := Config(exe, nil); strings.Contains(cfg, "\nMatch") {
		t.Error("no profile: want no Match block")
	}
}

func sshForTest(t *testing.T) string {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("no ssh")
	}
	if err := Probe(context.Background(), ssh); err != nil {
		t.Skipf("ssh not usable: %v", err)
	}
	return ssh
}

// TestConfigWithSSH checks that OpenSSH reads the config as meant: the profile whose command
// succeeds gives the known_hosts files, the Match is evaluated with the final host name (after a
// Host alias), a ProxyJump connection and other hosts get the catch-all block.
func TestConfigWithSSH(t *testing.T) {
	ssh := sshForTest(t)
	dir := t.TempDir()
	if !safePath.MatchString(dir) {
		t.Skip("temporary folder path needs quoting")
	}
	// A fake resecon: "route --is <key> <host> <jump>" succeeds for algo-rdv, 10.9.9.9 and no jump
	exe := filepath.Join(dir, "resecon")
	os.WriteFile(exe, []byte("#!/bin/sh\n[ $# = 5 ] && [ \"$1 $2 $3 $4\" = 'route --is algo-rdv 10.9.9.9' ] && [ -z \"$5\" ]\n"), 0o755)
	es, _ := Entries([]string{"staging-rdv", "algo-rdv"})
	cfg, err := Config(exe, es)
	if err != nil {
		t.Fatal(err)
	}
	inc := filepath.Join(dir, "resecon.conf")
	os.WriteFile(inc, []byte(cfg), 0o600)
	main := filepath.Join(dir, "config")
	os.WriteFile(main, []byte("Include "+inc+"\nHost alias108\n    HostName 10.9.9.9\nHost viajump\n    HostName 10.9.9.9\n    ProxyJump bastion\nHost *\n    ServerAliveInterval 30\n"), 0o600)
	knownHosts := func(args ...string) string {
		out, err := exec.Command(ssh, append([]string{"-F", main, "-G"}, args...)...).Output()
		if err != nil {
			t.Fatalf("ssh -G %v: %v", args, err)
		}
		for _, l := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(l, "userknownhostsfile "); ok {
				return v
			}
		}
		return ""
	}
	home, _ := os.UserHomeDir()
	profile := home + "/.ssh/resecon/known_hosts_algo-rdv " + home + "/.ssh/known_hosts " + home + "/.ssh/known_hosts2"
	catchAll := home + "/.ssh/known_hosts " + home + "/.ssh/known_hosts2 " + home + "/.ssh/resecon/known_hosts_staging-rdv " + home + "/.ssh/resecon/known_hosts_algo-rdv"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"10.9.9.9"}, profile},
		{[]string{"alias108"}, profile},
		{[]string{"viajump"}, catchAll},
		{[]string{"-J", "bastion", "10.9.9.9"}, catchAll},
		{[]string{"10.1.1.1"}, catchAll},
	} {
		if got := knownHosts(tc.args...); got != tc.want {
			t.Errorf("%v: known_hosts %q, want %q", tc.args, got, tc.want)
		}
	}
	// A host name with shell characters never reaches the shell
	marker := filepath.Join(dir, "pwned")
	exec.Command(ssh, "-F", main, "-G", "a'$(touch "+marker+")'").Run()
	exec.Command(ssh, "-F", main, "-G", "a`touch "+marker+"`").Run()
	exec.Command(ssh, "-F", main, "-G", "-J", "b'$(touch "+marker+")'", "10.9.9.9").Run()
	if _, err := os.Stat(marker); err == nil {
		t.Error("a host name ran a command")
	}
}

func TestProbe(t *testing.T) {
	sshForTest(t) // the real ssh passes

	dir := t.TempDir()
	fake := func(name, script string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755)
		return p
	}
	// An old ssh that does not know Match final
	old := fake("old", "echo \"config line 1: Unsupported Match attribute final\" >&2; exit 255\n")
	if err := Probe(context.Background(), old); err == nil {
		t.Error("old ssh: want an error")
	}
	// An ssh that reads the config but lets a quote through
	unsafe := fake("unsafe", "echo 'userknownhostsfile /nonexistent/c'\n")
	if err := Probe(context.Background(), unsafe); err == nil {
		t.Error("ssh accepting quotes: want an error")
	}
	if err := Probe(context.Background(), filepath.Join(dir, "missing")); err == nil {
		t.Error("missing ssh: want an error")
	}
}

func TestCheckExecutable(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good")
	os.Mkdir(good, 0o755)
	exe := filepath.Join(good, "resecon")
	os.WriteFile(exe, []byte("x"), 0o755)
	if err := CheckExecutable(exe); err != nil {
		t.Errorf("own folder: %v", err)
	}
	// A folder others can write to, or a link from a good folder to a file there: refused
	bad := filepath.Join(dir, "bad")
	os.Mkdir(bad, 0o755)
	os.Chmod(bad, 0o777)
	badExe := filepath.Join(bad, "resecon")
	os.WriteFile(badExe, []byte("x"), 0o755)
	if err := CheckExecutable(badExe); err == nil {
		t.Error("folder writable by others: want an error")
	}
	link := filepath.Join(good, "link")
	os.Symlink(badExe, link)
	if err := CheckExecutable(link); err == nil {
		t.Error("link to a replaceable file: want an error")
	}
	// The file itself writable by others
	os.Chmod(exe, 0o757)
	if err := CheckExecutable(exe); err == nil {
		t.Error("file writable by others: want an error")
	}
	os.Chmod(exe, 0o755)
	// A sticky folder writable by everyone, like /tmp, is fine
	sticky := filepath.Join(dir, "sticky")
	os.Mkdir(sticky, 0o755)
	os.Chmod(sticky, os.ModeSticky|0o777)
	stickyExe := filepath.Join(sticky, "resecon")
	os.WriteFile(stickyExe, []byte("x"), 0o755)
	if err := CheckExecutable(stickyExe); err != nil {
		t.Errorf("sticky folder: %v", err)
	}
}

func TestOverrides(t *testing.T) {
	cfg := "Host *\n  UserKnownHostsFile /tmp/kh\n# UserKnownHostsFile /no\n  userknownhostsfile=/x\nHostName y\nUpdateHostKeys no\n  UpdateHostKeys ask\nUpdateHostKeys=yes\n"
	got := Overrides(cfg)
	want := []string{"UserKnownHostsFile /tmp/kh", "userknownhostsfile=/x", "UpdateHostKeys ask", "UpdateHostKeys=yes"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Overrides = %q, want %q", got, want)
	}
}

func TestIncludes(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".ssh", "config.d"), 0o700)
	for _, f := range []string{".ssh/config.d/a", ".ssh/config.d/b", ".ssh/other", "abs"} {
		os.WriteFile(filepath.Join(home, f), nil, 0o600)
	}
	cfg := "Include config.d/*\n# Include nothing\nInclude ~/.ssh/other \"" + filepath.Join(home, "abs") + "\" ~/.ssh/missing\n"
	got := Includes(cfg, home)
	want := []string{filepath.Join(home, ".ssh/config.d/a"), filepath.Join(home, ".ssh/config.d/b"), filepath.Join(home, ".ssh/other"), filepath.Join(home, "abs")}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Includes = %q, want %q", got, want)
	}
}

func TestWrite(t *testing.T) {
	home := t.TempDir()
	path, err := Write(home, "# test\n")
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(home, ".ssh", "resecon", "config") {
		t.Errorf("path %s", path)
	}
	for p, mode := range map[string]os.FileMode{filepath.Join(home, ".ssh"): 0o700, filepath.Join(home, ".ssh", "resecon"): 0o700, path: 0o600} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: mode %v, want %v (%v)", p, fi.Mode().Perm(), mode, err)
		}
	}

	// A link in place of the config is replaced, not followed
	target := filepath.Join(home, "victim")
	os.WriteFile(target, []byte("keep"), 0o600)
	os.Remove(path)
	os.Symlink(target, path)
	if _, err := Write(home, "# new\n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Error("Write followed a link")
	}
	if fi, _ := os.Lstat(path); fi.Mode()&os.ModeSymlink != 0 {
		t.Error("the config is still a link")
	}
	// No temporary file left
	if m, _ := filepath.Glob(filepath.Join(home, ".ssh", "resecon", ".config-*")); len(m) != 0 {
		t.Errorf("left %v", m)
	}

	// ~/.ssh/resecon as a link, or writable by others: refused
	home2 := t.TempDir()
	os.Mkdir(filepath.Join(home2, ".ssh"), 0o700)
	os.Mkdir(filepath.Join(home2, "elsewhere"), 0o700)
	os.Symlink(filepath.Join(home2, "elsewhere"), filepath.Join(home2, ".ssh", "resecon"))
	if _, err := Write(home2, "x"); err == nil {
		t.Error("~/.ssh/resecon is a link: want an error")
	}
	home3 := t.TempDir()
	os.MkdirAll(filepath.Join(home3, ".ssh", "resecon"), 0o700)
	os.Chmod(filepath.Join(home3, ".ssh", "resecon"), 0o777)
	if _, err := Write(home3, "x"); err == nil {
		t.Error("~/.ssh/resecon writable by others: want an error")
	}
	// ~/.ssh as a link to the user's own folder is allowed
	home4 := t.TempDir()
	os.Mkdir(filepath.Join(home4, "dotfiles-ssh"), 0o700)
	os.Symlink(filepath.Join(home4, "dotfiles-ssh"), filepath.Join(home4, ".ssh"))
	if _, err := Write(home4, "x"); err != nil {
		t.Errorf("~/.ssh as a link: %v", err)
	}
}

func TestIncludeState(t *testing.T) {
	for cfg, want := range map[string][2]bool{
		"": {false, false},
		"Include ~/.ssh/resecon/config\nHost x\n":        {true, false},
		"# c\n\ninclude=resecon/config\nHost *\n":        {true, false},
		"Host x\n  Include ~/.ssh/resecon/config\n":      {true, true},
		"Match all\nInclude \"~/.ssh/resecon/config\"\n": {true, true},
		"Include ~/.ssh/other\nHost x\n":                 {false, false},
		"# Include ~/.ssh/resecon/config\n":              {false, false},
		"Include /Users/me/.ssh/resecon/config\n":        {true, false},
	} {
		inc, mis := IncludeState(cfg)
		if inc != want[0] || mis != want[1] {
			t.Errorf("IncludeState(%q) = %v, %v; want %v", cfg, inc, mis, want)
		}
	}
}
