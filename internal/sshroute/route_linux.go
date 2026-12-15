package sshroute

import (
	"errors"
	"net/netip"

	"github.com/vishvananda/netlink"
)

// SystemRoute returns the interface Linux sends packets to a through, from the kernel's route
// lookup (what 'ip route get' shows). It needs no privilege.
func SystemRoute(a netip.Addr) (string, error) {
	if !a.IsValid() {
		return "", errors.New("invalid address")
	}
	rs, err := netlink.RouteGet(a.AsSlice())
	if err != nil || len(rs) == 0 {
		return "", errors.New("no route")
	}
	l, err := netlink.LinkByIndex(rs[0].LinkIndex)
	if err != nil {
		return "", err
	}
	return l.Attrs().Name, nil
}
