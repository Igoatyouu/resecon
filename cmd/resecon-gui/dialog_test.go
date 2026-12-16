package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/Igoatyouu/resecon/internal/api"
	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
)

// fakeDaemon records the requests the app sends.
type fakeDaemon struct {
	mu      sync.Mutex
	trusted []string
	puts    []config.Profile
}

func (f *fakeDaemon) Profiles() []config.Profile { return nil }
func (f *fakeDaemon) PutProfile(_ string, p config.Profile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts = append(f.puts, p)
	return nil
}
func (f *fakeDaemon) DeleteProfile(string) error    { return nil }
func (f *fakeDaemon) MoveProfile(string, int) error { return nil }
func (f *fakeDaemon) TrustCert(name, fp, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trusted = append(f.trusted, name+" "+fp+" "+password)
	return nil
}

func (f *fakeDaemon) trustedList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.trusted...)
}

// newTestGUI is the app with Fyne's test driver (no display), talking to a fake daemon with one
// profile, "office".
func newTestGUI(t *testing.T) (*gui, *fakeDaemon, *engine.Manager) {
	t.Helper()
	dir, err := os.MkdirTemp("", "rsc") // short: Unix socket paths are limited to about 100 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	m := engine.NewManager()
	m.Logf = t.Logf
	m.Apply(&config.Config{Profiles: []config.Profile{{Name: "office", Server: "127.0.0.1:1", Hub: "VPN", User: "u",
		Mode: config.ModeSocks, Socks: config.Socks{Listen: "127.0.0.1:0"}}}})
	t.Cleanup(m.Close)
	d := &fakeDaemon{}
	srv := &api.Server{Manager: m, Store: d}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	g := &gui{app: test.NewTempApp(t), client: api.NewClient(sock), poll: make(chan struct{}, 1),
		editors: map[string]*profileEditor{}, opening: map[string]bool{}, certShown: map[string]bool{}}
	return g, d, m
}

func walk(o fyne.CanvasObject, f func(fyne.CanvasObject)) {
	f(o)
	switch x := o.(type) {
	case *fyne.Container:
		for _, c := range x.Objects {
			walk(c, f)
		}
	case fyne.Widget:
		for _, c := range test.WidgetRenderer(x).Objects() {
			walk(c, f)
		}
	}
}

func texts(o fyne.CanvasObject) string {
	var b strings.Builder
	walk(o, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok {
			b.WriteString(l.Text + "\n")
		}
	})
	return b.String()
}

func button(o fyne.CanvasObject, text string) *widget.Button {
	var found *widget.Button
	walk(o, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == text {
			found = b
		}
	})
	return found
}

func topDialog(t *testing.T, w fyne.Window) fyne.CanvasObject {
	t.Helper()
	top := w.Canvas().Overlays().Top()
	if top == nil {
		t.Fatal("no dialog shown")
	}
	return top
}

func passwordEntry(o fyne.CanvasObject) *widget.Entry {
	var found *widget.Entry
	walk(o, func(o fyne.CanvasObject) {
		if e, ok := o.(*widget.Entry); ok && e.Password {
			found = e
		}
	})
	return found
}

func refused(problem string) engine.Status {
	return engine.Status{Name: "office", State: engine.StateFailed, Since: time.Now(), PasswordSaved: true, Cert: &engine.CertInfo{
		Problem: problem, SHA256: strings.Repeat("ab", 32), Subject: "CN=vpn.example.com", Issuer: "CN=vpn.example.com",
		NotAfter: time.Now().AddDate(1, 0, 0)}}
}

func TestUntrustedCertificateDialogPinsAndConnects(t *testing.T) {
	g, d, m := newTestGUI(t)
	s := refused(engine.CertUntrusted)
	g.showCertPrompts([]engine.Status{s})
	top := topDialog(t, g.manager.w)
	if txt := texts(top); !strings.Contains(txt, fingerprintLines(s.Cert.SHA256)) || !strings.Contains(txt, "office") {
		t.Errorf("dialog text:\n%s", txt)
	}
	b := button(top, i18n.T("cert.trust"))
	if b == nil {
		t.Fatal("no Trust button")
	}
	// The profile has a saved password: the dialog asks for it, and sends what was typed
	pw := passwordEntry(top)
	if pw == nil {
		t.Fatal("no password field in the dialog")
	}
	pw.SetText("typed")
	test.Tap(b)
	for deadline := time.Now().Add(5 * time.Second); len(d.trustedList()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the certificate was not sent to the daemon")
		}
	}
	if got, want := d.trustedList(), []string{"office " + s.Cert.SHA256 + " typed"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("trusted %q, want %q", got, want)
	}
	// Then it connects
	for deadline := time.Now().Add(5 * time.Second); m.Status()[0].State == engine.StateDisconnected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("did not connect after trusting")
		}
	}
}

func TestUntrustedCertificateDialogAnonymousProfile(t *testing.T) {
	g, _, _ := newTestGUI(t)
	s := refused(engine.CertUntrusted)
	s.PasswordSaved = false
	g.showCertPrompts([]engine.Status{s})
	if passwordEntry(topDialog(t, g.manager.w)) != nil {
		t.Error("asks for a password the profile does not have")
	}
}

func TestChangedCertificateDialogOffersNoTrust(t *testing.T) {
	g, _, _ := newTestGUI(t)
	s := refused(engine.CertChanged)
	g.showCertPrompts([]engine.Status{s})
	top := topDialog(t, g.manager.w)
	if !strings.Contains(texts(top), fingerprintLines(s.Cert.SHA256)) {
		t.Errorf("fingerprint not shown:\n%s", texts(top))
	}
	if button(top, i18n.T("cert.trust")) != nil {
		t.Error("a changed certificate can be trusted with one click")
	}
}

func TestNewProfileChecksTheCertificate(t *testing.T) {
	g, _, _ := newTestGUI(t)
	e := newProfileEditor(g, nil)
	if e.insecure.Checked {
		t.Fatal("new profiles start without certificate check")
	}
	// Ticking the box asks first; Cancel leaves the check on
	e.insecure.SetChecked(true)
	top := topDialog(t, e.w)
	b := button(top, i18n.T("btn.cancel"))
	if b == nil {
		t.Fatalf("no Cancel button in:\n%s", texts(top))
	}
	test.Tap(b)
	if e.insecure.Checked {
		t.Error("the check is off after Cancel")
	}
}

func TestEditorAsksForThePasswordWhenTheServerChanges(t *testing.T) {
	g, d, _ := newTestGUI(t)
	orig := config.Profile{Name: "office", Server: "vpn.example.com:443", Hub: "VPN", User: "u", PasswordSet: true, Mode: config.ModeSocks,
		Socks: config.Socks{Listen: "127.0.0.1:1080"}}
	e := newProfileEditor(g, &orig)
	e.server.SetText("evil.example.com:443")
	e.save()
	top := topDialog(t, e.w)
	// The error dialog capitalizes the message
	if !strings.Contains(strings.ToLower(texts(top)), "enter the password again") {
		t.Errorf("dialog:\n%s", texts(top))
	}
	time.Sleep(100 * time.Millisecond)
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.puts) != 0 {
		t.Errorf("the profile was sent to the daemon: %+v", d.puts)
	}
}

// Properties open, Connect, Trust and Connect, then Save in the same window: the save must keep the
// pin just made, not the check the window was opened with.
func TestOpenEditorFollowsATrust(t *testing.T) {
	g, d, _ := newTestGUI(t)
	orig := config.Profile{Name: "office", Server: "vpn.example.com:443", Hub: "VPN", User: "u", PasswordSet: true,
		Mode: config.ModeSocks, Socks: config.Socks{Listen: "127.0.0.1:1080"}}
	e := newProfileEditor(g, &orig)
	g.editors["office"] = e
	// Fyne's test driver runs UI updates on the goroutine that asks for them: wait for the trust
	// to reach the window before reading it
	done := make(chan string, 1)
	g.trustDone = done

	s := refused(engine.CertUntrusted)
	g.showCertPrompts([]engine.Status{s})
	top := topDialog(t, g.manager.w)
	passwordEntry(top).SetText("typed")
	test.Tap(button(top, i18n.T("cert.trust")))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the trust did not reach the open window")
	}
	if e.cert.Text != s.Cert.SHA256 || e.insecure.Checked {
		t.Errorf("cert field %q, insecure %v", e.cert.Text, e.insecure.Checked)
	}
	e.save()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		d.mu.Lock()
		n := len(d.puts)
		d.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("save refused: %s", texts(topDialog(t, e.w)))
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if p := d.puts[0]; p.CertSHA256 != s.Cert.SHA256 || !p.PasswordSet {
		t.Errorf("saved %+v", p)
	}
}

func TestNewProfileDoesNotStorePasswordByDefault(t *testing.T) {
	g, _, _ := newTestGUI(t)
	e := newProfileEditor(g, nil)
	if !e.askPassword.Checked || !e.password.Disabled() || !e.autoConnect.Disabled() {
		t.Error("new profile saves credentials by default")
	}
}
