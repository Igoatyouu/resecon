package nic

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
)

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

func netmask(bits int) string {
	return net.IP(net.CIDRMask(bits, 32)).String()
}

// Apply は utun にアドレス・経路・DNS を設定し、元に戻す関数を返す。
func Apply(dev Device, s Settings, logf func(string, ...any)) (_ Undo, applied Applied, _ error) {
	u, ok := dev.(*utun)
	if !ok {
		return nil, Applied{}, errors.New("unexpected device type")
	}
	var undos []func()
	undo := func() {
		for i := len(undos) - 1; i >= 0; i-- {
			undos[i]()
		}
	}
	fail := func(err error) (Undo, Applied, error) { undo(); return nil, Applied{}, err }

	name := u.Name()
	ip := s.Address.Addr().String()
	args := []string{name, "inet", ip, ip, "netmask", netmask(s.Address.Bits())}
	if s.MTU >= 576 {
		args = append(args, "mtu", fmt.Sprint(s.MTU))
	}
	if err := run("/sbin/ifconfig", append(args, "up")...); err != nil {
		return fail(err)
	}
	undos = append(undos, func() { run("/sbin/ifconfig", name, "inet", ip, "-alias") })
	u.setIPv4(s.Address, s.Gateway)
	rt := routes{logf: logf, undos: &undos, kept: new([]string)}

	// utun は point-to-point なのでサブネット経路を明示する
	if _, err := rt.add(s.Address.Masked(), "-interface", name); err != nil {
		return fail(err)
	}

	if s.DefaultGateway {
		if !s.Gateway.IsValid() {
			return fail(errors.New("default_gateway: DHCP did not provide a router"))
		}
		for _, b := range s.Bypass {
			gw, err := currentGateway(b)
			if err != nil {
				return fail(err)
			}
			if gw == nil {
				continue // 直結のサブネット上にある (より細かい経路があるので 0/1・128/1 に取られない)
			}
			if err := rt.bypass(b, gw...); err != nil {
				return fail(err)
			}
		}
		if err := rt.takeDefault(name); err != nil {
			return fail(err)
		}
	}
	for _, p := range s.Routes {
		// 次ホップの決定は L2 エミュレーションが行う (サブネット外ならゲートウェイ)
		added, err := rt.add(p, "-interface", name)
		if err != nil {
			return fail(err)
		}
		if added {
			applied.Routes = append(applied.Routes, p)
		} else {
			applied.Existing = append(applied.Existing, p)
		}
	}
	// DHCP の経路も utun に向け、経路ごとのゲートウェイは L2 エミュレーションに渡す
	u.setRoutes(s.PushedRoutes)
	for _, r := range s.PushedRoutes {
		added, err := rt.add(r.Dst, "-interface", name)
		if err != nil {
			return fail(err)
		}
		if added {
			applied.Routes = append(applied.Routes, r.Dst)
		} else {
			applied.Existing = append(applied.Existing, r.Dst)
		}
	}

	if len(s.DNS) > 0 {
		key := dnsKeyPrefix + name + "/DNS"
		if err := setDNS(key, s.DNS, s.DNSDomains, s.DefaultGateway); err != nil {
			warning, fatal := dnsFailure(s, err)
			if fatal != nil {
				return fail(fatal)
			}
			logf("%s", warning)
			applied.Warnings = append(applied.Warnings, warning)
		} else {
			undos = append(undos, func() { scutil("remove " + key + "\n") })
		}
	}
	return undo, applied, nil
}

// routeCmd runs route(8) (replaced in tests).
var routeCmd = func(args ...string) error { return run("/sbin/route", args...) }

// routes adds routes and registers the removal of those it added in undos.
type routes struct {
	logf  func(string, ...any)
	undos *[]func()
	kept  *[]string // entries of keptRoutesFile: routes that do not go away with the utun
}

// keep records a route that does not go away with the utun, for CleanupStale.
func (rt routes) keep(entry string) {
	if len(*rt.kept) == 0 {
		// Removed last, once the routes are gone
		*rt.undos = append([]func(){func() { os.Remove(keptRoutesFile) }}, *rt.undos...)
	}
	*rt.kept = append(*rt.kept, entry)
	writeKeptRoutes(*rt.kept, rt.logf)
}

// bypass keeps the route to addr (the VPN server, or the proxy) on the normal connection, through
// gwArgs, while 0/1 and 128/1 take the rest.
func (rt routes) bypass(addr netip.Addr, gwArgs ...string) error {
	added, err := rt.add(netip.PrefixFrom(addr, 32), gwArgs...)
	if added {
		rt.keep("host " + addr.String())
	}
	return err
}

// add adds an IPv4 route to dst and reports whether it did. A route to dst that already exists is
// left as it is, and not removed on undo: it belongs to something else (another VPN, the LAN), whose
// traffic would break if resecon changed it and then deleted it when disconnecting. Routes resecon
// adds through the utun disappear with it, so an existing one is never resecon's own.
func (rt routes) add(dst netip.Prefix, gwArgs ...string) (bool, error) {
	kind, target := "-net", dst.String()
	if dst.Bits() == 32 {
		kind, target = "-host", dst.Addr().String()
	}
	err := routeCmd(append([]string{"-n", "add", kind, target}, gwArgs...)...)
	if err != nil && strings.Contains(err.Error(), "File exists") {
		rt.logf("route %s already exists; leaving it as is", dst)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	*rt.undos = append(*rt.undos, func() { routeCmd("-n", "delete", kind, target) })
	return true, nil
}

// takeDefault sends all IPv4 traffic to the utun ifname with 0/1 and 128/1, which win over the
// default route without replacing it, and refuses IPv6 traffic outside the local networks: resecon
// only carries IPv4, so IPv6 would otherwise go around the tunnel.
func (rt routes) takeDefault(ifname string) error {
	for _, p := range halfDefaults {
		added, err := rt.add(p, "-interface", ifname)
		if err != nil {
			return err
		}
		if !added {
			return fmt.Errorf("default_gateway: a route to %s already exists, probably from another VPN that takes all traffic: disconnect it, or turn default_gateway off", p)
		}
	}
	// -reject answers "unreachable", so programs fall back to IPv4 at once. Unlike the routes
	// through the utun, these do not go away with it: they are recorded for CleanupStale.
	// Without them IPv6 would go around the tunnel: the connection fails instead
	for _, p := range ipv6Halves {
		err := routeCmd("-n", "add", "-inet6", "-net", p, "::1", "-reject")
		switch {
		case err != nil && strings.Contains(err.Error(), "File exists"):
			return fmt.Errorf("default_gateway: an IPv6 route to %s already exists, probably from another VPN, so IPv6 traffic cannot be blocked: disconnect it, or turn default_gateway off", p)
		case err != nil:
			return fmt.Errorf("default_gateway: cannot block IPv6 traffic outside the VPN (%v): the connection stops rather than let it go around the tunnel", err)
		}
		*rt.undos = append(*rt.undos, func() { routeCmd("-n", "delete", "-inet6", "-net", p) })
		rt.keep("inet6 " + p)
	}
	return nil
}

// cleanupKeptRoutes removes the routes a killed daemon left behind (see routes.keep).
func cleanupKeptRoutes(logf func(string, ...any)) {
	hosts, ipv6, ok := recordedKeptRoutes()
	if !ok {
		return
	}
	for _, h := range hosts {
		if routeCmd("-n", "delete", "-host", h.String()) == nil {
			logf("removed route %s left by a stopped daemon", h)
		}
	}
	for _, p := range ipv6 {
		if routeCmd("-n", "delete", "-inet6", "-net", p) == nil {
			logf("removed the IPv6 block %s left by a stopped daemon", p)
		}
	}
	os.Remove(keptRoutesFile)
}

// currentGateway は dst への現在の経路の次ホップを route add 用の引数で返す。
// 直結のサブネット上なら nil。
func currentGateway(dst netip.Addr) ([]string, error) {
	out, err := exec.Command("/sbin/route", "-n", "get", dst.String()).Output()
	if err != nil {
		return nil, fmt.Errorf("route get %s: %w", dst, err)
	}
	var gw, ifname string
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), ":")
		if !ok {
			continue
		}
		switch k {
		case "gateway":
			gw = strings.TrimSpace(v)
		case "interface":
			ifname = strings.TrimSpace(v)
		}
	}
	switch {
	case gw != "" && !strings.Contains(gw, ":") && net.ParseIP(gw) != nil:
		return []string{gw}, nil
	case ifname != "":
		return nil, nil // gateway が無い・MAC アドレス (link#N) = 直結
	}
	return nil, fmt.Errorf("no route to %s", dst)
}

// setDNS は SystemConfiguration の動的ストアに DNS 設定を登録する。
// 全ドメイン ("") か指定ドメインだけをこのサーバで解決する (supplemental resolver)。
func setDNS(key string, servers []netip.Addr, domains []string, all bool) error {
	match := domains
	if all {
		match = []string{""}
	}
	if len(match) == 0 {
		return errors.New("no search domain from DHCP; set nic.dns_domains or default_gateway")
	}
	// The script goes to scutil as root: one bad character would let a domain add commands
	for _, d := range append(append([]string{}, match...), domains...) {
		if strings.ContainsFunc(d, func(r rune) bool { return r <= ' ' || r == '"' || r == '\\' || r > '~' }) {
			return fmt.Errorf("invalid DNS domain %q", d)
		}
	}
	var b strings.Builder
	b.WriteString("d.init\n")
	b.WriteString("d.add ServerAddresses *")
	for _, s := range servers {
		b.WriteString(" " + s.String())
	}
	b.WriteString("\n")
	b.WriteString("d.add SupplementalMatchDomains *")
	for _, d := range match {
		if d == "" {
			b.WriteString(` ""`)
		} else {
			b.WriteString(" " + d)
		}
	}
	b.WriteString("\n")
	if len(domains) > 0 {
		b.WriteString("d.add SearchDomains * " + strings.Join(domains, " ") + "\n")
	}
	b.WriteString("set " + key + "\n")
	return scutil(b.String())
}

func scutil(script string) error {
	cmd := exec.Command("/usr/sbin/scutil")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("scutil: %v: %s", err, out)
	}
	return nil
}

const (
	dnsKeyPrefix       = "State:/Network/Service/resecon-"
	legacyDNSKeyPrefix = "State:/Network/Service/secon-"
)

// CleanupStale は前回の異常終了で残った DNS 設定を消す。デーモン起動時に呼ぶ。
// (default_gateway 時の DNS 設定が残ると、すべての名前解決が届かない VPN 側 DNS に向いたままになる)
func CleanupStale(logf func(string, ...any)) {
	cleanupKeptRoutes(logf)
	cmd := exec.Command("/usr/sbin/scutil")
	// secon (the project resecon was forked from) used the same keys with its own prefix
	cmd.Stdin = strings.NewReader("list State:/Network/Service/(re)?secon-.*\n")
	out, err := cmd.Output()
	if err != nil {
		return
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		// 形式: "  subKey [0] = State:/Network/Service/resecon-utun4/DNS"
		_, key, ok := strings.Cut(sc.Text(), "= ")
		if !ok || !(strings.HasPrefix(key, dnsKeyPrefix) || strings.HasPrefix(key, legacyDNSKeyPrefix)) {
			continue
		}
		if err := scutil("remove " + key + "\n"); err == nil {
			logf("removed stale DNS setting %s", key)
		}
	}
}

// Gateways returns the IPv4 routers of the routing table (routes with the G flag), such as the
// router of the local network: a route from a VPN hub must not take them over.
func Gateways() []netip.Addr {
	out, err := exec.Command("/usr/sbin/netstat", "-rn", "-f", "inet").Output()
	if err != nil {
		return nil
	}
	return parseNetstatGateways(string(out))
}

// parseNetstatGateways reads the output of 'netstat -rn -f inet'.
func parseNetstatGateways(out string) []netip.Addr {
	var gws []netip.Addr
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || !strings.Contains(f[2], "G") {
			continue
		}
		if a, err := netip.ParseAddr(f[1]); err == nil && a.Is4() && !slices.Contains(gws, a) {
			gws = append(gws, a)
		}
	}
	return gws
}
