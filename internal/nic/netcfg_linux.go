package nic

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func linkSetup(name string, mac net.HardwareAddr, mtu int) error {
	link, err := netlink.LinkByName(name)
	if err != nil {
		return err
	}
	if err := netlink.LinkSetHardwareAddr(link, mac); err != nil {
		return fmt.Errorf("set mac: %w", err)
	}
	if err := netlink.LinkSetMTU(link, mtu); err != nil {
		return fmt.Errorf("set mtu: %w", err)
	}
	return netlink.LinkSetUp(link)
}

func ipNet(p netip.Prefix) *net.IPNet {
	return &net.IPNet{IP: p.Addr().AsSlice(), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())}
}

// Apply は dev にアドレス・経路・DNS を設定し、元に戻す関数を返す。
// 途中で失敗した場合はそこまでの設定を戻してからエラーを返す。
func Apply(dev Device, s Settings, logf func(string, ...any)) (_ Undo, applied Applied, _ error) {
	var undos []func()
	undo := func() {
		for i := len(undos) - 1; i >= 0; i-- {
			undos[i]()
		}
	}
	fail := func(err error) (Undo, Applied, error) { undo(); return nil, Applied{}, err }

	link, err := netlink.LinkByName(dev.Name())
	if err != nil {
		return nil, Applied{}, err
	}
	if s.MTU >= 576 {
		netlink.LinkSetMTU(link, s.MTU)
	}
	addr := &netlink.Addr{IPNet: ipNet(s.Address)}
	if err := netlink.AddrReplace(link, addr); err != nil {
		return fail(fmt.Errorf("set address: %w", err))
	}
	undos = append(undos, func() { netlink.AddrDel(link, addr) })

	// Routes that do not go away with the TAP (bypass host routes, IPv6 block) are recorded, so that
	// CleanupStale removes them if this daemon is killed
	var kept []string
	keep := func(entry string) {
		if len(kept) == 0 {
			undos = append([]func(){func() { os.Remove(keptRoutesFile) }}, undos...) // removed last
		}
		kept = append(kept, entry)
		writeKeptRoutes(kept, logf)
	}

	// 既存の経路は上書きしない (切断時に消すと元の経路が失われるため)。同じ宛先が既にあればそのまま使う
	addRoute := func(r *netlink.Route) (bool, error) {
		if err := netlink.RouteAdd(r); err != nil {
			if errors.Is(err, unix.EEXIST) {
				logf("route %s already exists; leaving it as is", r.Dst)
				return false, nil
			}
			return false, fmt.Errorf("add route %s: %w", r.Dst, err)
		}
		undos = append(undos, func() { netlink.RouteDel(r) })
		return true, nil
	}

	if s.DefaultGateway {
		if !s.Gateway.IsValid() {
			return fail(errors.New("default_gateway: DHCP did not provide a router"))
		}
		// VPN サーバへの経路を元の経路に固定してから 0/1 と 128/1 を奪う
		for _, b := range s.Bypass {
			rs, err := netlink.RouteGet(b.AsSlice())
			if err != nil || len(rs) == 0 {
				return fail(fmt.Errorf("lookup route to %s: %v", b, err))
			}
			orig := rs[0]
			if orig.Gw == nil {
				continue // 直結のサブネット上にある (より細かい経路があるので 0/1・128/1 に取られない)
			}
			bypass := &netlink.Route{Dst: ipNet(netip.PrefixFrom(b, 32)), Gw: orig.Gw, LinkIndex: orig.LinkIndex}
			added, err := addRoute(bypass)
			if err != nil {
				return fail(err)
			}
			if added {
				keep("host " + b.String())
			}
		}
		for _, p := range halfDefaults {
			added, err := addRoute(&netlink.Route{Dst: ipNet(p), Gw: s.Gateway.AsSlice(), LinkIndex: link.Attrs().Index})
			if err != nil {
				return fail(err)
			}
			if !added {
				return fail(fmt.Errorf("default_gateway: a route to %s already exists, probably from another VPN that takes all traffic: disconnect it, or turn default_gateway off", p))
			}
		}
		if err := blockIPv6(&undos, logf, keep); err != nil {
			return fail(err)
		}
	}
	for _, p := range s.Routes {
		r := &netlink.Route{Dst: ipNet(p), LinkIndex: link.Attrs().Index}
		if s.Gateway.IsValid() && viaGateway(s.Address, p) {
			r.Gw = s.Gateway.AsSlice()
		}
		added, err := addRoute(r)
		if err != nil {
			return fail(err)
		}
		if added {
			applied.Routes = append(applied.Routes, p)
		} else {
			applied.Existing = append(applied.Existing, p)
		}
	}
	for _, pr := range s.PushedRoutes {
		r := &netlink.Route{Dst: ipNet(pr.Dst), LinkIndex: link.Attrs().Index}
		if !pr.Gateway.IsUnspecified() && viaGateway(s.Address, pr.Dst) {
			r.Gw = pr.Gateway.AsSlice()
		}
		added, err := addRoute(r)
		if err != nil {
			return fail(err)
		}
		if added {
			applied.Routes = append(applied.Routes, pr.Dst)
		} else {
			applied.Existing = append(applied.Existing, pr.Dst)
		}
	}

	if len(s.DNS) > 0 {
		if err := setDNS(dev.Name(), s.DNS, s.DNSDomains, s.DefaultGateway); err != nil {
			warning, fatal := dnsFailure(s, err)
			if fatal != nil {
				return fail(fatal)
			}
			logf("%s", warning)
			applied.Warnings = append(applied.Warnings, warning)
		} else {
			undos = append(undos, func() { exec.Command("resolvectl", "revert", dev.Name()).Run() })
		}
	}
	return undo, applied, nil
}

// blockIPv6 refuses IPv6 traffic outside the local networks while the VPN is the default gateway:
// resecon only carries IPv4, so IPv6 would otherwise go around the tunnel. ::/1 and 8000::/1 win
// over the IPv6 default route; the local networks have more specific routes and keep working.
// "Unreachable" makes programs fall back to IPv4 at once. If the routes cannot be added, IPv6 would
// go around the tunnel: the connection fails instead, unless this computer has no IPv6 at all.
func blockIPv6(undos *[]func(), logf func(string, ...any), keep func(string)) error {
	for _, p := range ipv6Halves {
		r := unreachable(p)
		switch err := routeAdd(r); {
		case ipv6Unavailable(err):
			logf("IPv6 is not available on this computer (%v): nothing to block", err)
			return nil
		case errors.Is(err, unix.EEXIST):
			return fmt.Errorf("default_gateway: an IPv6 route to %s already exists, probably from another VPN, so IPv6 traffic cannot be blocked: disconnect it, or turn default_gateway off", p)
		case err != nil:
			return fmt.Errorf("default_gateway: cannot block IPv6 traffic outside the VPN (add %s: %v): the connection stops rather than let it go around the tunnel", p, err)
		}
		*undos = append(*undos, func() { netlink.RouteDel(r) })
		keep("inet6 " + p) // it does not go away with the TAP
	}
	return nil
}

// routeAdd adds a route (replaced in tests).
var routeAdd = netlink.RouteAdd

// ipv6Unavailable: the kernel has no IPv6 (booted with ipv6.disable=1, or built without it), so no
// IPv6 traffic can leave this computer.
func ipv6Unavailable(err error) bool {
	return errors.Is(err, unix.EAFNOSUPPORT) || errors.Is(err, unix.EPROTONOSUPPORT)
}

func unreachable(prefix string) *netlink.Route {
	return &netlink.Route{Dst: ipNet(netip.MustParsePrefix(prefix)), Type: unix.RTN_UNREACHABLE}
}

// setDNS は systemd-resolved にインターフェース単位の DNS を設定する。
// defaultRoute のときは全ドメインの問い合わせをこの NIC に向ける。
func setDNS(ifname string, servers []netip.Addr, domains []string, defaultRoute bool) error {
	if _, err := exec.LookPath("resolvectl"); err != nil {
		return errors.New("resolvectl not found")
	}
	args := []string{"dns", ifname}
	for _, s := range servers {
		args = append(args, s.String())
	}
	if out, err := exec.Command("resolvectl", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("resolvectl dns: %v: %s", err, out)
	}
	dom := []string{"domain", ifname}
	for _, d := range domains {
		dom = append(dom, "~"+d)
	}
	if defaultRoute {
		dom = append(dom, "~.")
	}
	if len(dom) > 2 {
		if out, err := exec.Command("resolvectl", dom...).CombinedOutput(); err != nil {
			return fmt.Errorf("resolvectl domain: %v: %s", err, out)
		}
	}
	return nil
}

// CleanupStale は前回の異常終了で残った設定を消す。Routes through the TAP and its DNS go away with
// it; the bypass host routes and the IPv6 block of default_gateway do not (see Apply).
func CleanupStale(logf func(string, ...any)) {
	hosts, ipv6, ok := recordedKeptRoutes()
	if !ok {
		return
	}
	for _, h := range hosts {
		if netlink.RouteDel(&netlink.Route{Dst: ipNet(netip.PrefixFrom(h, 32))}) == nil {
			logf("removed route %s left by a stopped daemon", h)
		}
	}
	for _, p := range ipv6 {
		if netlink.RouteDel(unreachable(p)) == nil {
			logf("removed the IPv6 block %s left by a stopped daemon", p)
		}
	}
	os.Remove(keptRoutesFile)
}

// Gateways returns the IPv4 routers of the main routing table, such as the router of the local
// network: a route from a VPN hub must not take them over.
func Gateways() []netip.Addr {
	routes, err := netlink.RouteList(nil, netlink.FAMILY_V4)
	if err != nil {
		return nil
	}
	var gws []netip.Addr
	for _, r := range routes {
		if a, ok := netip.AddrFromSlice(r.Gw.To4()); ok && r.Gw != nil && !slices.Contains(gws, a) {
			gws = append(gws, a)
		}
	}
	return gws
}
