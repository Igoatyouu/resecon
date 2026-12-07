package nic

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeRoute replaces route(8): it records the commands and fails "add" for the destinations in
// exists, like route does for a route that is already there.
func fakeRoute(t *testing.T, exists ...string) *[]string {
	t.Helper()
	var cmds []string
	old := routeCmd
	routeCmd = func(args ...string) error {
		cmd := strings.Join(args, " ")
		cmds = append(cmds, cmd)
		for _, e := range exists {
			if len(args) > 1 && args[1] == "add" && strings.Contains(cmd, " "+e+" ") {
				return errors.New("route -n add: exit status 1: route: writing to routing socket: File exists")
			}
		}
		return nil
	}
	t.Cleanup(func() { routeCmd = old })
	// Never the real record in /var/run
	oldFile := keptRoutesFile
	keptRoutesFile = filepath.Join(t.TempDir(), "resecon-routes")
	t.Cleanup(func() { keptRoutesFile = oldFile })
	return &cmds
}

func newRoutes(t *testing.T) (routes, *[]func()) {
	var undos []func()
	return routes{logf: t.Logf, undos: &undos, kept: new([]string)}, &undos
}

func undoAll(undos []func()) {
	for i := len(undos) - 1; i >= 0; i-- {
		undos[i]()
	}
}

// A route that was already there belongs to someone else (another VPN, the LAN): resecon must
// neither change it nor delete it when it disconnects.
func TestExistingRouteIsLeftAlone(t *testing.T) {
	cmds := fakeRoute(t, "10.0.0.0/8")
	rt, undos := newRoutes(t)
	added, err := rt.add(netip.MustParsePrefix("10.0.0.0/8"), "-interface", "utun9")
	if err != nil || added {
		t.Fatalf("add = %v, %v; want not added, no error", added, err)
	}
	undoAll(*undos)
	for _, c := range *cmds {
		if strings.Contains(c, "change") || strings.Contains(c, "delete") {
			t.Errorf("touched the existing route: %s", c)
		}
	}
}

func TestAddedRouteIsRemovedOnUndo(t *testing.T) {
	cmds := fakeRoute(t)
	rt, undos := newRoutes(t)
	if added, err := rt.add(netip.MustParsePrefix("192.0.2.7/32"), "192.168.1.1"); err != nil || !added {
		t.Fatalf("add = %v, %v", added, err)
	}
	undoAll(*undos)
	want := []string{"-n add -host 192.0.2.7 192.168.1.1", "-n delete -host 192.0.2.7"}
	if strings.Join(*cmds, "|") != strings.Join(want, "|") {
		t.Errorf("commands %q, want %q", *cmds, want)
	}
}

// Another VPN that already routes all traffic (0/1 + 128/1, like wg-quick or OpenVPN's def1)
// must not lose its routes: default_gateway fails instead.
func TestDefaultGatewayFailsOverAnotherFullTunnel(t *testing.T) {
	fakeRoute(t, "0.0.0.0/1")
	rt, _ := newRoutes(t)
	err := rt.takeDefault("utun9")
	if err == nil || !strings.Contains(err.Error(), "another VPN") {
		t.Fatalf("takeDefault = %v, want an error about another VPN", err)
	}
}

// resecon carries only IPv4: with default_gateway, IPv6 outside the local networks is refused so
// that it cannot go around the tunnel.
func TestDefaultGatewayBlocksIPv6(t *testing.T) {
	cmds := fakeRoute(t)
	rt, undos := newRoutes(t)
	if err := rt.takeDefault("utun9"); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(*cmds, "|")
	for _, want := range []string{
		"-n add -net 0.0.0.0/1 -interface utun9",
		"-n add -net 128.0.0.0/1 -interface utun9",
		"-n add -inet6 -net ::/1 ::1 -reject",
		"-n add -inet6 -net 8000::/1 ::1 -reject",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in %q", want, *cmds)
		}
	}
	*cmds = nil
	undoAll(*undos)
	if all := strings.Join(*cmds, "|"); !strings.Contains(all, "-n delete -inet6 -net ::/1") || !strings.Contains(all, "-n delete -net 0.0.0.0/1") {
		t.Errorf("undo: %q", *cmds)
	}
}

// If IPv6 cannot be blocked, it would go around the tunnel while resecon shows "connected": the
// connection fails instead.
func TestDefaultGatewayFailsWhenIPv6CannotBeBlocked(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(cmd string) error
		want string
	}{
		{"route error", func(cmd string) error {
			if strings.Contains(cmd, "-inet6") && strings.Contains(cmd, " add ") {
				return errors.New("route -n add: exit status 1: route: writing to routing socket: Network is unreachable")
			}
			return nil
		}, "cannot block IPv6"},
		{"another VPN", func(cmd string) error {
			if strings.Contains(cmd, " add -inet6 -net 8000::/1 ") {
				return errors.New("route -n add: exit status 1: route: writing to routing socket: File exists")
			}
			return nil
		}, "another VPN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmds := fakeRoute(t)
			routeCmd = func(args ...string) error {
				cmd := strings.Join(args, " ")
				*cmds = append(*cmds, cmd)
				return tc.fail(" " + cmd + " ")
			}
			rt, _ := newRoutes(t)
			err := rt.takeDefault("utun9")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("takeDefault = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

// The routes that keep the VPN server on the normal connection and the IPv6 block do not go away
// with the utun: a daemon killed while connected must not leave them. They are recorded, and the
// next daemon start removes them.
func TestKeptRoutesAreCleanedUpAfterACrash(t *testing.T) {
	server := netip.MustParseAddr("203.0.113.5")
	cmds := fakeRoute(t)
	rt, undos := newRoutes(t)
	if err := rt.bypass(server, "192.168.1.1"); err != nil {
		t.Fatal(err)
	}
	if err := rt.takeDefault("utun9"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keptRoutesFile); err != nil {
		t.Fatalf("routes not recorded: %v", err)
	}
	// A normal disconnect removes the routes and the record
	undoAll(*undos)
	if _, err := os.Stat(keptRoutesFile); err == nil {
		t.Error("record left after a disconnect")
	}

	// Killed while connected: the next start cleans up
	rt, _ = newRoutes(t)
	rt.bypass(server, "192.168.1.1")
	rt.takeDefault("utun9")
	*cmds = nil
	cleanupKeptRoutes(t.Logf)
	all := strings.Join(*cmds, "|")
	for _, want := range []string{"-n delete -host 203.0.113.5", "-n delete -inet6 -net ::/1", "-n delete -inet6 -net 8000::/1"} {
		if !strings.Contains(all, want) {
			t.Errorf("cleanup did not run %q: %q", want, *cmds)
		}
	}
	if _, err := os.Stat(keptRoutesFile); err == nil {
		t.Error("record left after the cleanup")
	}
	// Nothing recorded: nothing touched
	*cmds = nil
	cleanupKeptRoutes(t.Logf)
	if len(*cmds) != 0 {
		t.Errorf("cleanup without a record ran %q", *cmds)
	}
	// A route that was already there is not recorded (it is not resecon's)
	fakeRoute(t, "203.0.113.5")
	os.Remove(keptRoutesFile)
	rt, _ = newRoutes(t)
	rt.bypass(server, "192.168.1.1")
	if b, err := os.ReadFile(keptRoutesFile); err == nil && strings.Contains(string(b), "203.0.113.5") {
		t.Errorf("recorded a route resecon did not add: %s", b)
	}
}

func TestParseNetstatGateways(t *testing.T) {
	out := `Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            10.177.193.126     UGScg                 en0
10.7.99/24         link#27            USc                 utun4
10.176.1.177       10.176.1.177       UH                  utun4
10.20/16           10.99.0.1          UGSc                utun7
192.168.1          link#12            UCS                   en0      !
`
	want := []netip.Addr{netip.MustParseAddr("10.177.193.126"), netip.MustParseAddr("10.99.0.1")}
	if got := parseNetstatGateways(out); !slices.Equal(got, want) {
		t.Errorf("parseNetstatGateways = %v, want %v", got, want)
	}
}
