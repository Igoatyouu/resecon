package l2

import (
	"net"
	"net/netip"
	"reflect"
	"testing"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/rfc1035label"
)

func route(dst, gw string) *dhcpv4.Route {
	_, n, _ := net.ParseCIDR(dst)
	return &dhcpv4.Route{Dest: n, Router: net.ParseIP(gw).To4()}
}

func ack(t *testing.T, opts ...dhcpv4.Option) *dhcpv4.DHCPv4 {
	t.Helper()
	mods := []dhcpv4.Modifier{
		dhcpv4.WithMessageType(dhcpv4.MessageTypeAck),
		dhcpv4.WithYourIP(net.IPv4(10, 0, 0, 5)),
		dhcpv4.WithOption(dhcpv4.OptSubnetMask(net.CIDRMask(24, 32))),
	}
	for _, o := range opts {
		mods = append(mods, dhcpv4.WithOption(o))
	}
	m, err := dhcpv4.New(mods...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLeaseClasslessRoutes(t *testing.T) {
	want := []Route{
		{Dst: netip.MustParsePrefix("192.168.122.0/24"), Gateway: netip.MustParseAddr("10.0.0.1")},
		{Dst: netip.MustParsePrefix("10.20.0.0/16"), Gateway: netip.MustParseAddr("10.0.0.254")},
	}
	rs := []*dhcpv4.Route{route("192.168.122.0/24", "10.0.0.1"), route("10.20.0.0/16", "10.0.0.254")}

	t.Run("option 121", func(t *testing.T) {
		l, err := leaseFromAck(ack(t, dhcpv4.OptClasslessStaticRoute(rs...)))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(l.Routes, want) {
			t.Fatalf("routes = %v, want %v", l.Routes, want)
		}
	})

	t.Run("option 249 (Microsoft) when 121 is absent", func(t *testing.T) {
		ms := dhcpv4.OptGeneric(dhcpv4.GenericOptionCode(249), dhcpv4.Routes(rs).ToBytes())
		l, err := leaseFromAck(ack(t, ms))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(l.Routes, want) {
			t.Fatalf("routes = %v, want %v", l.Routes, want)
		}
	})

	t.Run("121 wins over 249", func(t *testing.T) {
		ms := dhcpv4.OptGeneric(dhcpv4.GenericOptionCode(249), dhcpv4.Routes{route("172.16.0.0/12", "10.0.0.9")}.ToBytes())
		l, err := leaseFromAck(ack(t, dhcpv4.OptClasslessStaticRoute(rs...), ms))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(l.Routes, want) {
			t.Fatalf("routes = %v, want %v", l.Routes, want)
		}
	})
}

func TestLeaseSearchDomains(t *testing.T) {
	l, err := leaseFromAck(ack(t,
		dhcpv4.OptDomainName("corp.example"),
		dhcpv4.OptDomainSearch(&rfc1035label.Labels{Labels: []string{"lab.example", "corp.example"}}),
	))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"corp.example", "lab.example"}; !reflect.DeepEqual(l.Domains(), want) {
		t.Fatalf("Domains() = %v, want %v", l.Domains(), want)
	}
}

func TestLeaseWithoutPushedConfig(t *testing.T) {
	l, err := leaseFromAck(ack(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Routes) != 0 || len(l.Domains()) != 0 {
		t.Fatalf("expected no routes / domains, got %v %v", l.Routes, l.Domains())
	}
}

func TestLeaseRefusesNonContiguousMask(t *testing.T) {
	// net.IPMask.Size reports 0 bits for such a mask: it must not become a /0
	if l, err := leaseFromAck(ack(t, dhcpv4.OptSubnetMask(net.IPv4Mask(255, 0, 255, 0)))); err == nil {
		t.Fatalf("lease %v accepted", l.IP)
	}
	l, err := leaseFromAck(ack(t, dhcpv4.OptSubnetMask(net.IPv4Mask(128, 0, 0, 0))))
	if err != nil || l.IP != netip.MustParsePrefix("10.0.0.5/1") {
		t.Fatalf("lease = %v, %v; want 10.0.0.5/1 (refused later by the engine)", l, err)
	}
}
