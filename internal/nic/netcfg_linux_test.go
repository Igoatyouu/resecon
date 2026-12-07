package nic

import (
	"strings"
	"testing"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func fakeRouteAdd(t *testing.T, err error) {
	t.Helper()
	old := routeAdd
	routeAdd = func(*netlink.Route) error { return err }
	t.Cleanup(func() { routeAdd = old })
}

// If IPv6 cannot be blocked, it would go around the tunnel while resecon shows "connected": the
// connection fails instead, unless the kernel has no IPv6 at all.
func TestBlockIPv6(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string // "" = no error
	}{
		{"added", nil, ""},
		{"no IPv6 in the kernel", unix.EAFNOSUPPORT, ""},
		{"another VPN", unix.EEXIST, "another VPN"},
		{"other error", unix.EPERM, "cannot block IPv6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeRouteAdd(t, tc.err)
			var undos []func()
			var kept []string
			err := blockIPv6(&undos, t.Logf, func(e string) { kept = append(kept, e) })
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("blockIPv6 = %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("blockIPv6 = %v, want an error containing %q", err, tc.want)
			}
			if tc.err == nil && len(kept) != len(ipv6Halves) {
				t.Errorf("recorded %q, want both IPv6 halves", kept)
			}
		})
	}
}
