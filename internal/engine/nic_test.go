package engine

import (
	"net/netip"
	"reflect"
	"testing"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/l2"
)

func pushedLease() *l2.Lease {
	return &l2.Lease{
		IP:     netip.MustParsePrefix("192.168.101.188/24"),
		DNS:    []netip.Addr{netip.MustParseAddr("192.168.101.10")},
		Domain: "rd.example",
		Search: []string{"rd.example", "lab.example"},
		Routes: []l2.Route{
			{Dst: netip.MustParsePrefix("192.168.122.0/24"), Gateway: netip.MustParseAddr("192.168.101.1")},
			{Dst: netip.MustParsePrefix("0.0.0.0/0"), Gateway: netip.MustParseAddr("192.168.101.1")},
		},
	}
}

func TestNICSettingsAppliesPushedConfig(t *testing.T) {
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, pushedLease(), nil)

	wantRoutes := []l2.Route{{Dst: netip.MustParsePrefix("192.168.122.0/24"), Gateway: netip.MustParseAddr("192.168.101.1")}}
	if !reflect.DeepEqual(s.PushedRoutes, wantRoutes) {
		t.Errorf("PushedRoutes = %v, want %v (default route must be left to default_gateway)", s.PushedRoutes, wantRoutes)
	}
	if want := []netip.Addr{netip.MustParseAddr("192.168.101.10")}; !reflect.DeepEqual(s.DNS, want) {
		t.Errorf("DNS = %v, want %v", s.DNS, want)
	}
	if want := []string{"rd.example", "lab.example"}; !reflect.DeepEqual(s.DNSDomains, want) {
		t.Errorf("DNSDomains = %v, want %v", s.DNSDomains, want)
	}
}

func TestNICSettingsNoDomainsLeavesSystemDNS(t *testing.T) {
	l := pushedLease()
	l.Domain, l.Search = "", nil
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, l, nil)
	if len(s.DNS) != 0 {
		t.Errorf("DNS = %v; without domains the VPN DNS must not take over every lookup", s.DNS)
	}
}

func TestNICSettingsManualDNSDomainsWin(t *testing.T) {
	p := config.Profile{Mode: config.ModeNIC, NIC: config.NIC{DNS: true, DNSDomains: []string{"only.example"}}}
	s := nicSettings(p, pushedLease(), nil)
	if want := []string{"only.example"}; !reflect.DeepEqual(s.DNSDomains, want) {
		t.Errorf("DNSDomains = %v, want %v", s.DNSDomains, want)
	}
}

func TestNICSettingsSkipsRouteToVPNServer(t *testing.T) {
	server := netip.MustParseAddr("192.168.122.13")
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, pushedLease(), []netip.Addr{server})
	for _, r := range s.PushedRoutes {
		if r.Dst.Contains(server) {
			t.Fatalf("route %v would send the VPN connection into its own tunnel", r)
		}
	}
}

func TestNICSettingsDropsWidePushedRoutes(t *testing.T) {
	l := pushedLease()
	gw := netip.MustParseAddr("192.168.101.1")
	l.Routes = append(l.Routes,
		l2.Route{Dst: netip.MustParsePrefix("0.0.0.0/1"), Gateway: gw},
		l2.Route{Dst: netip.MustParsePrefix("128.0.0.0/1"), Gateway: gw},
		l2.Route{Dst: netip.MustParsePrefix("64.0.0.0/7"), Gateway: gw},
		l2.Route{Dst: netip.MustParsePrefix("10.0.0.0/8"), Gateway: gw},
	)
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, l, nil)
	want := []l2.Route{
		{Dst: netip.MustParsePrefix("192.168.122.0/24"), Gateway: gw},
		{Dst: netip.MustParsePrefix("10.0.0.0/8"), Gateway: gw},
	}
	if !reflect.DeepEqual(s.PushedRoutes, want) {
		t.Errorf("PushedRoutes = %v, want %v", s.PushedRoutes, want)
	}
}

// A domain pushed by the hub sends the lookups of every name under it to the hub's DNS server, even
// when "Use the VPN's DNS" is off: a top-level domain such as "com" would take most of them.
func TestNICSettingsRejectsPublicSuffixDomains(t *testing.T) {
	l := pushedLease()
	l.Domain = "com"
	// Names that are not in the public DNS (corp, lan, internal, home.arpa) cannot take public
	// names: hubs use them for split DNS
	l.Search = []string{"co.uk", "github.io", "fr.", "io", "rd.example", "Corp.Example.COM", "corp", "lan", "internal", "home.arpa"}
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, l, nil)
	if want := []string{"rd.example", "Corp.Example.COM", "corp", "lan", "internal", "home.arpa"}; !reflect.DeepEqual(s.DNSDomains, want) {
		t.Errorf("DNSDomains = %q, want %q", s.DNSDomains, want)
	}
}

// Routes to public networks pushed by the hub (8.0.0.0/8 holds 8.8.8.8, a common DNS server) are
// only applied when the profile asks for them.
func TestNICSettingsPushedRoutesArePrivateByDefault(t *testing.T) {
	l := pushedLease()
	gw := netip.MustParseAddr("192.168.101.1")
	l.Routes = nil
	for _, r := range []string{"8.0.0.0/8", "1.0.0.0/8", "203.0.113.0/24", "10.0.0.0/8", "172.16.0.0/12", "100.64.0.0/10", "172.15.0.0/16"} {
		l.Routes = append(l.Routes, l2.Route{Dst: netip.MustParsePrefix(r), Gateway: gw})
	}
	dsts := func(rs []l2.Route) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Dst.String())
		}
		return out
	}
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, l, nil)
	if want := []string{"10.0.0.0/8", "172.16.0.0/12", "100.64.0.0/10"}; !reflect.DeepEqual(dsts(s.PushedRoutes), want) {
		t.Errorf("PushedRoutes = %v, want %v", dsts(s.PushedRoutes), want)
	}
	p := config.Profile{Mode: config.ModeNIC, NIC: config.NIC{AcceptPublicRoutes: true}}
	if s := nicSettings(p, l, nil); len(s.PushedRoutes) != len(l.Routes) {
		t.Errorf("accept_public_routes: PushedRoutes = %v", dsts(s.PushedRoutes))
	}
}

func TestNICSettingsRejectsUnsafePushedDomains(t *testing.T) {
	l := pushedLease()
	l.Domain = "evil.example\nset State:/Network/Global/Proxies"
	l.Search = []string{"lab.example", "a b.example", `q"uote.example`}
	for _, p := range []config.Profile{
		{Mode: config.ModeNIC},
		{Mode: config.ModeNIC, NIC: config.NIC{DNS: true}},
	} {
		s := nicSettings(p, l, nil)
		if want := []string{"lab.example"}; !reflect.DeepEqual(s.DNSDomains, want) {
			t.Errorf("dns=%v: DNSDomains = %q, want %q", p.NIC.DNS, s.DNSDomains, want)
		}
	}
}
