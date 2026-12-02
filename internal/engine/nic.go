package engine

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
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

	settings := nicSettings(p, lease, bypassAddrs(ctx, p, sess.RemoteAddr()))
	for _, rt := range lease.Routes {
		if !slices.Contains(settings.PushedRoutes, rt) {
			r.logf("ignored route pushed by the hub: %v (too wide, public without nic.accept_public_routes, or through the VPN server)", rt)
		}
	}
	for _, d := range lease.Domains() {
		if !slices.Contains(pushedDomains(lease), d) {
			r.logf("ignored DNS domain pushed by the hub: %q (not a host name, or a public suffix)", d)
		}
	}
	undo, err := nic.Apply(dev, settings, r.logf)
	if err != nil {
		return err
	}
	defer undo()

	r.dialer.Store(&dialerBox{&net.Dialer{}})
	defer r.dialer.Store(nil)
	r.connected(sess, dev.Name(), lease.IP.String(), addrString(lease.Router), addrStrings(lease.DNS))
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

func nicSettings(p config.Profile, l *l2.Lease, bypass []netip.Addr) nic.Settings {
	s := nic.Settings{
		Address:        l.IP,
		Gateway:        l.Router,
		MTU:            l.MTU,
		DefaultGateway: p.NIC.DefaultGateway,
		Bypass:         bypass,
	}
	for _, r := range p.NIC.Routes {
		s.Routes = append(s.Routes, netip.MustParsePrefix(r).Masked())
	}
	// サーバが配る経路はそのまま使う (公式クライアントの OS の DHCP クライアントと同じ)。
	// デフォルト経路は default_gateway に任せ、VPN サーバ・プロキシ自身を含む経路は張らない (ループになる)
pushed:
	for _, r := range l.Routes {
		// A route wider than /8 (0.0.0.0/1 + 128.0.0.0/1, for example) would let the hub, or any
		// client on it answering DHCP, take all traffic although default_gateway is off
		if r.Dst.Bits() < minPushedRouteBits {
			continue
		}
		// 8.0.0.0/8 holds 8.8.8.8: a public route could take the DNS lookups of the whole system
		if !p.NIC.AcceptPublicRoutes && !privateRoute(r.Dst) {
			continue
		}
		for _, b := range bypass {
			if r.Dst.Contains(b) {
				continue pushed
			}
		}
		s.PushedRoutes = append(s.PushedRoutes, r)
	}
	switch {
	case p.NIC.DNS:
		s.DNS = l.DNS
		s.DNSDomains = p.NIC.DNSDomains
		if len(s.DNSDomains) == 0 {
			s.DNSDomains = pushedDomains(l)
		}
	case !p.NIC.DefaultGateway && len(l.DNS) > 0 && len(pushedDomains(l)) > 0:
		// DHCP がドメインを配っているなら、そのドメインだけ VPN 側 DNS で引く。
		// ドメインが無いときにすべての名前解決を奪うのは nic.dns を明示したときだけ
		s.DNS = l.DNS
		s.DNSDomains = pushedDomains(l)
	}
	return s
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
// ("com", "co.uk", "github.io"), even when "Use the VPN's DNS" is off.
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
