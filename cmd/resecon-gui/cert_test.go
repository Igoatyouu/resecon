package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
)

func TestCertPromptsAskOncePerAttempt(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	refused := engine.Status{Name: "office", State: engine.StateFailed, Since: t0, Cert: &engine.CertInfo{Problem: engine.CertUntrusted, SHA256: "ab"}}
	st := []engine.Status{
		{Name: "ok", State: engine.StateConnected},
		{Name: "other error", State: engine.StateFailed, Error: "x"},
		refused,
	}
	shown := map[string]bool{}
	got := certPrompts(st, shown)
	if len(got) != 1 || got[0].Name != "office" {
		t.Fatalf("certPrompts = %+v", got)
	}
	shown[certPromptKey(got[0])] = true
	if got := certPrompts(st, shown); len(got) != 0 {
		t.Errorf("asked twice for the same attempt: %+v", got)
	}
	// Connecting again and failing again asks again
	refused.Since = t0.Add(time.Minute)
	if got := certPrompts([]engine.Status{refused}, shown); len(got) != 1 {
		t.Errorf("a new attempt was not asked about: %+v", got)
	}
}

func TestUncheckedProfiles(t *testing.T) {
	st := []engine.Status{
		{Name: "a", CertCheck: config.CertCheckOff},
		{Name: "b", CertCheck: config.CertCheckPinned},
		{Name: "c", CertCheck: config.CertCheckOff},
		{Name: "d", CertCheck: config.CertCheckSystem},
	}
	got := uncheckedProfiles(st, func(name string) bool { return name == "c" })
	if want := []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("uncheckedProfiles = %q, want %q", got, want)
	}
}

func TestProxyForSave(t *testing.T) {
	for _, c := range []struct {
		url, pw   string
		origSet   bool
		want      string
		wantKeep  bool
		wantError bool
	}{
		{"", "", false, "", false, false},
		{"http://proxy:8080", "", false, "http://proxy:8080", false, false},
		{"http://bob@proxy:8080", "s3cret", false, "http://bob:s3cret@proxy:8080", false, false},
		{"http://bob@proxy:8080", "", true, "http://bob@proxy:8080", true, false}, // keep the saved one
		{"http://bob:typed@proxy:8080", "", true, "http://bob:typed@proxy:8080", false, false},
		{"http://proxy:8080", "", true, "http://proxy:8080", false, false}, // user removed: no auth any more
		{"http://proxy:8080", "s3cret", false, "", false, true},            // a password needs a user name
	} {
		got, keep, err := proxyForSave(c.url, c.pw, c.origSet)
		if (err != nil) != c.wantError || got != c.want || keep != c.wantKeep {
			t.Errorf("proxyForSave(%q, %q, %v) = %q, %v, %v", c.url, c.pw, c.origSet, got, keep, err)
		}
	}
}

func TestReentryNeeded(t *testing.T) {
	orig := config.Profile{Name: "a", Server: "vpn.example.com:443", Hub: "VPN", User: "u", PasswordSet: true,
		Proxy: "http://bob@proxy:8080", ProxyPasswordSet: true}
	p := orig
	p.PasswordSet, p.ProxyPasswordSet = true, true
	if err := reentryNeeded(&orig, p); err != nil {
		t.Errorf("nothing sensitive changed: %v", err)
	}
	p.Server = "other.example.com"
	var re *config.ReentryError
	if err := reentryNeeded(&orig, p); !errors.As(err, &re) || re.Proxy {
		t.Errorf("server changed: %v", err)
	}
	p.Password, p.PasswordSet = "typed", false
	if err := reentryNeeded(&orig, p); err != nil {
		t.Errorf("password typed again: %v", err)
	}
	p.Proxy = "http://bob@other-proxy:8080"
	if err := reentryNeeded(&orig, p); !errors.As(err, &re) || !re.Proxy {
		t.Errorf("proxy changed: %v", err)
	}
	if err := reentryNeeded(nil, p); err != nil {
		t.Errorf("new profile: %v", err)
	}
}

func TestFingerprintLines(t *testing.T) {
	fp := strings.Repeat("ab", 32)
	got := fingerprintLines(fp)
	lines := strings.Split(got, "\n")
	if len(lines) != 2 || len(lines[0]) != 47 || !strings.HasPrefix(lines[0], "AB:AB") {
		t.Errorf("fingerprintLines = %q", got)
	}
}
