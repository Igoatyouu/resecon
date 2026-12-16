package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
)

// Ignore unrelated profile keys when recovering just the API section. Never
// silently discard a misspelled access control, even on a personal installation.
func (a *API) checkKeys(meta toml.MetaData, strict bool) error {
	for _, k := range meta.Undecoded() {
		if strict || len(k) != 0 && strings.EqualFold(k[0], "api") {
			return fmt.Errorf("unknown configuration key %q", k.String())
		}
	}
	return a.applyPolicy()
}

func (a *API) applyPolicy() error {
	if a.Managed {
		a.LockProfiles = true
		if strings.TrimSpace(a.Group) == "" || a.Socket != "" {
			return errors.New("managed mode requires an explicit api.group and the default system socket")
		}
	}
	return nil
}

func (p Profile) checkManaged() error {
	pin, err := hex.DecodeString(p.CertSHA256)
	switch {
	case err != nil || len(pin) != sha256.Size || p.Insecure:
		return errors.New("set cert_sha256 to the verified SHA-256 fingerprint and enable certificate verification")
	case !p.AskPassword:
		return errors.New("set ask_password = true")
	case p.Proxy != "" && p.ProxyURL().User != nil:
		return errors.New("HTTP proxy credentials are not allowed")
	case len(p.Forwards) != 0:
		return errors.New("unauthenticated port forwards are not allowed")
	case p.Socks.AllowRemote || p.Mode == ModeSocks && (p.Socks.Username == "" || !p.Socks.HasPassword()):
		return errors.New("use a local SOCKS5 listener with a user name and password")
	case p.NIC.AcceptPublicRoutes:
		return errors.New("accept_public_routes is not allowed")
	case p.NIC.DefaultGateway && !p.NIC.DNS:
		return errors.New("default_gateway requires dns = true")
	case p.NIC.DNS && !p.NIC.DefaultGateway && len(p.NIC.DNSDomains) == 0:
		return errors.New("set dns_domains for split DNS")
	}
	if err := p.CheckListeners(); err != nil {
		return err
	}
	return p.CheckNewPrivilegedPorts(nil)
}
