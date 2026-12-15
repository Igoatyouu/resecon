package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/service"
	"github.com/Igoatyouu/resecon/internal/sshroute"
)

// runRoute shows which profile reaches a host. With --is <key> <host> [<jump>], it says nothing
// and only succeeds if that profile does: the SSH config written by ssh-config runs it from Match
// exec, with the ProxyJump host as <jump>.
func runRoute(args []string) error {
	if (len(args) == 3 || len(args) == 4) && args[0] == "--is" {
		jump := ""
		if len(args) == 4 {
			jump = args[3]
		}
		if !routeIs(args[1], args[2], jump) {
			os.Exit(1)
		}
		return nil
	}
	if len(args) != 1 {
		return errors.New("usage: resecon route <host>")
	}
	c, cancel := ctx()
	defer cancel()
	st, err := client().Status(c)
	if err != nil {
		return err
	}
	p, err := sshroute.Lookup(c, args[0], sshroute.Profiles(st), net.DefaultResolver, sshroute.SystemRoute)
	if err != nil {
		return err
	}
	fmt.Println(i18n.T("cli.routeFound", args[0], p.Name, p.Interface, sshroute.Key(p.Name)))
	return nil
}

// routeIs says whether the profile of key reaches host. Any doubt (daemon not running, name that
// does not resolve, two profiles with this key) is a no: SSH then uses the usual known_hosts. So
// is a connection through a ProxyJump host (jump): the jump host reaches host, from its own
// network, not this computer.
func routeIs(key, host, jump string) bool {
	if jump != "" || !sshroute.ValidKey(key) || !sshroute.ValidHost(host) {
		return false
	}
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, err := client().Status(c)
	if err != nil {
		return false
	}
	n := 0
	for _, s := range st {
		if sshroute.Key(s.Name) == key {
			n++
		}
	}
	if n != 1 {
		return false
	}
	// Only the profile of key may answer yes: if it is not connected, no need to resolve host
	ps := sshroute.Profiles(st)
	if !slices.ContainsFunc(ps, func(p sshroute.Profile) bool { return sshroute.Key(p.Name) == key }) {
		return false
	}
	p, err := sshroute.Lookup(c, host, ps, net.DefaultResolver, sshroute.SystemRoute)
	return err == nil && sshroute.Key(p.Name) == key
}

// runSSHConfig writes ~/.ssh/resecon/config (see package sshroute).
func runSSHConfig(args []string) error {
	fset := flag.NewFlagSet("ssh-config", flag.ExitOnError)
	print := fset.Bool("print", false, "print the SSH config instead of writing it")
	fset.Parse(args)
	if fset.NArg() > 0 {
		return errors.New("usage: resecon ssh-config [--print]")
	}
	if os.Geteuid() == 0 {
		return i18n.Errorf("sshcfg.root")
	}
	if err := checkSSH(); err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	st, err := client().Status(c)
	if err != nil {
		return err
	}
	var names []string
	for _, s := range st {
		if s.Mode == config.ModeNIC {
			names = append(names, s.Name)
		}
	}
	entries, err := sshroute.Entries(names)
	if err != nil {
		return err
	}
	exe, err := service.Executable()
	if err != nil {
		return err
	}
	if err := sshroute.CheckExecutable(exe); err != nil {
		return err
	}
	content, err := sshroute.Config(exe, entries)
	if err != nil {
		return err
	}
	if *print {
		fmt.Print(content)
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path, err := sshroute.Write(home, content)
	if err != nil {
		return err
	}
	fmt.Println(i18n.T("cli.sshConfigWritten", path))
	if len(entries) == 0 {
		fmt.Println(i18n.T("cli.sshConfigNoProfile"))
	} else {
		fmt.Println(i18n.T("cli.sshConfigProfiles"))
		for _, e := range entries {
			fmt.Printf("  %-20s ~/.ssh/resecon/known_hosts_%s\n", e.Name, e.Key)
		}
	}
	userCfg, err := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	included, misplaced := sshroute.IncludeState(string(userCfg))
	switch {
	case !included:
		fmt.Print(i18n.T("cli.sshConfigInclude", sshroute.IncludeLine))
	case misplaced:
		fmt.Println(i18n.T("cli.sshConfigMisplaced", path))
	default:
		fmt.Println(i18n.T("cli.sshConfigIncluded"))
	}
	// Settings elsewhere that defeat the resecon config (see sshroute.Overrides)
	userPath := filepath.Join(home, ".ssh", "config")
	files := []string{userPath}
	for _, f := range sshroute.Includes(string(userCfg), home) {
		if f != path {
			files = append(files, f)
		}
	}
	sys, _ := filepath.Glob("/etc/ssh/ssh_config.d/*.conf")
	files = append(append(files, "/etc/ssh/ssh_config"), sys...)
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range sshroute.Overrides(string(text)) {
			fmt.Println(i18n.T("cli.sshConfigOverride", f, line))
		}
	}
	if included && !misplaced {
		checkSSHConfig(st)
	}
	return nil
}

// checkSSHConfig asks ssh which known_hosts files it would use for the gateway of each connected
// nic profile (not the computer's own address, which the system reaches through the loopback), and
// warns when the profile's file is not the first.
func checkSSHConfig(st []engine.Status) {
	for _, p := range sshroute.Profiles(st) {
		var addr string
		for _, s := range st {
			if s.Name == p.Name {
				addr = s.Gateway
				// No gateway: the first address of the subnet that is not this computer's
				if pr, err := netip.ParsePrefix(s.Address); addr == "" && err == nil {
					a := pr.Masked().Addr().Next()
					if a == pr.Addr() {
						a = a.Next()
					}
					if pr.Contains(a) {
						addr = a.String()
					}
				}
			}
		}
		if !sshroute.ValidHost(addr) {
			continue
		}
		if r, err := sshroute.SystemRoute(netip.MustParseAddr(addr)); err != nil || r != p.Interface {
			continue // another route wins: no profile is expected
		}
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		out, err := exec.CommandContext(c, "ssh", "-G", addr).Output()
		cancel()
		want := "~/.ssh/resecon/known_hosts_" + sshroute.Key(p.Name)
		got := ""
		for _, l := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(l, "userknownhostsfile "); ok {
				got = v
			}
		}
		first, _, _ := strings.Cut(got, " ")
		if err != nil || !strings.HasSuffix(first, strings.TrimPrefix(want, "~")) {
			fmt.Println(i18n.T("cli.sshConfigCheckFailed", addr, p.Name, want, dash(got)))
			continue
		}
		fmt.Println(i18n.T("cli.sshConfigChecked", addr, p.Name))
	}
}

// checkSSH probes the ssh programs that may read the SSH config: the one in PATH, and the
// system's own (see sshroute.Probe).
func checkSSH() error {
	var paths []string
	if p, err := exec.LookPath("ssh"); err == nil {
		paths = append(paths, p)
	}
	if _, err := os.Stat("/usr/bin/ssh"); err == nil {
		paths = append(paths, "/usr/bin/ssh")
	}
	if len(paths) == 0 {
		return i18n.Errorf("sshcfg.noSSH")
	}
	seen := map[string]bool{}
	for _, p := range paths {
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			real = p
		}
		if seen[real] {
			continue
		}
		seen[real] = true
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err = sshroute.Probe(c, p)
		cancel()
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
	return nil
}
