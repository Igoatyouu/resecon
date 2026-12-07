package transport

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// tlsServer is a TLS server with a self-signed certificate the system does not trust, like most
// SoftEther servers. It returns its address and the SHA-256 of its certificate.
func tlsServer(t *testing.T) (string, string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(srv.Certificate().Raw)
	return srv.Listener.Addr().String(), hex.EncodeToString(sum[:])
}

func dial(t *testing.T, opts Options) error {
	t.Helper()
	opts.Timeout = 5 * time.Second
	conn, err := Dial(context.Background(), opts)
	if err == nil {
		conn.Close()
	}
	return err
}

func TestDialUntrustedCertificateReportsItsFingerprint(t *testing.T) {
	addr, fp := tlsServer(t)
	err := dial(t, Options{Server: addr})
	var ue *UntrustedCertError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %v (%T), want *UntrustedCertError", err, err)
	}
	if ue.Fingerprint != fp {
		t.Errorf("fingerprint %s, want %s", ue.Fingerprint, fp)
	}
	if ue.Subject == "" || ue.NotAfter.IsZero() {
		t.Errorf("certificate details missing: %+v", ue)
	}
}

func TestDialPinnedCertificate(t *testing.T) {
	addr, fp := tlsServer(t)
	// The pin may be written with colons and in upper case, as tools usually print it
	pretty := strings.ToUpper(FormatFingerprint(fp))
	if err := dial(t, Options{Server: addr, PinSHA256: pretty}); err != nil {
		t.Fatalf("pinned certificate refused: %v", err)
	}
}

func TestDialPinMismatch(t *testing.T) {
	addr, fp := tlsServer(t)
	err := dial(t, Options{Server: addr, PinSHA256: strings.Repeat("00", 32)})
	var me *CertMismatchError
	if !errors.As(err, &me) {
		t.Fatalf("err = %v (%T), want *CertMismatchError", err, err)
	}
	if me.Fingerprint != fp {
		t.Errorf("fingerprint %s, want %s", me.Fingerprint, fp)
	}
}

func TestDialInsecureAcceptsAnyCertificate(t *testing.T) {
	addr, _ := tlsServer(t)
	if err := dial(t, Options{Server: addr, InsecureSkipVerify: true}); err != nil {
		t.Fatalf("insecure dial failed: %v", err)
	}
}

func TestFormatFingerprint(t *testing.T) {
	if got := FormatFingerprint("ab01ff"); got != "AB:01:FF" {
		t.Errorf("FormatFingerprint = %q", got)
	}
}

// With Network "tcp4", only IPv4 is used (default_gateway blocks IPv6 around the tunnel, so the
// tunnel itself must not run over IPv6).
func TestDialNetworkTCP4(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Listener = ln
	srv.StartTLS()
	defer srv.Close()
	addr := ln.Addr().String()
	var ue *UntrustedCertError
	if err := dial(t, Options{Server: addr}); !errors.As(err, &ue) {
		t.Fatalf("default network: %v, want to reach the server", err)
	}
	if err := dial(t, Options{Server: addr, Network: "tcp4"}); err == nil || errors.As(err, &ue) {
		t.Errorf("tcp4 reached an IPv6 address: %v", err)
	}
}

// trustedTLSServer is a TLS server whose certificate the client trusts, like one from a public
// authority: it returns Options that trust it.
func trustedTLSServer(t *testing.T) (Options, string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	sum := sha256.Sum256(srv.Certificate().Raw)
	return Options{Server: srv.Listener.Addr().String(), rootCAs: roots}, hex.EncodeToString(sum[:])
}

// RADIUS sends the password as is: its server certificate must be pinned, even one the system
// trusts and even with the check off. The refusal carries the fingerprint, to be pinned.
func TestDialRequirePin(t *testing.T) {
	opts, fp := trustedTLSServer(t)
	if err := dial(t, opts); err != nil {
		t.Fatalf("trusted certificate refused without RequirePin: %v", err)
	}
	for _, insecure := range []bool{false, true} {
		o := opts
		o.RequirePin, o.InsecureSkipVerify = true, insecure
		err := dial(t, o)
		var ue *UntrustedCertError
		if !errors.As(err, &ue) || !errors.Is(err, ErrPinRequired) {
			t.Fatalf("insecure=%v: err = %v (%T), want *UntrustedCertError with ErrPinRequired", insecure, err, err)
		}
		if ue.Fingerprint != fp || ue.Subject == "" {
			t.Errorf("insecure=%v: certificate %+v, want fingerprint %s", insecure, ue, fp)
		}
	}
	o := opts
	o.RequirePin, o.PinSHA256 = true, fp
	if err := dial(t, o); err != nil {
		t.Fatalf("pinned certificate refused with RequirePin: %v", err)
	}
}
