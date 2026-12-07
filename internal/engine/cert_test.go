package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/proto"
	"github.com/Igoatyouu/resecon/internal/secret"
)

// selfSignedServer is a TLS server whose certificate the system does not trust. It counts the
// connections it accepts.
func selfSignedServer(t *testing.T) (addr, fingerprint string, conns *atomic.Int32) {
	t.Helper()
	conns = new(atomic.Int32)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(srv.Certificate().Raw)
	return srv.Listener.Addr().String(), hex.EncodeToString(sum[:]), conns
}

func socksProfile(t *testing.T, server string) config.Profile {
	t.Helper()
	p := config.Profile{Name: "x", Server: server, Hub: "VPN", User: "u", Password: "pw",
		Mode: config.ModeSocks, Socks: config.Socks{Listen: "127.0.0.1:0"}}
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	return p
}

func startProfile(t *testing.T, p config.Profile) *Manager {
	t.Helper()
	m := NewManager()
	m.Logf = t.Logf
	t.Cleanup(m.Close)
	m.Apply(&config.Config{Profiles: []config.Profile{p}})
	if err := m.Connect(p.Name, ""); err != nil {
		t.Fatal(err)
	}
	return m
}

func waitState(t *testing.T, m *Manager, name string, want State) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		for _, s := range m.Status() {
			if s.Name == name && s.State == want {
				return s
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never reached %s: %+v", name, want, m.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestUntrustedCertificateStopsWithItsFingerprint(t *testing.T) {
	addr, fp, conns := selfSignedServer(t)
	m := startProfile(t, socksProfile(t, addr))
	st := waitState(t, m, "x", StateFailed)
	if st.Cert == nil || st.Cert.Problem != CertUntrusted || st.Cert.SHA256 != fp {
		t.Fatalf("cert = %+v, want untrusted %s", st.Cert, fp)
	}
	if st.CertCheck != config.CertCheckSystem {
		t.Errorf("CertCheck = %q", st.CertCheck)
	}
	// Retrying cannot help until someone looks at the certificate: the profile stays stopped
	time.Sleep(minBackoff + 500*time.Millisecond)
	if n := conns.Load(); n != 1 {
		t.Errorf("%d connections to the server, want 1 (no retry)", n)
	}
	if s := m.Status()[0]; s.State != StateFailed || s.Cert == nil {
		t.Errorf("status changed to %+v", s)
	}

	ci, p, err := m.PendingCert("x")
	if err != nil || ci == nil || ci.SHA256 != fp || p.Server != addr {
		t.Errorf("PendingCert = %+v, %+v, %v", ci, p, err)
	}
}

func TestChangedCertificateStops(t *testing.T) {
	addr, fp, _ := selfSignedServer(t)
	p := socksProfile(t, addr)
	p.CertSHA256 = strings.Repeat("00", 32)
	m := startProfile(t, p)
	st := waitState(t, m, "x", StateFailed)
	if st.Cert == nil || st.Cert.Problem != CertChanged || st.Cert.SHA256 != fp {
		t.Fatalf("cert = %+v, want changed %s", st.Cert, fp)
	}
	if st.CertCheck != config.CertCheckPinned {
		t.Errorf("CertCheck = %q", st.CertCheck)
	}
}

func TestReachableListenerFailsTheProfile(t *testing.T) {
	addr, _, conns := selfSignedServer(t)
	p := socksProfile(t, addr)
	p.Socks.Listen = "0.0.0.0:0"
	m := startProfile(t, p)
	st := waitState(t, m, "x", StateFailed)
	if !strings.Contains(st.Error, "other computers") {
		t.Errorf("error = %q", st.Error)
	}
	if conns.Load() != 0 {
		t.Error("connected to the server anyway")
	}
}

func TestTransportOptionsUseIPv4WithDefaultGateway(t *testing.T) {
	p := config.Profile{Server: "vpn.example.com:443", Mode: config.ModeNIC, NIC: config.NIC{DefaultGateway: true}, Insecure: true, CertSHA256: "ab"}
	o := transportOptions(p)
	if o.Network != "tcp4" || o.Server != p.Server || !o.InsecureSkipVerify || o.PinSHA256 != "ab" {
		t.Errorf("options = %+v", o)
	}
	p.NIC.DefaultGateway = false
	if o := transportOptions(p); o.Network != "" {
		t.Errorf("without default_gateway: network %q", o.Network)
	}
}

func TestStatusSaysWhetherAPasswordIsSaved(t *testing.T) {
	m := NewManager()
	defer m.Close()
	m.Apply(&config.Config{Profiles: []config.Profile{
		{Name: "a", Server: "s:443", Hub: "h", User: "u", Password: "pw", Mode: config.ModeSocks},
		{Name: "b", Server: "s:443", Hub: "h", User: "u", Mode: config.ModeSocks},
	}})
	st := m.Status()
	if !st[0].PasswordSaved || st[1].PasswordSaved {
		t.Errorf("PasswordSaved = %v, %v", st[0].PasswordSaved, st[1].PasswordSaved)
	}
}

// A RADIUS profile sends its password as is: even with the certificate check off it stops on the
// certificate until it is pinned, and the prompt says why.
func TestRadiusProfileNeedsAPinnedCertificate(t *testing.T) {
	addr, fp, _ := selfSignedServer(t)
	p := socksProfile(t, addr)
	p.Auth, p.Insecure = config.AuthRadius, true
	if o := transportOptions(p); !o.RequirePin {
		t.Error("RADIUS profile dials without RequirePin")
	}
	m := startProfile(t, p)
	st := waitState(t, m, "x", StateFailed)
	if st.Cert == nil || st.Cert.Problem != CertUntrusted || !st.Cert.PinRequired || st.Cert.SHA256 != fp {
		t.Fatalf("cert = %+v, want untrusted, pin required, %s", st.Cert, fp)
	}
	p.Auth = ""
	if o := transportOptions(p); o.RequirePin {
		t.Error("password profile dials with RequirePin")
	}
}

// A profile that does not save its password needs one to connect; it is kept in memory only
// while the profile runs.
func TestAskPasswordProfile(t *testing.T) {
	addr, _, _ := selfSignedServer(t)
	p := socksProfile(t, addr)
	p.Password, p.AskPassword = "", true
	m := NewManager()
	m.Logf = t.Logf
	t.Cleanup(m.Close)
	m.Apply(&config.Config{Profiles: []config.Profile{p}})
	if !m.Status()[0].AskPassword {
		t.Error("Status does not say the profile asks for its password")
	}
	if err := m.Connect("x", ""); !errors.Is(err, ErrPasswordRequired) {
		t.Fatalf("Connect without a password = %v, want ErrPasswordRequired", err)
	}
	if err := m.Connect("x", "typed"); err != nil {
		t.Fatal(err)
	}
	r, _ := m.get("x")
	if got := r.password(); got != "typed" {
		t.Errorf("password() = %q, want the typed one", got)
	}
	waitState(t, m, "x", StateFailed) // the self-signed certificate stops it
	if got := r.password(); got != "" {
		t.Errorf("password kept after the profile stopped: %q", got)
	}
}

// A profile that saves only its password's hash logs in with it; RADIUS and typed passwords are
// sent as they are.
func TestLoginConfig(t *testing.T) {
	h := proto.HashPassword("u", "secret")
	p := config.Profile{Hub: "VPN", User: "u", PasswordHash: hex.EncodeToString(h[:])}
	if l := mustLogin(t, p, ""); l.AuthType != proto.AuthPassword || !bytes.Equal(l.PasswordHash, h[:]) || l.Password != "" {
		t.Errorf("hash only: %+v", l)
	}
	p.PasswordHash = ""
	if l := mustLogin(t, p, ""); l.AuthType != proto.AuthAnonymous {
		t.Errorf("no password: %+v", l)
	}
	p.Auth = config.AuthRadius
	if l := mustLogin(t, p, "ad"); l.AuthType != proto.AuthPlainPassword || l.Password != "ad" {
		t.Errorf("RADIUS: %+v", l)
	}
	p.Auth, p.AskPassword = "", true
	if l := mustLogin(t, p, "typed"); l.AuthType != proto.AuthPassword || l.Password != "typed" || l.PasswordHash != nil {
		t.Errorf("typed: %+v", l)
	}
}

func mustLogin(t *testing.T, p config.Profile, password string) proto.LoginConfig {
	t.Helper()
	l, err := loginConfig(p, password)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// A profile that asks for its password never logs in anonymously, even if the password was
// forgotten (the profile stopped) while a reconnection was starting.
func TestLoginConfigNeverAnonymousForAskPassword(t *testing.T) {
	p := config.Profile{Hub: "VPN", User: "u", AskPassword: true}
	if l, err := loginConfig(p, ""); !errors.Is(err, ErrPasswordRequired) {
		t.Errorf("loginConfig = %+v, %v; want ErrPasswordRequired", l, err)
	}
}

// The SOCKS5 password is checked against its hash, or the password of a file not rewritten yet.
func TestSocksPasswordCheck(t *testing.T) {
	h, _ := secret.Hash("pw")
	for _, s := range []config.Socks{{PasswordHash: h}, {Password: "pw"}} {
		check := socksPasswordCheck(s)
		if !check("pw") || check("other") || check("") {
			t.Errorf("%+v: wrong check", s)
		}
	}
}
