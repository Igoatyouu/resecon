// Package nic は OS の仮想 NIC (Linux: TAP, macOS: utun) とアドレス・経路・DNS 設定を扱う。
package nic

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Igoatyouu/resecon/internal/l2"
)

// Device は Ethernet フレームを送受信する仮想 NIC。
// macOS の utun のように L3 しか扱えない OS では実装側で L2 をエミュレートする。
type Device interface {
	Name() string
	ReadFrame([]byte) (int, error)
	WriteFrame([]byte) error
	Close() error
}

// Settings は VPN 接続後に OS へ設定する内容。
type Settings struct {
	Address        netip.Prefix
	Gateway        netip.Addr // VPN 側ゲートウェイ (DHCP の router)
	MTU            int
	Routes         []netip.Prefix // VPN 経由にする宛先
	PushedRoutes   []l2.Route     // DHCP (option 121/249) で配られた経路。経路ごとのゲートウェイを使う
	RequireDNS     bool           // Stop if even split DNS could not be installed.
	DefaultGateway bool           // VPN をデフォルトゲートウェイにする
	Bypass         []netip.Addr   // DefaultGateway 時に元の経路で送る宛先 (VPN サーバとプロキシ)
	DNS            []netip.Addr   // 空なら DNS を設定しない
	DNSDomains     []string       // この DNS で解決するドメイン (DefaultGateway 時は全ドメイン)
}

// Applied is what Apply did besides its settings: the warnings (what could not be set without
// making the connection unsafe, see dnsFailure), and the routes of Settings.Routes and
// Settings.PushedRoutes it added. A route that already existed (another VPN, the local network) is
// left as it is and listed in Existing instead: the traffic to it may not go through the tunnel.
type Applied struct {
	Warnings []string
	Routes   []netip.Prefix
	Existing []netip.Prefix
}

// Undo は Apply した設定を元に戻す。
type Undo func()

// dnsFailure says what a failure to set the VPN's DNS servers means. With default_gateway, every
// lookup must go through the VPN: the connection fails rather than send them to the usual DNS
// servers. Otherwise only the lookups of the VPN's domains are concerned: they go to the usual DNS
// servers, and the connection reports it as a warning.
func dnsFailure(s Settings, err error) (warning string, fatal error) {
	if s.RequireDNS {
		return "", fmt.Errorf("required VPN DNS: %w", err)
	}
	if s.DefaultGateway {
		return "", fmt.Errorf("dns: %w (default_gateway: the connection stops rather than leave DNS lookups outside the VPN)", err)
	}
	if len(s.DNSDomains) == 0 {
		return fmt.Sprintf("DNS of the VPN not set (%v): names are resolved by the usual DNS servers", err), nil
	}
	return fmt.Sprintf("DNS of the VPN not set (%v): names in %s are resolved by the usual DNS servers", err, strings.Join(s.DNSDomains, ", ")), nil
}

var invalidChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// InterfaceName はプロファイル名から Linux のインターフェース名 (15 文字以内) を作る。
func InterfaceName(profile string) string {
	n := "rsc-" + invalidChars.ReplaceAllString(strings.ToLower(profile), "")
	if len(n) > 15 {
		n = n[:15]
	}
	return n
}

// halfDefaults は元のデフォルトルートを消さずに全トラフィックを奪う 2 経路。
var halfDefaults = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/1"),
	netip.MustParsePrefix("128.0.0.0/1"),
}

// ipv6Halves are the routes that refuse IPv6 outside the local networks while the VPN is the
// default gateway: they win over the IPv6 default route, and the local networks have more specific
// routes.
var ipv6Halves = []string{"::/1", "8000::/1"}

// keptRoutesFile records the routes resecon adds that do not go away with the virtual NIC: with
// default_gateway, the host routes that keep the VPN server and proxy on the normal connection, and
// the IPv6 block. CleanupStale removes what a killed daemon left behind. Only one profile at a time
// can be the default gateway, so the record is that profile's. /var/run is emptied at boot, like
// the routing table.
var keptRoutesFile = "/var/run/resecon-routes"

// writeKeptRoutes records entries ("host 203.0.113.5", "inet6 ::/1").
func writeKeptRoutes(entries []string, logf func(string, ...any)) {
	if err := os.WriteFile(keptRoutesFile, []byte(strings.Join(entries, "\n")+"\n"), 0o644); err != nil {
		logf("record routes: %v (if the daemon is killed, they stay until the next restart)", err)
	}
}

// recordedKeptRoutes reads the record: host routes and IPv6 blocking routes (only routes resecon
// adds), and whether there was a record.
func recordedKeptRoutes() (hosts []netip.Addr, ipv6 []string, ok bool) {
	b, err := os.ReadFile(keptRoutesFile)
	if err != nil {
		return nil, nil, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		kind, v, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch kind {
		case "host":
			if a, err := netip.ParseAddr(v); err == nil && a.Is4() {
				hosts = append(hosts, a)
			}
		case "inet6":
			if slices.Contains(ipv6Halves, v) {
				ipv6 = append(ipv6, v)
			}
		}
	}
	return hosts, ipv6, true
}

// viaGateway は経路 p を VPN 側ゲートウェイ経由にすべきか。
// p が自分のサブネットに収まる (サブネット以下の広さ) ならゲートウェイ不要 (直接届く)。
func viaGateway(addr netip.Prefix, p netip.Prefix) bool {
	return !(addr.Masked().Contains(p.Addr()) && p.Bits() >= addr.Bits())
}

// HostAddr は net.Addr から IP を取り出す。
func HostAddr(a net.Addr) netip.Addr {
	if ap, err := netip.ParseAddrPort(a.String()); err == nil {
		return ap.Addr().Unmap()
	}
	return netip.Addr{}
}
