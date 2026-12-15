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
	ids := []ID{{"algo-rdv", "a:443", "H"}, {"WITBE Paris", "p:443", "H"}}
	es, err := Entries(ids)
	if err != nil || len(es) != 2 || es[0].Key != ids[0].Key() || es[1].Key != ids[1].Key() || es[1].Name != "WITBE Paris" {
		t.Fatalf("Entries = %+v, %v", es, err)
	}
	if _, err := Entries([]ID{{"same", "s", "h"}, {"same", "s", "h"}}); err == nil {
		t.Error("two profiles with the same key: want an error")
	}
}

func TestConfig(t *testing.T) {
	const exe = "/Applications/resecon.app/Contents/MacOS/resecon"
	es, _ := Entries([]ID{{"algo-rdv", "a:443", "H"}, {"evil\"\nHost *\n  ProxyCommand touch /tmp/pwned\n#", "e", "h"}})
	cfg, err := Config(exe, es)
	if err != nil {
		t.Fatal(err)
	}
	k := es[0].Key
	for _, want := range []string{
		"Match final exec \"" + exe + " route --is " + k + " '%h' '%j'\"\n    UserKnownHostsFile ~/.ssh/resecon/known_hosts_" + k + " ~/.ssh/known_hosts ~/.ssh/known_hosts2\n",
		"Match final exec \"" + exe + " route --warn '%h' '%j'\"\n",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config lacks\n%s\ngot:\n%s", want, cfg)
		}
	}
	// Other hosts keep SSH's default: no catch-all block listing the profiles' files
	if strings.Contains(cfg, "Match final all") || strings.Count(cfg, "known_hosts_"+k) != 1 {
		t.Errorf("a profile's file is used outside its block:\n%s", cfg)
	}
	// The warning block comes last and sets nothing
	if !strings.HasSuffix(cfg, "route --warn '%h' '%j'\"\n") {
		t.Error("the warning block is not last, or sets something")
	}
	// The profile name only appears quoted in a comment
	for _, line := range strings.Split(cfg, "\n") {
		l := strings.TrimSpace(line)
		f := strings.Fields(l)
		ok := l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "Match final exec \""+exe+" route --is ") ||
			strings.HasPrefix(l, "Match final exec \""+exe+" route --warn ") || len(f) > 0 && f[0] == "UserKnownHostsFile"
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
	es, _ := Entries([]ID{{"staging-rdv", "s:443", "RDV"}, {"algo-rdv", "a:443", "RDV"}})
	algo := es[1].Key
	// A fake resecon: "route --is <key> <host> <jump>" succeeds for algo, 10.9.9.9 and no jump;
	// "route --warn <host> <jump>" warns for 10.9.9.10
	exe := filepath.Join(dir, "resecon")
	os.WriteFile(exe, []byte("#!/bin/sh\n"+
		"if [ \"$2\" = --warn ]; then [ \"$3\" = 10.9.9.10 ] && echo 'resecon: ambiguous' >&2; exit 1; fi\n"+
		"[ $# = 5 ] && [ \"$1 $2 $3 $4\" = 'route --is "+algo+" 10.9.9.9' ] && [ -z \"$5\" ]\n"), 0o755)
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
	profile := home + "/.ssh/resecon/known_hosts_" + algo + " " + home + "/.ssh/known_hosts " + home + "/.ssh/known_hosts2"
	catchAll := home + "/.ssh/known_hosts " + home + "/.ssh/known_hosts2" // SSH's default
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
	// The warning reaches the terminal, and changes nothing
	out, _ := exec.Command(ssh, "-F", main, "-G", "10.9.9.10").CombinedOutput()
	if !strings.Contains(string(out), "resecon: ambiguous") || !strings.Contains(string(out), "userknownhostsfile "+catchAll+"\n") {
		t.Errorf("10.9.9.10: no warning, or not the usual known_hosts:\n%s", out)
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

func TestOrphans(t *testing.T) {
	dir := t.TempDir()
	es, _ := Entries([]ID{{"algo-rdv", "a:443", "H"}})
	for _, f := range []string{"known_hosts_" + es[0].Key, "known_hosts_algo-rdv", "config"} {
		os.WriteFile(filepath.Join(dir, f), nil, 0o600)
	}
	got := Orphans(dir, es)
	if len(got) != 1 || got[0] != filepath.Join(dir, "known_hosts_algo-rdv") {
		t.Errorf("Orphans = %v", got)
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
