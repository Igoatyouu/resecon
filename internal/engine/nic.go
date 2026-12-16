package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/l2"
	"github.com/Igoatyouu/resecon/internal/nic"
	"github.com/Igoatyouu/resecon/internal/proto"
)

func init() {
	modes[config.ModeNIC] = runNICMode
}

// runNICMode はセッションを OS の仮想 NIC につなぎ、アドレス・経路・DNS を設定する。
func runNICMode(ctx context.Context, r *runner, sess *proto.Session) error {
	p := r.profile
	dev, err := nic.Open(nic.InterfaceName(p.Name), r.mac, 1500)
	if err != nil {
		return err
	}
	defer dev.Close()

	hostname, _ := os.Hostname()
	dhcp := l2.NewDHCPClient(r.mac, hostname, func(f []byte) error { return sess.WriteFrames(f) })

	errc := make(chan error, 2)
	// VPN → NIC (自分宛ての DHCP 応答は横取りする)
	go func() {
		buf := make([]byte, proto.MaxFrameSize)
		for {
			n, err := sess.ReadFrame(buf)
			if err != nil {
				errc <- fmt.Errorf("vpn session: %w", err)
				return
			}
			if dhcp.HandleFrame(buf[:n]) {
				continue
			}
			if err := dev.WriteFrame(buf[:n]); err != nil {
				errc <- fmt.Errorf("nic write: %w", err)
				return
			}
		}
	}()
	// NIC → VPN
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := dev.ReadFrame(buf)
			if err != nil {
				errc <- fmt.Errorf("nic read: %w", err)
				return
			}
			if n > proto.MaxFrameSize {
				continue
			}
			if err := sess.WriteFrames(buf[:n]); err != nil {
				errc <- fmt.Errorf("vpn session: %w", err)
				return
			}
		}
	}()

	lease := staticLease(p.Static)
	var renew <-chan time.Time // 固定アドレスなら更新しない
	if lease == nil {
		actx, cancel := context.WithTimeout(ctx, 30*time.Second)
		l, err := dhcp.Acquire(actx)
		cancel()
		if err != nil {
			return err
		}
		lease = l
		defer func() { dhcp.Release(lease) }()
	}
	host := currentHostNetworks(dev.Name())
	if p.Static.Enabled() {
		host = hostNetworks{} // the user's own setting
	} else if err := checkLeaseSubnet(p, lease.IP, host); err != nil {
		return err
	}

	bypass := bypassAddrs(ctx, p, sess.RemoteAddr())
	settings := nicSettings(p, lease, bypass, host)
	for _, rt := range lease.Routes {
		if why := pushedRouteProblem(p, rt.Dst, bypass, host); why != "" {
			r.logf("ignored route pushed by the hub: %v (%s; add it to nic.routes to use it anyway)", rt, why)
		}
	}
	for _, d := range lease.Domains() {
		if !slices.Contains(pushedDomains(lease), d) {
			r.logf("ignored DNS domain pushed by the hub: %q (not a host name, or a public suffix)", d)
		}
	}
	if err := fullTunnelDNSProblem(p, settings); err != nil {
		return err
	}
	undo, applied, err := nic.Apply(dev, settings, r.logf)
	if err != nil {
		return err
	}
	defer undo()
	if p.Managed && len(applied.Existing) > 0 {
		return fmt.Errorf("managed routes already exist outside this tunnel: %v", applied.Existing)
	}

	r.dialer.Store(&dialerBox{&net.Dialer{}})
	defer r.dialer.Store(nil)
	// Before showing it connected, so that a connected nic profile always lists its networks
	r.update(func(s *Status) {
		s.Networks = tunnelNetworks(applied.Routes)
		s.ExistingNetworks = tunnelNetworks(applied.Existing)
	})
	r.connected(sess, dev.Name(), lease.IP.String(), addrString(lease.Router), addrStrings(lease.DNS), applied.Warnings)
	r.logf("nic %s: %s gw %s routes %v dhcp routes %v dns %v %v default_gateway=%v", dev.Name(), lease.IP, lease.Router, settings.Routes, settings.PushedRoutes, settings.DNS, settings.DNSDomains, settings.DefaultGateway)

	for {
		if lease.Renewable() {
			renew = time.After(time.Until(lease.RenewAt()))
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-errc:
			return err
		case <-renew:
			// T1 からリース期限まで再送を続ける (一時的に DHCP サーバが応答しなくても切断しない)
			rctx, cancel := context.WithDeadline(ctx, lease.Expires())
			nl, err := dhcp.Renew(rctx, lease)
			cancel()
			if err != nil {
				return fmt.Errorf("dhcp renew: %w", err)
			}
			if nl.IP != lease.IP || nl.Router != lease.Router {
				// アドレスが変わったらセッションごと張り直す
				return fmt.Errorf("dhcp lease changed (%s -> %s)", lease.IP, nl.IP)
			}
			lease = nl
		}
	}
}

// tunnelNetworks lists the networks routed through the tunnel besides its subnet: the routes of
// the profile and those pushed by the hub that nic.Apply added (not a route that already existed,
// which may go elsewhere, nor those of default_gateway).
func tunnelNetworks(added []netip.Prefix) []string {
	var out []string
	for _, p := range added {
		if v := p.Masked().String(); !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// staticLease は固定アドレス設定をリース形式にする (未設定なら nil)。
func staticLease(s config.Static) *l2.Lease {
	if !s.Enabled() {
		return nil
	}
	l := &l2.Lease{IP: netip.MustParsePrefix(s.Address), Acquired: time.Now()}
	if s.Gateway != "" {
		l.Router = netip.MustParseAddr(s.Gateway)
	}
	for _, d := range s.DNS {
		l.DNS = append(l.DNS, netip.MustParseAddr(d))
	}
	return l
}

// bypassAddrs は default_gateway 時に元の経路で送る宛先。接続先 (直結ならサーバ、プロキシ経由なら
// プロキシ) に加え、プロキシ経由なら VPN サーバ自体も含める (ローカルのプロキシが VPN 内を通らないように)。
func bypassAddrs(ctx context.Context, p config.Profile, remote net.Addr) []netip.Addr {
	// default_gateway でなくても、DHCP の経路が VPN サーバを含まないかの判定に使う
	var out []netip.Addr
	add := func(a netip.Addr) {
		a = a.Unmap()
		if a.Is4() && !a.IsLoopback() && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	add(nic.HostAddr(remote))
	if p.Proxy != "" {
		host, _, _ := net.SplitHostPort(p.Server)
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ips, _ := net.DefaultResolver.LookupNetIP(rctx, "ip4", host)
		cancel()
		for _, ip := range ips {
			add(ip)
		}
	}
	return out
}

func addrString(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

// fullTunnelDNSProblem: with default_gateway and dns, every lookup must go to the VPN's DNS servers.
// If the hub gave none (and nic.static sets none), they would go to the usual DNS servers, outside
// the tunnel: the connection fails instead.
func fullTunnelDNSProblem(p config.Profile, s nic.Settings) error {
	if p.Managed && p.NIC.DNS {
		if len(s.DNS) == 0 {
			return errors.New("managed profile requires VPN DNS servers")
		}
		for _, ip := range s.DNS {
			// A DHCP resolver outside the configured routes would send
			// corporate names to the host's normal network in split mode.
			throughVPN := s.DefaultGateway || s.Address.Contains(ip) ||
				slices.ContainsFunc(s.Routes, func(route netip.Prefix) bool { return route.Contains(ip) })
			if !ip.Is4() || reservedRange(netip.PrefixFrom(ip, 32)) != "" || !throughVPN || s.DefaultGateway && slices.Contains(s.Bypass, ip) {
				return fmt.Errorf("managed DNS server %s requires a VPN route", ip)
			}
		}
	}
	if p.NIC.DefaultGateway && p.NIC.DNS && len(s.DNS) == 0 {
		return errors.New("default_gateway with dns: the hub gave no DNS server, so DNS lookups would leave the VPN; set nic.static.dns, or turn dns off")
	}
	return nil
}

func nicSettings(p config.Profile, l *l2.Lease, bypass []netip.Addr, host hostNetworks) nic.Settings {
	s := nic.Settings{
		Address:        l.IP,
		Gateway:        l.Router,
		MTU:            l.MTU,
		DefaultGateway: p.NIC.DefaultGateway,
		RequireDNS:     p.Managed && p.NIC.DNS,
		Bypass:         bypass,
	}
	for _, r := range p.NIC.Routes {
		s.Routes = append(s.Routes, netip.MustParsePrefix(r).Masked())
	}
	// サーバが配る経路はそのまま使う (公式クライアントの OS の DHCP クライアントと同じ)。
	// デフォルト経路は default_gateway に任せ、VPN サーバ・プロキシ自身を含む経路は張らない (ループになる)
	for _, r := range l.Routes {
		if pushedRouteProblem(p, r.Dst, bypass, host) == "" {
			s.PushedRoutes = append(s.PushedRoutes, r)
		}
	}
	if p.NIC.DNS {
		s.DNS = l.DNS
		s.DNSDomains = p.NIC.DNSDomains
		if !p.Managed && len(s.DNSDomains) == 0 {
			s.DNSDomains = pushedDomains(l)
		}
	}
	return s
}

// pushedRouteProblem says why the route to dst pushed by the hub (DHCP options 121 / 249) must not
// be applied, or "" if it can be.
func pushedRouteProblem(p config.Profile, dst netip.Prefix, bypass []netip.Addr, host hostNetworks) string {
	switch {
	case p.Managed:
		return "managed profiles use only configured routes"
	case dst.Bits() < minPushedRouteBits:
		// 0.0.0.0/1 + 128.0.0.0/1 would let the hub, or any client on it answering DHCP, take all
		// traffic although default_gateway is off
		return fmt.Sprintf("wider than /%d", minPushedRouteBits)
	case reservedRange(dst) != "":
		return reservedRange(dst)
	case !p.NIC.AcceptPublicRoutes && !privateRoute(dst):
		// 8.0.0.0/8 holds 8.8.8.8: a public route could take the DNS lookups of the whole system
		return "public, without nic.accept_public_routes"
	}
	for _, b := range bypass {
		if dst.Contains(b) {
			return "holds the VPN server or proxy" // the tunnel would loop
		}
	}
	return host.takenBy(dst)
}

// checkLeaseSubnet refuses a subnet from DHCP that would take traffic meant for elsewhere. The
// subnet becomes a route through the VPN (macOS adds it, Linux does with the address), and its
// addresses are reached directly on the hub: a mask of 128.0.0.0 would send half of the Internet
// to the hub, or to any client on it answering DHCP first, although default_gateway is off. The same
// rules as for pushed routes apply: nothing wider than /8, no special range, public addresses only
// with nic.accept_public_routes or with default_gateway (which sends everything to the hub anyway),
// and no part of the local network or the DNS servers taken over.
func checkLeaseSubnet(p config.Profile, subnet netip.Prefix, host hostNetworks) error {
	subnet = subnet.Masked()
	why := ""
	switch {
	case subnet.Bits() < minPushedRouteBits:
		why = fmt.Sprintf("a subnet wider than /%d is refused", minPushedRouteBits)
	case reservedRange(subnet) != "":
		why = "a subnet " + reservedRange(subnet) + " is refused"
	case !privateRoute(subnet) && !p.NIC.AcceptPublicRoutes && (!p.NIC.DefaultGateway || p.Managed):
		why = "a public subnet: set nic.accept_public_routes = true to accept it"
	default:
		if t := host.takenBy(subnet); t != "" {
			why = "it " + t + ", which it would take over"
		}
	}
	if why != "" {
		return fmt.Errorf("the hub assigned %v: %s", subnet, why)
	}
	return nil
}

// reservedNets are ranges that never belong on a VPN: this computer, link-local, multicast and the
// unspecified and reserved blocks.
var reservedNets = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

// reservedRange says which special range dst overlaps ("" if none).
func reservedRange(dst netip.Prefix) string {
	for _, n := range reservedNets {
		if dst.Overlaps(n) {
			return "in the special range " + n.String()
		}
	}
	return ""
}

// hostNetworks is what a route through the VPN must not take from this computer: the routers and
// DNS servers of the networks it is on (the local network, other VPNs). Subnets are the IPv4 subnets
// of its other network interfaces.
type hostNetworks struct {
	Subnets  []netip.Prefix
	Gateways []netip.Addr // routers of the routing table
	DNS      []netip.Addr // DNS servers of the system
}

// equalPrefixWins reports whether a route through the VPN as long as an existing one wins over it.
// Linux keeps both and uses the lowest metric: resecon's routes have metric 0, while the route of
// the local network has 100 or more (NetworkManager, systemd-networkd). macOS refuses to add it
// ("File exists"), so the existing route stays.
var equalPrefixWins = runtime.GOOS == "linux"

// takenBy says what a route to dst through the VPN would take from the computer ("" if nothing):
// the router or a DNS server of a network the computer is on, when dst is at least as specific as
// that network (a /32 to the router, a /25 inside the local /24, or on Linux the same /24). The hub,
// or another client on it answering DHCP first, could otherwise see the computer's DNS lookups or
// all its Internet traffic although "Use the VPN's DNS" and default_gateway are off.
//
// Other addresses are not protected: a hub may use part of a wide network the computer is on (a
// 10.0.0.0/8 guest Wi-Fi, a Docker bridge), and a company's DNS server outside the local networks
// is often reachable only through its VPN, which then pushes a route to it.
func (h hostNetworks) takenBy(dst netip.Prefix) string {
	check := func(a netip.Addr, what string) string {
		n, ok := h.localNet(a)
		if !ok || !dst.Contains(a) {
			return ""
		}
		if dst.Bits() > n.Bits() || (equalPrefixWins && dst.Bits() == n.Bits()) {
			return fmt.Sprintf("holds %s %v of the network %v", what, a, n)
		}
		return ""
	}
	for _, a := range h.Gateways {
		if why := check(a, "the router"); why != "" {
			return why
		}
	}
	for _, a := range h.DNS {
		if why := check(a, "the DNS server"); why != "" {
			return why
		}
	}
	return ""
}

// localNet is the most specific subnet of a network interface holding a, if any.
func (h hostNetworks) localNet(a netip.Addr) (netip.Prefix, bool) {
	var best netip.Prefix
	for _, n := range h.Subnets {
		if n.Contains(a) && (!best.IsValid() || n.Bits() > best.Bits()) {
			best = n
		}
	}
	return best, best.IsValid()
}

// currentHostNetworks reads the subnets of the network interfaces other than vpnIface (and the
// loopback), the routers of the routing table and the DNS servers of the system.
func currentHostNetworks(vpnIface string) hostNetworks {
	var h hostNetworks
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Name == vpnIface || ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP.To4())
			ones, bits := ipn.Mask.Size()
			if !ok || bits != 32 {
				continue
			}
			if pr := netip.PrefixFrom(ip, ones).Masked(); !slices.Contains(h.Subnets, pr) {
				h.Subnets = append(h.Subnets, pr)
			}
		}
	}
	h.Gateways = nic.Gateways()
	for _, f := range resolvConfs {
		if b, err := os.ReadFile(f); err == nil {
			for _, d := range parseNameservers(string(b)) {
				if !slices.Contains(h.DNS, d) {
					h.DNS = append(h.DNS, d)
				}
			}
		}
	}
	return h
}

// resolvConfs list the DNS servers of the system: macOS keeps /etc/resolv.conf up to date, and with
// systemd-resolved /etc/resolv.conf names its local stub while the servers are in the other file.
var resolvConfs = []string{"/etc/resolv.conf", "/run/systemd/resolve/resolv.conf"}

// parseNameservers returns the IPv4 nameserver lines of a resolv.conf, without loopback addresses.
func parseNameservers(conf string) []netip.Addr {
	var out []netip.Addr
	for _, line := range strings.Split(conf, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "nameserver" {
			continue
		}
		if a, err := netip.ParseAddr(f[1]); err == nil && a.Is4() && !a.IsLoopback() {
			out = append(out, a)
		}
	}
	return out
}

// minPushedRouteBits is the shortest prefix accepted from DHCP options 121 / 249.
const minPushedRouteBits = 8

// privateNets are the networks a hub may push routes to without nic.accept_public_routes.
var privateNets = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"), // shared address space (RFC 6598)
}

func privateRoute(dst netip.Prefix) bool {
	for _, n := range privateNets {
		if n.Contains(dst.Addr()) && dst.Bits() >= n.Bits() {
			return true
		}
	}
	return false
}

// pushedDomains returns the DNS domains from DHCP (options 15 / 119) that are plain DNS names.
// They come from the hub and end up in a root scutil script, so a newline or space must never pass.
// Public suffixes are refused too: the hub's DNS server would answer for every name under them
// ("com", "co.uk", "github.io").
func pushedDomains(l *l2.Lease) []string {
	var out []string
	for _, d := range l.Domains() {
		if config.ValidDomain(d) && !isPublicSuffix(d) {
			out = append(out, d)
		}
	}
	return out
}

// isPublicSuffix reports whether d is a top-level domain of the public DNS or another suffix under
// which anyone can register names (from the Public Suffix List). Names outside the public DNS
// ("corp", "lan", "internal", "home.arpa") are not: hubs push them for split DNS, and they cannot
// take public names.
func isPublicSuffix(d string) bool {
	d = strings.ToLower(strings.TrimSuffix(d, "."))
	if d == "home.arpa" || strings.HasSuffix(d, ".home.arpa") {
		return false // home networks only (RFC 8375)
	}
	if !strings.Contains(d, ".") {
		// A name the list does not know comes from its "*" rule, which is not ICANN's
		_, icann := publicsuffix.PublicSuffix(d)
		return icann
	}
	ps, _ := publicsuffix.PublicSuffix(d)
	return ps == d
}

func addrStrings(as []netip.Addr) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.String())
	}
	return out
}
