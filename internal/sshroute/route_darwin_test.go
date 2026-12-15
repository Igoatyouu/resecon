package sshroute

import (
	"net/netip"
	"testing"
)

func TestRouteInterface(t *testing.T) {
	out := []byte(`   route to: 172.27.226.108
destination: 172.27.226.0
       mask: 255.255.255.0
  interface: utun6
      flags: <UP,DONE,STATIC,PRCLONING>
`)
	if i, err := routeInterface(out); err != nil || i != "utun6" {
		t.Errorf("routeInterface = %q, %v", i, err)
	}
	if _, err := routeInterface([]byte("route: writing to routing socket: not in table\n")); err == nil {
		t.Error("no interface: want an error")
	}
	// The real thing: the loopback goes through lo0
	if i, err := SystemRoute(netip.MustParseAddr("127.0.0.1")); err != nil || i != "lo0" {
		t.Errorf("SystemRoute(127.0.0.1) = %q, %v", i, err)
	}
}
