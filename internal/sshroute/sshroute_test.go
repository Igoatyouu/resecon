package sshroute

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/netip"
	"strings"
	"testing"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
)

func TestKey(t *testing.T) {
	for name, want := range map[string]string{
		"algo-rdv":    "algo-rdv",
		"staging_rdv": "staging_rdv",
		"qard":        "qard",
	} {
		if got := Key(name); got != want {
			t.Errorf("Key(%q) = %q, want %q", name, got, want)
		}
	}
	if k := Key("WITBE Paris"); !strings.HasPrefix(k, "witbe-paris-") || len(k) != len("witbe-paris-")+12 {
		t.Errorf("Key(WITBE Paris) = %q", k)
	}
	// The same file on a case-insensitive disk: they must differ
	if Key("Algo") == Key("algo") {
		t.Error("Algo and algo have the same key")
	}
	if Key("a b") == Key("a-b") || Key("a b") == Key("a_b") {
		t.Error("a b shares a key with a-b or a_b")
	}
	for _, name := range []string{"", "..", "../../etc/passwd", "-rf", "x'; rm -rf ~; '", "x\ny", "%h%d", "é", strings.Repeat("a", 300)} {
		k := Key(name)
		if !ValidKey(k) || strings.ContainsAny(k, "/.%'\" ") || len(k) > 48 {
			t.Errorf("Key(%q) = %q: not a safe key", name, k)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		b := make([]byte, r.IntN(40))
		for i := range b {
			b[i] = byte(r.IntN(256))
		}
		if k := Key(string(b)); !ValidKey(k) {
			t.Fatalf("Key(%q) = %q: not a valid key", b, k)
		}
	}
}

func TestValidHost(t *testing.T) {
	for _, h := range []string{"172.27.226.108", "host.example.com", "my_host", "web-1", "fe80::1", "host."} {
		if !ValidHost(h) {
			t.Errorf("ValidHost(%q) = false", h)
		}
	}
	for _, h := range []string{"", "-oProxyCommand=x", "a'b", "a b", "$(touch x)", "a;b", "a*b", "a\nb", "a`b`", "a|b", "a&b", "a\"b", "a\\b", ".", "-", "a/b", strings.Repeat("a", 254)} {
		if ValidHost(h) {
			t.Errorf("ValidHost(%q) = true", h)
		}
	}
}

func TestProfiles(t *testing.T) {
	st := []engine.Status{
		{Name: "staging", Mode: config.ModeNIC, State: engine.StateConnected, Interface: "utun6", Address: "172.27.226.53/24", Networks: []string{"10.20.0.0/16", "0.0.0.0/1", "bad"}},
		{Name: "algo", Mode: config.ModeNIC, State: engine.StateDisconnected, Address: "172.27.226.9/24"},
		{Name: "socks", Mode: config.ModeSocks, State: engine.StateConnected, Address: "10.1.1.1/24"},
		{Name: "noiface", Mode: config.ModeNIC, State: engine.StateConnected, Address: "10.2.2.2/24"},
		// A public subnet (default_gateway) and public routes (accept_public_routes) are not counted
		{Name: "public", Mode: config.ModeNIC, State: engine.StateConnected, Interface: "utun9", Address: "203.0.113.7/24", Networks: []string{"8.0.0.0/8", "10.0.0.0/7", "100.64.0.0/10"}},
	}
	ps := Profiles(st)
	if len(ps) != 2 || ps[0].Name != "staging" || ps[0].Interface != "utun6" || ps[1].Name != "public" {
		t.Fatalf("Profiles = %+v", ps)
	}
	if len(ps[1].Networks) != 1 || ps[1].Networks[0] != netip.MustParsePrefix("100.64.0.0/10") {
		t.Errorf("public profile: Networks = %v, want only 100.64.0.0/10", ps[1].Networks)
	}
	want := []netip.Prefix{netip.MustParsePrefix("172.27.226.0/24"), netip.MustParsePrefix("10.20.0.0/16")}
	if len(ps[0].Networks) != 2 || ps[0].Networks[0] != want[0] || ps[0].Networks[1] != want[1] {
		t.Errorf("Networks = %v, want %v (no 0.0.0.0/1)", ps[0].Networks, want)
	}
}

type fakeResolver map[string][]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	addrs, ok := f[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	var out []netip.Addr
	for _, a := range addrs {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

func prof(name, iface string, nets ...string) Profile {
	p := Profile{Name: name, Interface: iface}
	for _, n := range nets {
		p.Networks = append(p.Networks, netip.MustParsePrefix(n))
	}
	return p
}

func TestLookup(t *testing.T) {
	staging := prof("staging", "utun6", "172.27.226.0/24")
	algo := prof("algo", "utun7", "10.0.0.0/8")
	lab := prof("lab", "utun8", "10.1.0.0/16")
	// The system's routes: what is not listed goes through en0
	routes := map[string]string{"172.27.226.108": "utun6", "10.5.5.5": "utun7", "10.1.2.3": "utun8", "10.1.2.4": "utun8"}
	route := func(a netip.Addr) (string, error) {
		if i, ok := routes[a.String()]; ok {
			return i, nil
		}
		return "en0", nil
	}
	res := fakeResolver{
		"box.staging": {"172.27.226.108"},
		"two.lab":     {"10.1.2.3", "10.1.2.4"},
		"split":       {"10.1.2.3", "10.5.5.5"},
		"dual":        {"10.1.2.3", "fd00::1"},
		"public":      {"140.82.121.4"},
	}
	ps := []Profile{staging, algo, lab}
	for _, tc := range []struct {
		host, want string // want "" = no profile
	}{
		{"172.27.226.108", "staging"},
		{"box.staging", "staging"},
		{"10.5.5.5", "algo"},
		{"10.1.2.3", "lab"}, // the most precise network wins
		{"two.lab", "lab"},
		{"split", ""},            // two profiles
		{"dual", ""},             // an IPv6 address goes outside the VPN
		{"public", ""},           // no profile
		{"172.27.226.7", ""},     // in staging's subnet, but the system sends it through en0
		{"nosuch.example", ""},   // does not resolve
		{"-oProxyCommand=x", ""}, // not a host
		{"::ffff:172.27.226.108", "staging"},
	} {
		p, err := Lookup(context.Background(), tc.host, ps, res, route)
		if tc.want == "" {
			if err == nil {
				t.Errorf("Lookup(%s) = %s, want none", tc.host, p.Name)
			}
			continue
		}
		if err != nil || p.Name != tc.want {
			t.Errorf("Lookup(%s) = %q, %v; want %s", tc.host, p.Name, err, tc.want)
		}
	}

	// Two profiles hold the address as precisely: none is chosen, even if the system picks one
	other := prof("other", "utun9", "172.27.226.0/24")
	if p, err := Lookup(context.Background(), "172.27.226.108", []Profile{staging, other}, res, route); err == nil {
		t.Errorf("tie: Lookup = %s, want none", p.Name)
	}
	// A route lookup that fails is a no
	fail := func(netip.Addr) (string, error) { return "", errors.New("no route") }
	if _, err := Lookup(context.Background(), "172.27.226.108", ps, res, fail); err == nil {
		t.Error("failed route lookup: want an error")
	}
	// An invalid host is not resolved
	called := false
	spy := resolverFunc(func() { called = true })
	Lookup(context.Background(), "a;b", ps, spy, route)
	if called {
		t.Error("an invalid host was resolved")
	}
}

type resolverFunc func()

func (f resolverFunc) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	f()
	return nil, errors.New("no")
}
