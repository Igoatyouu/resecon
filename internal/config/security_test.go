package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func savedProfile() Profile {
	return Profile{
		Name: "office", Server: "vpn.example.com:443", Hub: "VPN", User: "alice", Password: "secret",
		Mode: ModeNIC, CertSHA256: strings.Repeat("ab", 32), Proxy: "http://bob:proxypw@proxy.example.com:8080",
	}
}

// A saved password must not follow the profile to another server, user or weaker certificate
// check: whoever can edit profiles could otherwise send it anywhere without knowing it.
func TestPasswordMustBeReentered(t *testing.T) {
	old := savedProfile()
	for name, c := range map[string]struct {
		edit func(p *Profile)
		want bool
	}{
		"rename":              {func(p *Profile) { p.Name = "renamed" }, false},
		"mode":                {func(p *Profile) { p.Mode = ModeSocks }, false},
		"routes":              {func(p *Profile) { p.NIC.Routes = []string{"10.0.0.0/8"} }, false},
		"same server no port": {func(p *Profile) { p.Server = "vpn.example.com" }, false},
		"pin written with colons": {func(p *Profile) {
			p.CertSHA256 = strings.ToUpper(strings.Repeat("ab:", 31) + "ab")
		}, false},
		"proxy password only": {func(p *Profile) { p.Proxy = "http://bob@proxy.example.com:8080" }, false},
		// The VPN password goes through TLS: only where the proxy is matters, not its user
		"proxy user only":    {func(p *Profile) { p.Proxy = "http://carol:pw@proxy.example.com:8080" }, false},
		"proxy auth removed": {func(p *Profile) { p.Proxy = "http://proxy.example.com:8080" }, false},
		"server":             {func(p *Profile) { p.Server = "evil.example.com:443" }, true},
		"port":               {func(p *Profile) { p.Server = "vpn.example.com:8443" }, true},
		"hub":                {func(p *Profile) { p.Hub = "OTHER" }, true},
		"user":               {func(p *Profile) { p.User = "mallory" }, true},
		"radius":             {func(p *Profile) { p.Auth = AuthRadius }, true},
		"insecure ticked but the pin still applies": {func(p *Profile) { p.Insecure = true }, false},
		"pin changed":   {func(p *Profile) { p.CertSHA256 = strings.Repeat("cd", 32) }, true},
		"pin removed":   {func(p *Profile) { p.CertSHA256 = "" }, true},
		"proxy host":    {func(p *Profile) { p.Proxy = "http://bob:proxypw@127.0.0.1:8888" }, true},
		"proxy removed": {func(p *Profile) { p.Proxy = "" }, true},
	} {
		p := old
		c.edit(&p)
		if got := p.PasswordMustBeReentered(old); got != c.want {
			t.Errorf("%s: PasswordMustBeReentered = %v, want %v", name, got, c.want)
		}
	}

	// The certificate check, from the system's trust store, a pin, or none
	system := old
	system.CertSHA256 = ""
	off := system
	off.Insecure = true
	pinned := system
	pinned.CertSHA256 = strings.Repeat("ef", 32)
	for _, c := range []struct {
		name     string
		from, to Profile
		want     bool
	}{
		{"system to off", system, off, true},
		{"system to a pin", system, pinned, true}, // trusting a new certificate goes through TrustCert
		{"off to system", off, system, false},
		{"off to a pin", off, pinned, false},
		{"system to system", system, system, false},
	} {
		if got := c.to.PasswordMustBeReentered(c.from); got != c.want {
			t.Errorf("%s: PasswordMustBeReentered = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestKeepPasswordsRefusesASensitiveChange(t *testing.T) {
	old := savedProfile()
	p := old.Redacted()
	p.Server = "evil.example.com:443"
	err := p.KeepPasswords(&old)
	var re *ReentryError
	if !errors.As(err, &re) || re.Proxy {
		t.Fatalf("KeepPasswords = %v, want a ReentryError for the VPN password", err)
	}
	if p.Password != "" {
		t.Error("the saved password was copied anyway")
	}

	// With the password typed again, the change is accepted
	p = old.Redacted()
	p.Server, p.Password, p.PasswordSet = "other.example.com:443", "typed", false
	if err := p.KeepPasswords(&old); err != nil || p.Password != "typed" {
		t.Errorf("KeepPasswords = %v, password %q", err, p.Password)
	}
}

func TestProxyPasswordIsRedactedAndKept(t *testing.T) {
	old := savedProfile()
	r := old.Redacted()
	if strings.Contains(r.Proxy, "proxypw") || !r.ProxyPasswordSet {
		t.Fatalf("proxy not redacted: %q set=%v", r.Proxy, r.ProxyPasswordSet)
	}
	if r.Proxy != "http://bob@proxy.example.com:8080" {
		t.Errorf("redacted proxy = %q", r.Proxy)
	}
	if err := r.KeepPasswords(&old); err != nil {
		t.Fatal(err)
	}
	if r.Proxy != old.Proxy || r.Password != "secret" || r.ProxyPasswordSet || r.PasswordSet {
		t.Errorf("not restored: %+v", r)
	}

	// Another proxy host: the proxy password does not follow, and the VPN password neither
	r = old.Redacted()
	r.Proxy, r.Password, r.PasswordSet = "http://bob@127.0.0.1:8888", "typed", false
	err := r.KeepPasswords(&old)
	var re *ReentryError
	if !errors.As(err, &re) || !re.Proxy {
		t.Fatalf("KeepPasswords = %v, want a ReentryError for the proxy password", err)
	}
}

func TestInvalidProxyErrorHidesThePassword(t *testing.T) {
	p := Profile{Name: "x", Server: "s", Hub: "h", User: "u", Proxy: "https://bob:hunter2@proxy.example.com:8080"}
	err := p.Normalize()
	if err == nil {
		t.Fatal("https proxy accepted")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error shows the proxy password: %v", err)
	}
}

func TestCheckListeners(t *testing.T) {
	socks := func(listen string, allow bool, user, pw string) Profile {
		return Profile{Name: "x", Mode: ModeSocks, Socks: Socks{Listen: listen, AllowRemote: allow, Username: user, Password: pw}}
	}
	fwd := func(listen string, allow bool) Profile {
		return Profile{Name: "x", Mode: ModeNIC, Forwards: []Forward{{Listen: listen, Target: "10.0.0.5:3389", AllowRemote: allow}}}
	}
	nicIgnoresSocks := socks("0.0.0.0:1080", false, "", "")
	nicIgnoresSocks.Mode = ModeNIC // the SOCKS5 listener only runs in socks mode
	for _, p := range []Profile{
		socks("127.0.0.1:1080", false, "", ""),
		socks("[::1]:1080", false, "", ""),
		socks("localhost:1080", false, "", ""),
		socks("0.0.0.0:1080", true, "u", "pw"),
		nicIgnoresSocks,
		fwd("127.0.0.1:13389", false),
		fwd("0.0.0.0:13389", true),
	} {
		if err := p.CheckListeners(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	for _, p := range []Profile{
		socks("0.0.0.0:1080", false, "", ""),
		socks(":1080", false, "", ""),
		socks("192.168.1.10:1080", false, "", ""),
		socks("0.0.0.0:1080", true, "", ""), // reachable from the network without a password
		fwd(":13389", false),
		fwd("0.0.0.0:13389", false),
	} {
		if err := p.CheckListeners(); err == nil {
			t.Errorf("%+v: accepted", p)
		}
	}
}

func TestCertCheck(t *testing.T) {
	for _, c := range []struct {
		p    Profile
		want string
	}{
		{Profile{}, CertCheckSystem},
		{Profile{Insecure: true}, CertCheckOff},
		{Profile{CertSHA256: "ab"}, CertCheckPinned},
		{Profile{CertSHA256: "ab", Insecure: true}, CertCheckPinned}, // the pin is enforced
	} {
		if got := c.p.CertCheck(); got != c.want {
			t.Errorf("%+v: CertCheck = %q, want %q", c.p, got, c.want)
		}
	}
}

// strings.ToLower folds 'İ' (U+0130) to 'i' and the Kelvin sign to 'k': "vpn.Kİwi.example" would
// compare equal to "vpn.kiwi.example" although it is another name. Host names must be ASCII
// (internationalized names in their xn-- form), and comparisons fold ASCII only.
func TestNonASCIIHostsAreRefused(t *testing.T) {
	for _, p := range []Profile{
		{Name: "x", Server: "vpn.Kİwi.example", Hub: "h", User: "u"},
		{Name: "x", Server: "vpn.Kiwi.example:443", Hub: "h", User: "u"},
		{Name: "x", Server: "vpn.example.com", Hub: "h", User: "u", Proxy: "http://proxy.Kİwi.example:8080"},
	} {
		if err := p.Normalize(); err == nil {
			t.Errorf("%q / %q accepted", p.Server, p.Proxy)
		}
	}
	if serverKey("vpn.Kİwi.example") == serverKey("vpn.kiwi.example") {
		t.Error("a non-ASCII host compares equal to an ASCII one")
	}
	if proxyEndpoint("http://proxy.Kİwi.example:8080") == proxyEndpoint("http://proxy.kiwi.example:8080") {
		t.Error("a non-ASCII proxy compares equal to an ASCII one")
	}
	ok := Profile{Name: "x", Server: "xn--vpn-kiwi-9ya.example", Hub: "h", User: "u"}
	if err := ok.Normalize(); err != nil {
		t.Errorf("punycode host refused: %v", err)
	}
}

func TestProxyPasswordFollowsTheProxyUser(t *testing.T) {
	old := savedProfile()
	p := old
	p.Proxy = "http://carol@proxy.example.com:8080"
	if !p.ProxyPasswordMustBeReentered(old) {
		t.Error("bob's proxy password would be sent as carol's")
	}
	// Removing the proxy authentication: nothing to keep, the VPN password stays
	r := old.Redacted()
	r.Proxy, r.ProxyPasswordSet = "http://proxy.example.com:8080", false
	if err := r.KeepPasswords(&old); err != nil {
		t.Fatalf("KeepPasswords = %v", err)
	}
	if r.Proxy != "http://proxy.example.com:8080" || r.Password != "secret" {
		t.Errorf("after removing proxy auth: %+v", r)
	}
}

// The server name goes into the CONNECT request sent to the proxy: a line break would add headers.
func TestServerHostIsAHostName(t *testing.T) {
	for _, server := range []string{
		"vpn.example.com:443\r\nX-Injected: 1",
		"vpn.example.com\r\nX: y:443",
		"vpn example.com:443",
		"vpn.example.com/path:443",
		"-vpn.example.com:443",
		"vpn..example.com:443",
		"vpn.example.com:0",
		"vpn.example.com:65536",
		"vpn.example.com:https",
		"[fe80::1%en0]:443",
	} {
		p := Profile{Name: "x", Server: server, Hub: "h", User: "u"}
		if err := p.Normalize(); err == nil {
			t.Errorf("server %q accepted", server)
		}
	}
	for _, server := range []string{"vpn.example.com", "vpn.example.com.:5555", "10.0.0.1:443", "[2001:db8::1]:443", "my_host.lan:443", "localhost:8443"} {
		p := Profile{Name: "x", Server: server, Hub: "h", User: "u"}
		if err := p.Normalize(); err != nil {
			t.Errorf("server %q refused: %v", server, err)
		}
	}
	p := Profile{Name: "x", Server: "vpn.example.com", Hub: "h", User: "u", Proxy: "http://proxy.example.com:0"}
	if err := p.Normalize(); err == nil {
		t.Error("proxy port 0 accepted")
	}
}

// The socket settings must survive an error in a profile: the daemon would otherwise fall back to
// the default group.
func TestLoadAPIDespiteABadProfile(t *testing.T) {
	path := t.TempDir() + "/config.toml"
	file := "[api]\ngroup = \"resecon\"\nlock_profiles = true\n\n[[profile]]\nname = \"a\"\nserver = \"bad host:443\"\nhub = \"h\"\nuser = \"u\"\n"
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("bad profile loaded")
	}
	a, err := LoadAPI(path)
	if err != nil || a.Group != "resecon" || !a.LockProfiles {
		t.Errorf("LoadAPI = %+v, %v", a, err)
	}
	if err := os.WriteFile(path, []byte("[api\ngroup = \"resecon\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAPI(path); err == nil {
		t.Error("LoadAPI read a broken file")
	}
}

func TestManagedFile(t *testing.T) {
	base := "[api]\nmanaged=true\ngroup='vpn-users'\n[[profile]]\nname='test'\nserver='vpn'\nuser='alice'\nhub='h'\nmode='nic'\nask_password=true\ncert_sha256='" + strings.Repeat("12", 32) + "'\n"
	path := t.TempDir() + "/config.toml"
	load := func(body string) (*Config, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return Load(path)
	}
	for _, s := range []string{base, base + "[profile.nic]\ndns=true\ndns_domains=['corp.example']\n", strings.Replace(base, "'nic'", "'socks'", 1) + "[profile.socks]\nusername='local'\npassword='example'\n"} {
		c, err := load(s)
		if err != nil || !c.API.LockProfiles {
			t.Errorf("expected locked configuration, got %v", err)
		}
	}
	for name, body := range map[string]string{
		"group":            strings.Replace(base, "vpn-users", "", 1),
		"typo":             strings.Replace(base, "managed", "managd", 1),
		"password":         base + "password='secret'\n",
		"proxy":            base + "proxy='http://me:secret@proxy:80'\n",
		"unverified":       base + "insecure_skip_verify=true\n",
		"auto":             strings.Replace(base, "ask_password=true", "ask_password=false", 1),
		"bad pin":          strings.Replace(base, strings.Repeat("12", 32), "123", 1),
		"socks":            strings.Replace(base, "'nic'", "'socks'", 1),
		"remote socks":     strings.Replace(base, "'nic'", "'socks'", 1) + "[profile.socks]\nusername='me'\npassword='secret'\nallow_remote=true\nlisten='0.0.0.0:1080'\n",
		"forward":          base + "[[profile.forward]]\nlisten='127.0.0.1:1433'\ntarget='db:1433'\n",
		"dns":              base + "[profile.nic]\ndns=true\n",
		"public":           base + "[profile.nic]\naccept_public_routes=true\n",
		"full without dns": base + "[profile.nic]\ndefault_gateway=true\n",
		"unknown":          base + "[profile.nic]\ndnss=true\n",
	} {
		if _, err := load(body); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: unsafe config or error: %v", name, err)
		}
	}
}

func TestSocksCredentialsMustBeComplete(t *testing.T) {
	p := Profile{Name: "x", Server: "vpn", User: "a", Hub: "h", Mode: ModeSocks, Socks: Socks{Username: "local"}}
	if err := p.CheckListeners(); err == nil {
		t.Error("empty SOCKS5 password accepted")
	}
}

func TestMissingConfigCannotResetPolicy(t *testing.T) {
	path := t.TempDir() + "/missing"
	if _, err := Load(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load: %v", err)
	}
	if _, err := LoadAPI(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LoadAPI: %v", err)
	}
}

func TestManagedTemplate(t *testing.T) {
	file := "../../packaging/managed/config.toml.example"
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); err == nil {
		t.Fatal("placeholder pin accepted")
	}
	path := t.TempDir() + "/config.toml"
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "REPLACE_WITH_VERIFIED_SHA256", strings.Repeat("12", 32), 1)), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || !c.API.Managed || !c.API.LockProfiles || len(c.Profiles) != 1 || !c.Profiles[0].Managed {
		t.Fatalf("invalid managed example: %v", err)
	}
}
