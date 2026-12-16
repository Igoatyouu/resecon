package service

import (
	"strings"
	"testing"
)

func TestSystemUnitIsHardened(t *testing.T) {
	u := unitFile(Options{Executable: SystemBinary, Config: "/etc/resecon/config.toml"})
	for _, want := range []string{
		`ExecStart="/usr/local/libexec/resecon/resecon" daemon -config "/etc/resecon/config.toml"`,
		"CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_CHOWN",
		"NoNewPrivileges=yes",
		"UMask=0077",
		"ProtectSystem=strict",
		`ReadWritePaths="-/etc/resecon" /run`,
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK",
		"WantedBy=multi-user.target",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %s:\n%s", want, u)
		}
	}
	// The user daemon runs as the user: no system hardening, which needs root
	if u := unitFile(Options{User: true, Executable: "/home/a b/resecon", Config: "/home/a b/.config/resecon/config.toml"}); strings.Contains(u, "ProtectSystem") || !strings.Contains(u, `ExecStart="/home/a b/resecon"`) {
		t.Errorf("user unit:\n%s", u)
	}
	if got := systemdQuote(`/x/$HOME/100%"\`); got != `"/x/$$HOME/100%%\"\\"` {
		t.Errorf("systemdQuote = %s", got)
	}
	if got := systemdPathQuote(`-/x/$HOME/100%"\`); got != `"-/x/$HOME/100%%\"\\"` {
		t.Errorf("systemdPathQuote = %s", got)
	}
	if !hasControl("/etc/x\nExecStartPre=/bin/sh") || hasControl("/etc/resecon/config.toml") {
		t.Error("hasControl")
	}
}

func TestManagedUnitRequiresPolicy(t *testing.T) {
	if !strings.Contains(unitFile(Options{Managed: true}), " daemon -managed -config ") {
		t.Error("missing managed startup guard")
	}
}
