package engine

import (
	"net/netip"
	"reflect"
	"testing"

	"github.com/mikuta0407/secon/internal/config"
	"github.com/mikuta0407/secon/internal/l2"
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
