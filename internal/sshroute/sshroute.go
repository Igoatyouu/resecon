// Package sshroute tells which resecon profile reaches a host, so that SSH can keep apart the host
// keys of machines that share an address on two VPNs, and writes the SSH config that does it.
//
// Each nic profile gets its own known_hosts file. The SSH config runs 'resecon route --is <key>
// <host> <jump>' for each profile; for the profile whose command succeeds, SSH compares the host
// key with that profile's file and the usual known_hosts, never with another profile's file. A host
// that no connected profile reaches is compared with all of them. SSH still checks every host key:
// resecon only says which lists of keys to compare with.
package sshroute

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
)

// privateNets are the networks two VPNs may both use. Only addresses in them are matched to a
// profile: a public address belongs to one machine, wherever it is reached from, and a profile
// that routes public addresses (default_gateway, accept_public_routes) must not get their keys.
var privateNets = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"), // shared address space (RFC 6598)
}

// private says whether every address of n is in a private network.
func private(n netip.Prefix) bool {
	for _, p := range privateNets {
		if n.Bits() >= p.Bits() && p.Contains(n.Addr()) {
			return true
		}
	}
	return false
}

var (
	plainKey   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	notKeyChar = regexp.MustCompile(`[^a-z0-9]+`)
	hostName   = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9._-]*[A-Za-z0-9_.])?$`)
)

// Key is the name of a profile in the SSH config and in the name of its known_hosts file: the
// profile name if it is made of lowercase letters, digits, '-' and '_' only. Otherwise a cleaned
// name followed by a hash of the real one, so that "WITBE Paris" and "witbe-paris" (the same file
// on a case-insensitive disk) differ. A key never needs quoting in a shell or in the SSH config,
// and cannot leave its folder.
func Key(name string) string {
	if plainKey.MatchString(name) {
		return name
	}
	base := strings.Trim(notKeyChar.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(base) > 32 {
		base = strings.TrimRight(base[:32], "-")
	}
	sum := sha256.Sum256([]byte(name))
	h := hex.EncodeToString(sum[:6])
	if base == "" {
		return "p-" + h
	}
	return base + "-" + h
}

// ValidKey says whether k could be a key (see Key).
func ValidKey(k string) bool { return plainKey.MatchString(k) }

// ValidHost says whether h is a host name or an IP address, as SSH passes it: nothing a shell or
// a command line would read as anything else.
func ValidHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	return hostName.MatchString(h)
}

// Profile is a connected nic profile, as far as finding the one that reaches a host goes.
type Profile struct {
	Name      string
	Interface string
	Networks  []netip.Prefix // the private parts of its subnet and of the networks it routes
}

// Profiles returns the connected nic profiles of a daemon status.
func Profiles(st []engine.Status) []Profile {
	var out []Profile
	for _, s := range st {
		if s.Mode != config.ModeNIC || s.State != engine.StateConnected || s.Interface == "" {
			continue
		}
		p := Profile{Name: s.Name, Interface: s.Interface}
		for _, n := range append([]string{s.Address}, s.Networks...) {
			if pr, err := netip.ParsePrefix(n); err == nil && pr.Addr().Is4() && private(pr.Masked()) {
				if pr = pr.Masked(); !slices.Contains(p.Networks, pr) {
					p.Networks = append(p.Networks, pr)
				}
			}
		}
		if len(p.Networks) > 0 {
			out = append(out, p)
		}
	}
	return out
}

// RouteFunc returns the network interface the system sends packets to an address through.
type RouteFunc func(netip.Addr) (string, error)

// Resolver looks up the addresses of a host name (net.DefaultResolver; replaced in tests).
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Lookup returns the profile that reaches host. Every address of host must be a private IPv4
// address that one profile holds in its networks more precisely than any other profile, and that the
// system sends through that profile's interface; all addresses must give the same profile.
// Otherwise the error says why, and SSH keeps the usual known_hosts.
func Lookup(ctx context.Context, host string, ps []Profile, r Resolver, route RouteFunc) (Profile, error) {
	if !ValidHost(host) {
		return Profile{}, i18n.Errorf("route.invalidHost", host)
	}
	addrs, err := resolve(ctx, host, r)
	if err != nil {
		return Profile{}, err
	}
	var found *Profile
	for _, a := range addrs {
		p, err := find(a, ps, route)
		if err != nil {
			if len(addrs) > 1 {
				return Profile{}, i18n.Errorf("route.oneAddress", host, err)
			}
			return Profile{}, err
		}
		if found != nil && found.Name != p.Name {
			return Profile{}, i18n.Errorf("route.split", host, found.Name, p.Name)
		}
		found = &p
	}
	return *found, nil
}

func resolve(ctx context.Context, host string, r Resolver) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a.Unmap()}, nil
	}
	addrs, err := r.LookupNetIP(ctx, "ip", host)
	if err == nil && len(addrs) == 0 {
		err = errors.New("no address")
	}
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			err = errors.New(dnsErr.Err)
		}
		return nil, i18n.Errorf("route.resolve", host, err)
	}
	var out []netip.Addr
	for _, a := range addrs {
		if a = a.Unmap(); !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out, nil
}

// find returns the profile that reaches a (see Lookup).
func find(a netip.Addr, ps []Profile, route RouteFunc) (Profile, error) {
	if !a.Is4() {
		return Profile{}, i18n.Errorf("route.notIPv4", a)
	}
	best, bestBits, tie := -1, -1, false
	for i, p := range ps {
		bits := -1
		for _, n := range p.Networks {
			if n.Contains(a) && n.Bits() > bits {
				bits = n.Bits()
			}
		}
		switch {
		case bits < 0:
		case bits > bestBits:
			best, bestBits, tie = i, bits, false
		case bits == bestBits:
			tie = true
		}
	}
	switch {
	case best < 0:
		return Profile{}, i18n.Errorf("route.none", a)
	case tie:
		return Profile{}, i18n.Errorf("route.tie", a)
	}
	p := ps[best]
	ifname, err := route(a)
	if err != nil {
		return Profile{}, i18n.Errorf("route.system", a, err)
	}
	if ifname != p.Interface {
		// Another route wins over the profile's, such as the local network's: SSH would not
		// reach a host of that VPN
		return Profile{}, i18n.Errorf("route.otherInterface", a, p.Name, ifname, p.Interface)
	}
	return p, nil
}
