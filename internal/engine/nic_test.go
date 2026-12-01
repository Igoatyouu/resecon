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
