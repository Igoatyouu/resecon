//go:build !darwin && !linux

package sshroute

import (
	"errors"
	"net/netip"
)

// SystemRoute is not available on this system: no host is found to go through a profile.
func SystemRoute(netip.Addr) (string, error) {
	return "", errors.New("not supported on this system")
}
