package sshroute

import (
	"bufio"
	"bytes"
	"errors"
	"net/netip"
	"os/exec"
	"strings"
)

// SystemRoute returns the interface macOS sends packets to a through, from route(8).
func SystemRoute(a netip.Addr) (string, error) {
	if !a.IsValid() {
		return "", errors.New("invalid address")
	}
	out, err := exec.Command("/sbin/route", "-n", "get", a.String()).Output()
	if err != nil {
		return "", errors.New("no route")
	}
	return routeInterface(out)
}

// routeInterface reads the interface in the output of 'route -n get'.
func routeInterface(out []byte) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), ":")
		if ok && k == "interface" && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	return "", errors.New("no route")
}
