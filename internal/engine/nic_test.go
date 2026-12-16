package engine

import (
	"net/netip"
	"reflect"
	"slices"
	"testing"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/l2"
	"github.com/Igoatyouu/resecon/internal/nic"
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
	s := nicSettings(config.Profile{Mode: config.ModeNIC, NIC: config.NIC{DNS: true}}, pushedLease(), nil, hostNetworks{})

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
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, l, nil, hostNetworks{})
	if len(s.DNS) != 0 {
		t.Errorf("DNS = %v; without domains the VPN DNS must not take over every lookup", s.DNS)
	}
}

func TestNICSettingsManualDNSDomainsWin(t *testing.T) {
	p := config.Profile{Mode: config.ModeNIC, NIC: config.NIC{DNS: true, DNSDomains: []string{"only.example"}}}
	s := nicSettings(p, pushedLease(), nil, hostNetworks{})
	if want := []string{"only.example"}; !reflect.DeepEqual(s.DNSDomains, want) {
		t.Errorf("DNSDomains = %v, want %v", s.DNSDomains, want)
	}
}

func TestNICSettingsSkipsRouteToVPNServer(t *testing.T) {
	server := netip.MustParseAddr("192.168.122.13")
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, pushedLease(), []netip.Addr{server}, hostNetworks{})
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
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, l, nil, hostNetworks{})
	want := []l2.Route{
		{Dst: netip.MustParsePrefix("192.168.122.0/24"), Gateway: gw},
		{Dst: netip.MustParsePrefix("10.0.0.0/8"), Gateway: gw},
	}
	if !reflect.DeepEqual(s.PushedRoutes, want) {
		t.Errorf("PushedRoutes = %v, want %v", s.PushedRoutes, want)
	}
}

// When VPN DNS is enabled, reject public suffixes sent by DHCP.
func TestNICSettingsRejectsPublicSuffixDomains(t *testing.T) {
	l := pushedLease()
	l.Domain = "com"
	// Names that are not in the public DNS (corp, lan, internal, home.arpa) cannot take public
	// names: hubs use them for split DNS
	l.Search = []string{"co.uk", "github.io", "fr.", "io", "rd.example", "Corp.Example.COM", "corp", "lan", "internal", "home.arpa"}
	s := nicSettings(config.Profile{Mode: config.ModeNIC, NIC: config.NIC{DNS: true}}, l, nil, hostNetworks{})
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
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, l, nil, hostNetworks{})
	if want := []string{"10.0.0.0/8", "172.16.0.0/12", "100.64.0.0/10"}; !reflect.DeepEqual(dsts(s.PushedRoutes), want) {
		t.Errorf("PushedRoutes = %v, want %v", dsts(s.PushedRoutes), want)
	}
	p := config.Profile{Mode: config.ModeNIC, NIC: config.NIC{AcceptPublicRoutes: true}}
	if s := nicSettings(p, l, nil, hostNetworks{}); len(s.PushedRoutes) != len(l.Routes) {
		t.Errorf("accept_public_routes: PushedRoutes = %v", dsts(s.PushedRoutes))
	}
}

func TestNICSettingsRejectsUnsafePushedDomains(t *testing.T) {
	l := pushedLease()
	l.Domain = "evil.example\nset State:/Network/Global/Proxies"
	l.Search = []string{"lab.example", "a b.example", `q"uote.example`}
	p := config.Profile{Mode: config.ModeNIC, NIC: config.NIC{DNS: true}}
	s := nicSettings(p, l, nil, hostNetworks{})
	if want := []string{"lab.example"}; !reflect.DeepEqual(s.DNSDomains, want) {
		t.Errorf("DNSDomains = %q, want %q", s.DNSDomains, want)
	}
}

func TestCheckLeaseSubnet(t *testing.T) {
	nicP := config.Profile{Mode: config.ModeNIC}
	public := nicP
	public.NIC.AcceptPublicRoutes = true
	gateway := nicP
	gateway.NIC.DefaultGateway = true
	for _, tc := range []struct {
		p      config.Profile
		subnet string
		ok     bool
	}{
		{nicP, "192.168.101.188/24", true},
		{nicP, "10.1.2.3/8", true},
		{nicP, "100.64.0.9/10", true},
		{nicP, "10.0.0.5/1", false},      // half of the Internet through the hub
		{nicP, "10.0.0.5/0", false},      // all of it
		{public, "10.0.0.5/7", false},    // wider than /8, whatever the settings
		{gateway, "10.0.0.5/1", false},   // also with default_gateway
		{nicP, "203.0.113.5/24", false},  // public
		{public, "203.0.113.5/24", true}, // public, accepted
		{gateway, "203.0.113.5/24", true},
		{nicP, "10.0.0.5/32", true},
	} {
		err := checkLeaseSubnet(tc.p, netip.MustParsePrefix(tc.subnet), hostNetworks{})
		if (err == nil) != tc.ok {
			t.Errorf("checkLeaseSubnet(%s, accept_public=%v, default_gateway=%v) = %v, want ok=%v", tc.subnet, tc.p.NIC.AcceptPublicRoutes, tc.p.NIC.DefaultGateway, err, tc.ok)
		}
	}
}

// A route or subnet from the hub must not take over the router or a DNS server of a network the
// computer is on, but may use other parts of a wide one.
func TestHubDoesNotTakeTheLocalRouterOrDNS(t *testing.T) {
	defer func(v bool) { equalPrefixWins = v }(equalPrefixWins)
	host := hostNetworks{
		Subnets: []netip.Prefix{
			netip.MustParsePrefix("192.168.1.0/24"), // home LAN
			netip.MustParsePrefix("10.0.0.0/8"),     // a wide guest Wi-Fi on another interface
			netip.MustParsePrefix("172.17.0.0/16"),  // a Docker bridge (no router of its own)
		},
		Gateways: []netip.Addr{netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("10.0.0.1")},
		DNS:      []netip.Addr{netip.MustParseAddr("192.168.1.53"), netip.MustParseAddr("10.7.99.21")},
	}
	p := config.Profile{Mode: config.ModeNIC}
	for _, linux := range []bool{false, true} {
		equalPrefixWins = linux
		for dst, ok := range map[string]bool{
			"192.168.1.1/32":   false,  // the router
			"192.168.1.0/25":   false,  // holds the router
			"192.168.1.128/25": true,   // other hosts of the LAN only
			"192.168.1.53/32":  false,  // the DNS server on the LAN
			"192.168.1.0/24":   !linux, // same size: wins on Linux only
			"192.168.0.0/16":   true,   // wider: the LAN route stays
			"10.0.0.0/24":      false,  // holds the guest Wi-Fi's router
			"10.7.99.0/24":     false,  // holds 10.7.99.21, a DNS server on the 10.0.0.0/8 interface
			"10.20.0.0/16":     true,   // part of the wide guest network: fine
			"172.17.8.0/24":    true,   // part of the Docker bridge: fine
			"169.254.0.0/16":   false,  // link-local
		} {
			if why := pushedRouteProblem(p, netip.MustParsePrefix(dst), nil, host); (why == "") != ok {
				t.Errorf("linux=%v: route %s: problem %q, want ok=%v", linux, dst, why, ok)
			}
			if err := checkLeaseSubnet(p, netip.MustParsePrefix(dst), host); (err == nil) != ok {
				t.Errorf("linux=%v: subnet %s: %v, want ok=%v", linux, dst, err, ok)
			}
		}
	}
	// A DNS server outside the local networks (a company's, reachable only through its VPN) is not
	// protected: the VPN must be able to route to it
	company := hostNetworks{Subnets: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}, DNS: []netip.Addr{netip.MustParseAddr("10.7.99.21")}}
	if why := pushedRouteProblem(p, netip.MustParsePrefix("10.7.99.0/24"), nil, company); why != "" {
		t.Errorf("route to the company DNS refused: %s", why)
	}
	gwP := p
	gwP.NIC.DefaultGateway = true
	if err := checkLeaseSubnet(gwP, netip.MustParsePrefix("192.168.1.0/25"), host); err == nil {
		t.Error("default_gateway: a subnet holding the LAN router accepted")
	}
	if err := checkLeaseSubnet(gwP, netip.MustParsePrefix("127.0.0.5/24"), hostNetworks{}); err == nil {
		t.Error("default_gateway: loopback subnet accepted")
	}
}

func TestParseNameservers(t *testing.T) {
	conf := "# generated\nnameserver 192.168.1.1\nnameserver 127.0.0.53\nnameserver 2001:db8::1\n  nameserver   10.0.0.53  \nsearch lan\n"
	want := []netip.Addr{netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("10.0.0.53")}
	if got := parseNameservers(conf); !reflect.DeepEqual(got, want) {
		t.Errorf("parseNameservers = %v, want %v", got, want)
	}
}

// With default_gateway and dns, a hub that gives no DNS server would leave every lookup outside the
// VPN: the connection fails.
func TestFullTunnelNeedsDNSServers(t *testing.T) {
	p := config.Profile{Mode: config.ModeNIC}
	p.NIC.DefaultGateway, p.NIC.DNS = true, true
	if err := fullTunnelDNSProblem(p, nic.Settings{}); err == nil {
		t.Error("default_gateway with dns and no DNS server was accepted")
	}
	if err := fullTunnelDNSProblem(p, nic.Settings{DNS: []netip.Addr{netip.MustParseAddr("10.0.0.53")}}); err != nil {
		t.Errorf("with a DNS server: %v", err)
	}
	p.NIC.DNS = false // the usual DNS servers on purpose
	if err := fullTunnelDNSProblem(p, nic.Settings{}); err != nil {
		t.Errorf("without dns: %v", err)
	}
}

func TestTunnelNetworks(t *testing.T) {
	got := tunnelNetworks([]netip.Prefix{
		netip.MustParsePrefix("10.20.0.0/16"),
		netip.MustParsePrefix("10.30.1.5/16"),
		netip.MustParsePrefix("192.168.122.0/24"),
		netip.MustParsePrefix("10.20.0.0/16"),
	})
	want := []string{"10.20.0.0/16", "10.30.0.0/16", "192.168.122.0/24"}
	if !slices.Equal(got, want) {
		t.Errorf("tunnelNetworks = %v, want %v", got, want)
	}
}

func TestManagedNetworkPolicy(t *testing.T) {
	p := config.Profile{Managed: true, Mode: config.ModeNIC}
	l := pushedLease()
	s := nicSettings(p, l, nil, hostNetworks{})
	if len(s.DNS) != 0 || len(s.DNSDomains) != 0 || len(s.PushedRoutes) != 0 {
		t.Errorf("unrequested DHCP changes: %+v", s)
	}
	p.NIC.DNS = true
	p.NIC.DNSDomains = []string{"corp.example"}
	p.NIC.Routes = []string{"10.79.0.0/16"}
	s = nicSettings(p, l, nil, hostNetworks{})
	if !slices.Equal(s.DNSDomains, p.NIC.DNSDomains) || len(s.DNS) != 1 || len(s.Routes) != 1 || len(s.PushedRoutes) != 0 {
		t.Errorf("managed settings: %+v", s)
	}
	if err := fullTunnelDNSProblem(p, nic.Settings{}); err == nil {
		t.Error("allowed missing split DNS")
	}
	p.NIC.DefaultGateway = true
	p.NIC.DNSDomains = nil
	if s := nicSettings(p, l, nil, hostNetworks{}); len(s.DNSDomains) != 0 {
		t.Errorf("got DHCP search domains %v", s.DNSDomains)
	}
}

func TestDisabledDNSIgnoresPushedDomains(t *testing.T) {
	s := nicSettings(config.Profile{Mode: config.ModeNIC}, pushedLease(), nil, hostNetworks{})
	if len(s.DNS) != 0 || len(s.DNSDomains) != 0 {
		t.Fatal("disabled VPN DNS changed system resolver")
	}
}

func TestManagedDNSNeedsTunnelRoute(t *testing.T) {
	p := config.Profile{Mode: config.ModeNIC, Managed: true, NIC: config.NIC{DNS: true, DNSDomains: []string{"corp.example"}}}
	s := nicSettings(p, pushedLease(), nil, hostNetworks{})
	if err := fullTunnelDNSProblem(p, s); err != nil {
		t.Fatal(err)
	}
	s.DNS = []netip.Addr{netip.MustParseAddr("10.55.1.1")}
	if err := fullTunnelDNSProblem(p, s); err == nil {
		t.Fatal("accepted off-tunnel DNS")
	}
	s.Routes = []netip.Prefix{netip.MustParsePrefix("10.55.0.0/16")}
	if err := fullTunnelDNSProblem(p, s); err != nil {
		t.Fatal(err)
	}
	s.DNS = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	s.DefaultGateway = true
	if err := fullTunnelDNSProblem(p, s); err == nil {
		t.Fatal("accepted a loopback resolver")
	}
}
