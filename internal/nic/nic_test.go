package nic

import (
	"errors"
	"strings"
	"testing"
)

// With default_gateway every lookup must go through the VPN: a DNS that cannot be set stops the
// connection. Otherwise only the VPN's domains are concerned, and it is a warning.
func TestDNSFailure(t *testing.T) {
	err := errors.New("resolvectl not found")
	warning, fatal := dnsFailure(Settings{DefaultGateway: true}, err)
	if fatal == nil || warning != "" {
		t.Errorf("default_gateway: warning %q, error %v; want an error", warning, fatal)
	}
	warning, fatal = dnsFailure(Settings{DNSDomains: []string{"corp.example"}}, err)
	if fatal != nil || !strings.Contains(warning, "corp.example") || !strings.Contains(warning, "resolvectl not found") {
		t.Errorf("split tunnel: warning %q, error %v; want a warning naming the domain and the cause", warning, fatal)
	}
	if warning, _ := dnsFailure(Settings{}, err); warning == "" || strings.Contains(warning, " in ") {
		t.Errorf("no domains: warning %q", warning)
	}
}

func TestRequiredSplitDNSFailure(t *testing.T) {
	warning, fatal := dnsFailure(Settings{RequireDNS: true, DNSDomains: []string{"corp.example"}}, errors.New("unavailable"))
	if fatal == nil || warning != "" {
		t.Fatal("required VPN DNS failed open")
	}
}
