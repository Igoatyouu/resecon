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
		if got := nameKey(name); got != want {
			t.Errorf("nameKey(%q) = %q, want %q", name, got, want)
		}
	}
	if k := nameKey("WITBE Paris"); !strings.HasPrefix(k, "witbe-paris-") || len(k) != len("witbe-paris-")+12 {
		t.Errorf("nameKey(WITBE Paris) = %q", k)
	}
	// The same file on a case-insensitive disk: they must differ
	if nameKey("Algo") == nameKey("algo") {
		t.Error("Algo and algo have the same key")
	}
	if nameKey("a b") == nameKey("a-b") || nameKey("a b") == nameKey("a_b") {
		t.Error("a b shares a key with a-b or a_b")
	}

	// The key binds the name to the server and hub
	id := ID{Name: "algo-rdv", Server: "algo-rdv.lab.example:443", Hub: "RDV"}
	k := id.Key()
	if !strings.HasPrefix(k, "algo-rdv-") || len(k) != len("algo-rdv-")+16 || id.LegacyKey() != "algo-rdv" {
		t.Errorf("Key = %q, LegacyKey = %q", k, id.LegacyKey())
	}
	if (ID{Name: "algo-rdv", Server: "ALGO-RDV.lab.example:443", Hub: "rdv"}).Key() != k {
		t.Error("server and hub case changed the key")
	}
	for _, other := range []ID{
		{Name: "algo-rdv", Server: "other.example:443", Hub: "RDV"},      // same name, another server
		{Name: "algo-rdv", Server: "algo-rdv.lab.example:443", Hub: "X"}, // another hub
		{Name: "algo-rdv", Server: "algo-rdv.lab.example:4433", Hub: "RDV"},
		{Name: "algo", Server: "-rdv.lab.example:443", Hub: "RDV"},
		{Name: "algo-rdv", Server: "algo-rdv.lab.example:443RDV", Hub: ""}, // no ambiguity in the hash input
	} {
		if other.Key() == k {
			t.Errorf("%+v has the key of %+v", other, id)
		}
	}

	for _, name := range []string{"", "..", "../../etc/passwd", "-rf", "x'; rm -rf ~; '", "x\ny", "%h%d", "é", strings.Repeat("a", 300)} {
		k := ID{Name: name, Server: "s\x00'$(x)", Hub: "h\n"}.Key()
		if !ValidKey(k) || strings.ContainsAny(k, "/.%'\" ") || len(k) > 80 {
			t.Errorf("Key(%q) = %q: not a safe key", name, k)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		b := make([]byte, r.IntN(60))
		for i := range b {
			b[i] = byte(r.IntN(256))
		}
		if k := (ID{Name: string(b), Server: string(b), Hub: string(b)}).Key(); !ValidKey(k) {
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
	if ps[0].Key != (ID{Name: "staging"}).Key() {
		t.Errorf("Key = %q", ps[0].Key)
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

// TestSeveralVPNs follows a day with VPNs that share 172.27.226.0/24: each one alone, then two at
// once, as the status gives them.
func TestSeveralVPNs(t *testing.T) {
	staging := engine.Status{Name: "staging-rdv", Server: "staging.example:443", Hub: "RDV", Mode: config.ModeNIC, Address: "172.27.226.53/24", Interface: "utun6"}
	algo := engine.Status{Name: "algo-rdv", Server: "algo.example:443", Hub: "RDV", Mode: config.ModeNIC, Address: "172.27.226.55/24", Interface: "utun7"}
	paris := engine.Status{Name: "WITBE Paris", Server: "paris.example:443", Hub: "HQ", Mode: config.ModeNIC, Address: "10.176.1.177/24", Interface: "utun4", State: engine.StateConnected}
	with := func(s engine.Status, st engine.State) engine.Status { s.State = st; return s }
	res := fakeResolver{}
	// The system: the last VPN connected wins the shared /24 (macOS keeps the first route; either way
	// only one interface reaches it)
	routeVia := func(iface string) RouteFunc {
		return func(a netip.Addr) (string, error) {
			switch {
			case netip.MustParsePrefix("172.27.226.0/24").Contains(a):
				return iface, nil
			case netip.MustParsePrefix("10.176.1.0/24").Contains(a):
				return "utun4", nil
			}
			return "en0", nil
		}
	}
	keyOf := func(s engine.Status) string { return ID{s.Name, s.Server, s.Hub}.Key() }
	if keyOf(staging) == keyOf(algo) {
		t.Fatal("staging and algo share a key")
	}
	for _, tc := range []struct {
		name    string
		st      []engine.Status
		route   RouteFunc
		want    string // key for 172.27.226.108, "" = usual known_hosts
		warning bool
	}{
		{"staging alone", []engine.Status{with(staging, engine.StateConnected), with(algo, engine.StateDisconnected), paris}, routeVia("utun6"), keyOf(staging), false},
		{"algo alone", []engine.Status{with(staging, engine.StateDisconnected), with(algo, engine.StateConnected), paris}, routeVia("utun7"), keyOf(algo), false},
		{"both: resecon cannot tell", []engine.Status{with(staging, engine.StateConnected), with(algo, engine.StateConnected), paris}, routeVia("utun7"), "", true},
		{"none", []engine.Status{with(staging, engine.StateDisconnected), with(algo, engine.StateDisconnected), paris}, routeVia("en0"), "", false},
	} {
		ps := Profiles(tc.st)
		p, err := Lookup(context.Background(), "172.27.226.108", ps, res, tc.route)
		got := ""
		if err == nil {
			got = p.Key
		}
		if got != tc.want {
			t.Errorf("%s: key %q (%v), want %q", tc.name, got, err, tc.want)
		}
		w := Ambiguity(context.Background(), "172.27.226.108", "", ps, res, tc.route)
		if (w != "") != tc.warning {
			t.Errorf("%s: warning %q, want one: %v", tc.name, w, tc.warning)
		}
		// The other VPN is not disturbed
		if p, err := Lookup(context.Background(), "10.176.1.20", ps, res, tc.route); err != nil || p.Name != "WITBE Paris" {
			t.Errorf("%s: 10.176.1.20 = %q, %v", tc.name, p.Name, err)
		}
	}
}

func TestAmbiguity(t *testing.T) {
	staging := prof("staging", "utun6", "172.27.226.0/24")
	route := func(a netip.Addr) (string, error) {
		if a.String() == "172.27.226.7" {
			return "en0", nil // a more precise route elsewhere
		}
		return "utun6", nil
	}
	res := fakeResolver{"box": {"172.27.226.108"}, "pub": {"140.82.121.4"}, "lan": {"192.168.50.4"}}
	staging.Existing = []netip.Prefix{netip.MustParsePrefix("192.168.50.0/24")}
	ps := []Profile{staging}
	for _, tc := range []struct {
		host, jump string
		warn       bool
	}{
		{"172.27.226.108", "", false},       // reached through staging: nothing to say
		{"box", "", false},                  // same, by name
		{"172.27.226.108", "bastion", true}, // through a jump host
		{"box", "bastion", false},           // a name through a jump host is not resolved here
		{"lan", "", true},                   // a network the profile asked for already had a route
		{"172.27.226.7", "", true},          // another route wins
		{"pub", "", false},                  // in no profile's networks
		{"10.1.1.1", "", false},
		{"nosuch", "", false}, // does not resolve
		{"a;b", "", false},    // not a host
	} {
		w := Ambiguity(context.Background(), tc.host, tc.jump, ps, res, route)
		if (w != "") != tc.warn {
			t.Errorf("Ambiguity(%s, %q) = %q, want a warning: %v", tc.host, tc.jump, w, tc.warn)
		}
	}
}

func TestAmbiguityNoLookupThroughJump(t *testing.T) {
	var asked []string
	r := recordResolver{&asked}
	Ambiguity(context.Background(), "db.internal", "bastion", []Profile{prof("staging", "utun6", "10.0.0.0/8")}, r, func(netip.Addr) (string, error) { return "utun6", nil })
	if len(asked) != 0 {
		t.Errorf("resolved %v through a jump host", asked)
	}
}

type recordResolver struct{ asked *[]string }

func (r recordResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	*r.asked = append(*r.asked, host)
	return []netip.Addr{netip.MustParseAddr("10.1.1.1")}, nil
}

func TestPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"WITBE Paris":           "WITBE Paris",
		"é – ok":                "é – ok",
		"a\x1b[2Jb":             "a?[2Jb",
		"a\u009bb":              "a?b",
		"a\u202eb\u2066c\u2028": "a?b?c?",
		"a\rb\nc":               "a?b?c",
	} {
		if got := Printable(in); got != want {
			t.Errorf("Printable(%q) = %q, want %q", in, got, want)
		}
	}
}
