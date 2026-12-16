package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/proto"
)

// The tests may run as root (in a container) with their files in /tmp, which root does not own alone
func init() { checkConfigOwner = false }

// API から保存しても、手で追加してまだ reload していない接続設定が消えないこと。
// また、伏せたパスワードを空欄で送り返したら保存済みのものが残ること。
func TestConfigStoreUpdateKeepsManualEditsAndPasswords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	initial := "[[profile]]\nname = \"a\"\nserver = \"vpn.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\npassword = \"secret\"\n"
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	m := engine.NewManager()
	m.Logf = t.Logf
	defer m.Close()
	s := &configStore{path: path, cfg: cfg, m: m}

	// 手で追記 (reload しない)
	manual := initial + "\n[[profile]]\nname = \"manual\"\nserver = \"vpn2.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\n"
	if err := os.WriteFile(path, []byte(manual), 0o600); err != nil {
		t.Fatal(err)
	}

	// GUI と同じく、伏せられた状態で受け取って変更して保存 (the SOCKS5 port: a change that keeps
	// the saved password; changing the user would ask for it again)
	got := s.Profiles()
	if len(got) != 1 || got[0].Password != "" || !got[0].PasswordSet {
		t.Fatalf("profiles not redacted: %+v", got)
	}
	p := got[0]
	p.Socks.Listen = "127.0.0.1:1081"
	if err := s.PutProfile("a", p); err != nil {
		t.Fatal(err)
	}

	after, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Profiles) != 2 || after.Profiles[1].Name != "manual" {
		t.Fatalf("manual edit lost: %+v", after.Profiles)
	}
	if after.Profiles[0].Socks.Listen != "127.0.0.1:1081" || after.Profiles[0].PasswordHash != hashOf("u", "secret") {
		t.Errorf("profile a = %+v", after.Profiles[0])
	}
}

func TestConfigStoreMoveProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var b []byte
	for _, n := range []string{"a", "b", "c", "d"} {
		b = append(b, "[[profile]]\nname = \""+n+"\"\nserver = \"vpn.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\n\n"...)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	m := engine.NewManager()
	m.Logf = t.Logf
	defer m.Close()
	m.Apply(cfg)
	s := &configStore{path: path, cfg: cfg, m: m}

	order := func() string {
		c, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		var o string
		for _, p := range c.Profiles {
			o += p.Name
		}
		return o
	}
	for _, c := range []struct {
		name  string
		index int
		want  string
	}{
		{"d", 0, "dabc"},
		{"d", 3, "abcd"},
		{"a", 2, "bcad"},
		{"b", 99, "cadb"}, // clamped to the end
		{"b", -5, "bcad"}, // clamped to the start
	} {
		if err := s.MoveProfile(c.name, c.index); err != nil {
			t.Fatal(err)
		}
		if got := order(); got != c.want {
			t.Errorf("move %s to %d: order %s, want %s", c.name, c.index, got, c.want)
		}
	}
	var st string
	for _, x := range m.Status() {
		st += x.Name
	}
	if st != "bcad" {
		t.Errorf("status order %s, want bcad (the menu bar follows it)", st)
	}
	if err := s.MoveProfile("nope", 0); err == nil {
		t.Error("moving an unknown profile succeeded")
	}
}

func newStore(t *testing.T, file string) (*configStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	m := engine.NewManager()
	m.Logf = t.Logf
	t.Cleanup(m.Close)
	m.Apply(cfg)
	return &configStore{path: path, cfg: cfg, m: m}, path
}

// Someone who can reach the socket must not be able to send the saved password to their own server.
func TestPutProfileWantsThePasswordForAnotherServer(t *testing.T) {
	file := "[[profile]]\nname = \"a\"\nserver = \"vpn.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\npassword = \"secret\"\n"
	s, path := newStore(t, file)
	p := s.Profiles()[0]
	p.Server, p.Auth, p.Insecure = "evil.example.com:443", config.AuthRadius, true
	err := s.PutProfile("a", p)
	var re *config.ReentryError
	if !errors.As(err, &re) {
		t.Fatalf("PutProfile = %v, want a ReentryError", err)
	}
	if b, _ := os.ReadFile(path); string(b) != file {
		t.Errorf("config file changed:\n%s", b)
	}
	// With the password typed again, it is saved
	p.Password, p.PasswordSet = "typed", false
	if err := s.PutProfile("a", p); err != nil {
		t.Fatal(err)
	}
}

func TestPutProfileRefusesAReachableListener(t *testing.T) {
	s, _ := newStore(t, "[[profile]]\nname = \"a\"\nserver = \"vpn.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\n")
	p := s.Profiles()[0]
	p.Forwards = []config.Forward{{Listen: "0.0.0.0:13389", Target: "10.0.0.5:3389"}}
	if err := s.PutProfile("a", p); err == nil {
		t.Error("a port forward open to the network was saved")
	}
}

func TestTrustCertPinsOnlyTheCertificateTheServerPresented(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	fp := hex.EncodeToString(sum[:])
	s, path := newStore(t, "[[profile]]\nname = \"a\"\nserver = \""+srv.Listener.Addr().String()+"\"\nhub = \"VPN\"\nuser = \"u\"\npassword = \"secret\"\nmode = \"socks\"\ninsecure_skip_verify = false\n\n[profile.socks]\nlisten = \"127.0.0.1:0\"\n")

	if err := s.TrustCert("a", fp, "secret"); err == nil {
		t.Fatal("trusted a certificate before the server presented it")
	}
	if err := s.m.Connect("a", ""); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st := s.m.Status()[0]; st.Cert != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no certificate problem reported: %+v", s.m.Status())
		}
	}
	if err := s.TrustCert("a", strings.Repeat("00", 32), "secret"); err == nil {
		t.Error("trusted a fingerprint the server did not present")
	}
	// The daemon sets the routes and DNS of every profile: a program that can reach the socket can
	// make a profile's server name lead to its own host, so seeing a certificate proves nothing.
	// Trusting one for a profile with a saved password takes that password.
	err := s.TrustCert("a", fp, "")
	var re *config.ReentryError
	if !errors.As(err, &re) {
		t.Fatalf("TrustCert without the password = %v, want a ReentryError", err)
	}
	if err := s.TrustCert("a", strings.ToUpper(fp), "typed"); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := c.Profiles[0]; p.CertSHA256 != fp || p.PasswordHash != hashOf("u", "typed") || p.Password != "" || p.Insecure {
		t.Errorf("after TrustCert: %+v", p)
	}
}

// Without a saved password there is nothing to protect: trusting needs none.
func TestTrustCertAnonymousProfile(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	fp := hex.EncodeToString(sum[:])
	s, path := newStore(t, "[[profile]]\nname = \"a\"\nserver = \""+srv.Listener.Addr().String()+"\"\nhub = \"VPN\"\nuser = \"u\"\nmode = \"socks\"\n\n[profile.socks]\nlisten = \"127.0.0.1:0\"\n")
	if err := s.m.Connect("a", ""); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); s.m.Status()[0].Cert == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no certificate problem reported")
		}
	}
	if err := s.TrustCert("a", fp, ""); err != nil {
		t.Fatal(err)
	}
	if c, _ := config.Load(path); c.Profiles[0].CertSHA256 != fp || c.Profiles[0].Password != "" {
		t.Errorf("after TrustCert: %+v", c.Profiles[0])
	}
}

// A SOCKS5 server open to the network needs a password: claiming a saved one that does not exist
// (password_set without a saved password) must not pass the check.
func TestPutProfileChecksTheRealSocksPassword(t *testing.T) {
	s, _ := newStore(t, "[[profile]]\nname = \"a\"\nserver = \"vpn.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\nmode = \"socks\"\n")
	p := s.Profiles()[0]
	p.Socks = config.Socks{Listen: "0.0.0.0:1080", AllowRemote: true, Username: "me", PasswordSet: true}
	if err := s.PutProfile("a", p); err == nil {
		t.Error("an open SOCKS5 server without a password was saved")
	}
	p.Socks.Password, p.Socks.PasswordSet = "pw", false
	if err := s.PutProfile("a", p); err != nil {
		t.Errorf("with a password: %v", err)
	}
}

// With [api] lock_profiles, the socket can no longer change what a profile does.
func TestLockedProfiles(t *testing.T) {
	file := "[api]\nlock_profiles = true\n\n[[profile]]\nname = \"a\"\nserver = \"vpn.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\n\n" +
		"[[profile]]\nname = \"b\"\nserver = \"vpn.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\n"
	s, path := newStore(t, file)
	p := s.Profiles()[0]
	p.Server = "evil.example.com:443"
	if err := s.PutProfile("a", p); !errors.Is(err, config.ErrProfilesLocked) {
		t.Errorf("PutProfile = %v", err)
	}
	p.Name = "new"
	if err := s.PutProfile("", p); !errors.Is(err, config.ErrProfilesLocked) {
		t.Errorf("PutProfile (add) = %v", err)
	}
	if err := s.DeleteProfile("a"); !errors.Is(err, config.ErrProfilesLocked) {
		t.Errorf("DeleteProfile = %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != file {
		t.Errorf("config file changed:\n%s", b)
	}
	// The order changes nothing a profile does
	if err := s.MoveProfile("b", 0); err != nil {
		t.Errorf("MoveProfile = %v", err)
	}
	if got := s.Profiles(); len(got) != 2 || got[0].Name != "b" {
		t.Errorf("profiles after move = %+v", got)
	}
	after, err := config.Load(path)
	if err != nil || !after.API.LockProfiles {
		t.Errorf("lock_profiles lost when saving the new order: %+v, %v", after, err)
	}
}

func TestLockedProfilesRefuseTrust(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	fp := hex.EncodeToString(sum[:])
	s, _ := newStore(t, "[api]\nlock_profiles = true\n\n[[profile]]\nname = \"a\"\nserver = \""+srv.Listener.Addr().String()+"\"\nhub = \"VPN\"\nuser = \"u\"\nmode = \"socks\"\n\n[profile.socks]\nlisten = \"127.0.0.1:0\"\n")
	if err := s.m.Connect("a", ""); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); s.m.Status()[0].Cert == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no certificate problem reported: %+v", s.m.Status())
		}
	}
	if err := s.TrustCert("a", fp, ""); !errors.Is(err, config.ErrProfilesLocked) {
		t.Errorf("TrustCert = %v, want ErrProfilesLocked", err)
	}
}

// A config file that cannot be read must not open the socket to the default group: it may name a
// narrower one.
func TestSocketGroupFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("[api]\ngroup = \"staff\"\n\n[[profile]]\nname = \"a\"\nserver = \"bad host\"\nhub = \"h\"\nuser = \"u\"\n")
	_, loadErr := config.Load(path)
	if loadErr == nil {
		t.Fatal("bad profile loaded")
	}
	if g, err := socketGroup(path, &config.Config{}, loadErr); err != nil || g != "staff" {
		t.Errorf("bad profile: socketGroup = %q, %v; want staff", g, err)
	}
	write("[api\ngroup = \"staff\"\n")
	_, loadErr = config.Load(path)
	if g, err := socketGroup(path, &config.Config{}, loadErr); err == nil || g != "" {
		t.Errorf("broken file: socketGroup = %q, %v; want only root", g, err)
	}
	if g, err := socketGroup(path, &config.Config{API: config.API{Group: "wheel"}}, nil); err != nil || g != "wheel" {
		t.Errorf("good file: socketGroup = %q, %v", g, err)
	}
}

// The config file holds passwords: one left readable by others is made private when loaded.
func TestLoadConfigMakesTheFilePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[[profile]]\nname = \"a\"\nserver = \"vpn.example.com\"\nhub = \"h\"\nuser = \"u\"\npassword = \"secret\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chmod(path, 0o644) // whatever the umask
	if _, err := loadConfig(path); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
}

// Through the socket, a profile cannot start listening on a port below 1024 (the daemon is root).
func TestPutProfileRefusesNewPrivilegedPorts(t *testing.T) {
	s, _ := newStore(t, "[[profile]]\nname = \"a\"\nserver = \"vpn.example.com:443\"\nhub = \"VPN\"\nuser = \"u\"\n\n"+
		"[[profile.forward]]\nlisten = \"127.0.0.1:80\"\ntarget = \"10.0.0.5:80\"\n")
	p := s.Profiles()[0]
	// A port set in the file stays: editing something else is fine
	p.Socks.Listen = "127.0.0.1:1081"
	if err := s.PutProfile("a", p); err != nil {
		t.Fatalf("PutProfile kept port 80: %v", err)
	}
	p = s.Profiles()[0]
	p.Forwards = append(p.Forwards, config.Forward{Listen: "127.0.0.1:53", Target: "10.0.0.5:53"})
	if err := s.PutProfile("a", p); err == nil {
		t.Error("a new forward on port 53 was saved")
	}
	p = s.Profiles()[0]
	p.Name, p.Forwards = "b", nil
	p.Socks.Listen = "127.0.0.1:631"
	if err := s.PutProfile("", p); err == nil {
		t.Error("a new profile with SOCKS5 on port 631 was saved")
	}
	// A service name stands for a port below 1024 too
	for _, l := range []string{"127.0.0.1:http", "127.0.0.1:domain", "127.0.0.1:0080", "127.0.0.1:65536"} {
		p = s.Profiles()[0]
		p.Forwards = append(p.Forwards, config.Forward{Listen: l, Target: "10.0.0.5:80"})
		if err := s.PutProfile("a", p); err == nil {
			t.Errorf("a new forward on %s was saved", l)
		}
		p = s.Profiles()[0]
		p.Name, p.Forwards, p.Mode = "c", nil, config.ModeSocks
		p.Socks.Listen = l
		if err := s.PutProfile("", p); err == nil {
			t.Errorf("a new profile with SOCKS5 on %s was saved", l)
		}
	}
}

// A password typed to trust a certificate for a profile that does not save its password is not
// written to the config file.
func TestTrustCertDoesNotSaveAnAskedPassword(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	fp := hex.EncodeToString(sum[:])
	s, path := newStore(t, "[[profile]]\nname = \"a\"\nserver = \""+srv.Listener.Addr().String()+"\"\nhub = \"VPN\"\nuser = \"u\"\nask_password = true\nmode = \"socks\"\n\n[profile.socks]\nlisten = \"127.0.0.1:0\"\n")
	if err := s.m.Connect("a", "typed"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); s.m.Status()[0].Cert == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no certificate problem reported: %+v", s.m.Status())
		}
	}
	if err := s.TrustCert("a", fp, "typed"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "typed") {
		t.Errorf("the typed password was saved:\n%s", b)
	}
}

// hashOf is what the config file saves in place of a SoftEther password.
func hashOf(user, password string) string {
	h := proto.HashPassword(user, password)
	return hex.EncodeToString(h[:])
}

// If the file cannot be written, the profiles stay as loaded: hashing the SOCKS5 password again at
// each reload, with a new salt, would make the profile look changed and reconnect it.
func TestHashSavedPasswordsKeepsTheConfigWhenTheFileCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	os.WriteFile(path, []byte("[[profile]]\nname = \"a\"\nserver = \"vpn.example.com\"\nhub = \"VPN\"\nuser = \"u\"\n\n[profile.socks]\nusername = \"s\"\npassword = \"pw\"\n"), 0o600)
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	hashSavedPasswords(path, c)
	if p := c.Profiles[0]; p.Socks.Password != "pw" || p.Socks.PasswordHash != "" {
		t.Errorf("profile changed although the file was not written: %+v", p.Socks)
	}
	os.Chmod(dir, 0o700)
	hashSavedPasswords(path, c)
	if p := c.Profiles[0]; p.Socks.Password != "" || p.Socks.PasswordHash == "" {
		t.Errorf("not hashed once the file can be written: %+v", p.Socks)
	}
}

func TestGroupFailureDoesNotPublishProfiles(t *testing.T) {
	s, path := newStore(t, "[api]\ngroup='old'\n")
	s.socket, s.group = filepath.Join(t.TempDir(), "missing.sock"), "old"
	next := "[api]\ngroup='new'\n[[profile]]\nname='new'\nserver='vpn'\nhub='h'\nuser='u'\npassword='secret'\n"
	if err := os.WriteFile(path, []byte(next), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.reload(); err == nil {
		t.Error("reload reported success")
	}
	if !s.rootOnly.Load() || s.groupGen.Load() == 0 {
		t.Fatal("old group still authorized")
	}
	if err := s.DeleteProfile("new"); err == nil {
		t.Error("write accepted under previous permissions")
	}
	if len(s.Profiles()) != 0 || len(s.m.Status()) != 0 {
		t.Error("uncommitted profiles became visible")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != next {
		t.Fatal("rewrote file before applying access policy")
	}
}

func TestLockedStoreRejectsMissingFile(t *testing.T) {
	s, path := newStore(t, "[api]\nlock_profiles=true\n")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := s.reload(); err == nil {
		t.Error("missing config unlocked on reload")
	}
	if err := s.PutProfile("", config.Profile{Name: "new", Server: "vpn", Hub: "h", User: "u"}); err == nil {
		t.Error("missing file unlocked the API")
	}
}

func TestManagedStoreRefusesReorderingAndPolicyDowngrade(t *testing.T) {
	s, path := newStore(t, "[api]\nmanaged=true\ngroup='vpn-users'\n[[profile]]\nname='a'\nserver='vpn'\nhub='h'\nuser='u'\nask_password=true\nmode='nic'\ncert_sha256='"+strings.Repeat("12", 32)+"'\n")
	if err := s.MoveProfile("a", 0); !errors.Is(err, config.ErrProfilesLocked) {
		t.Errorf("reorder: %v", err)
	}
	if err := os.WriteFile(path, []byte("[api]\ngroup='vpn-users'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.reload(); err == nil {
		t.Error("managed mode silently disabled")
	}
	if err := s.PutProfile("", config.Profile{Name: "new", Server: "vpn", Hub: "h", User: "u"}); !errors.Is(err, config.ErrProfilesLocked) {
		t.Errorf("saved after downgrade: %v", err)
	}
}

func TestServiceConfigPreflight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, body := range []string{"[api]\nmanaged=true\ngroup='vpn-users'\n", "[api]\nmanaged=true\ngroup='vpn-users'\n[[profile]]\nname='bad'\n", "[api]\nmanagd=true\n"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := servicePolicy(path, true, false); err == nil {
			t.Error("allowed invalid user service")
		}
	}
	if _, err := servicePolicy(path, false, false); err == nil {
		t.Error("accepted invalid policy")
	}
}

func TestManagedStartupRequiresPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, body := range []string{"", "[api]\nmanaged=false\n", "[api]\nmanaged=true\n", "[api\n"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := servicePolicy(path, false, true); err == nil {
			t.Fatal("accepted invalid managed policy")
		}
		if err := runDaemon([]string{"-managed", "-config", path}); err == nil {
			t.Fatal("daemon started without a valid managed policy")
		}
	}
}
