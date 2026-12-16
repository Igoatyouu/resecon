// Package config は設定ファイル (TOML) を扱う。
package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/proto"
	"github.com/Igoatyouu/resecon/internal/secret"
)

const (
	ModeSocks = "socks"
	ModeNIC   = "nic"
)

// Config は設定ファイル全体。
type Config struct {
	API      API       `toml:"api,omitempty" json:"api,omitempty"`
	Profiles []Profile `toml:"profile" json:"profile"`
}

// API はデーモンの制御用ソケット設定。
type API struct {
	// Managed enforces the deployment policy in managed.go and implies LockProfiles.
	Managed bool   `toml:"managed,omitempty" json:"managed,omitempty"`
	Socket  string `toml:"socket,omitempty" json:"socket,omitempty"` // 空なら既定
	Group   string `toml:"group,omitempty" json:"group,omitempty"`   // ソケットを操作できるグループ (root 実行時)
	// LockProfiles refuses every change to the profiles through the socket (adding, editing,
	// deleting, trusting a certificate): they change only by editing this file as root. For a
	// company that deploys the profiles: a program running as a member of the socket's group can
	// then only connect and disconnect them, not send the computer's traffic to a server of its own.
	LockProfiles bool `toml:"lock_profiles,omitempty" json:"lock_profiles,omitempty"`
}

// ErrProfilesLocked is returned for a change to the profiles while [api] lock_profiles is set.
var ErrProfilesLocked = errors.New(i18n.T("cfg.profilesLocked"))

// Profile は 1 つの VPN 接続設定。
type Profile struct {
	// Derived from API.Managed. Never accepted from an individual profile.
	Managed  bool   `toml:"-" json:"-"`
	Name     string `toml:"name" json:"name"`
	Server   string `toml:"server" json:"server"` // host:port (port 省略時 443)
	Hub      string `toml:"hub" json:"hub"`
	User     string `toml:"user" json:"user"`
	Password string `toml:"password,omitempty" json:"password,omitempty"` // 空なら匿名認証
	// PasswordSet は API 専用 (ファイルには書かない)。GET ではパスワードを返さずこれを true にし、
	// PUT で Password が空かつ true なら保存済みのパスワードを引き継ぐ
	PasswordSet bool `toml:"-" json:"password_set,omitempty"`
	// PasswordHash is what is saved in place of the password, for the SoftEther password
	// authentication: SHA0(password || UPPER(user)) in hex, all that the login needs. RADIUS needs
	// the password itself. Never sent through the API.
	PasswordHash string `toml:"password_hash,omitempty" json:"-"`
	// AskPassword: the password is not saved; it is typed at each connection and kept in memory
	// until the profile is disconnected. Not with auto_connect.
	AskPassword bool   `toml:"ask_password,omitempty" json:"ask_password,omitempty"`
	Auth        string `toml:"auth,omitempty" json:"auth,omitempty"` // "" (パスワード) | "radius"
	Mode        string `toml:"mode,omitempty" json:"mode,omitempty"` // "socks" | "nic"
	AutoConnect bool   `toml:"auto_connect,omitempty" json:"auto_connect,omitempty"`

	// サーバ証明書の検証。CertSHA256 があればピン留め、Insecure なら検証しない、どちらも無ければ OS の信頼ストア
	CertSHA256 string `toml:"cert_sha256,omitempty" json:"cert_sha256,omitempty"`
	Insecure   bool   `toml:"insecure_skip_verify,omitempty" json:"insecure_skip_verify,omitempty"`

	Proxy string `toml:"proxy,omitempty" json:"proxy,omitempty"` // http://[user:pass@]host:port
	// ProxyPasswordSet is for the API only, like PasswordSet: GET removes the password from Proxy and
	// sets it; PUT with a Proxy without password and ProxyPasswordSet keeps the saved one.
	ProxyPasswordSet bool `toml:"-" json:"proxy_password_set,omitempty"`

	Static   Static    `toml:"static,omitempty" json:"static,omitempty"` // DHCP を使わずに固定アドレスを使う
	Socks    Socks     `toml:"socks,omitempty" json:"socks,omitempty"`
	NIC      NIC       `toml:"nic,omitempty" json:"nic,omitempty"`
	Forwards []Forward `toml:"forward,omitempty" json:"forward,omitempty"`

	// dropped: Normalize removed a saved password that ask_password forbids, so the file must be
	// written again without it (see HashPasswords).
	dropped bool
}

// Static は DHCP の代わりに使う固定アドレス設定。Address が空なら DHCP。
type Static struct {
	Address string   `toml:"address,omitempty" json:"address,omitempty"` // CIDR (例 10.0.0.50/24)
	Gateway string   `toml:"gateway,omitempty" json:"gateway,omitempty"`
	DNS     []string `toml:"dns,omitempty" json:"dns,omitempty"`
}

// Enabled は固定アドレスが設定されているか。
func (s Static) Enabled() bool { return s.Address != "" }

type Socks struct {
	Listen      string `toml:"listen,omitempty" json:"listen,omitempty"` // 既定 127.0.0.1:1080
	Username    string `toml:"username,omitempty" json:"username,omitempty"`
	Password    string `toml:"password,omitempty" json:"password,omitempty"`
	PasswordSet bool   `toml:"-" json:"password_set,omitempty"` // Profile.PasswordSet と同じ扱い
	// PasswordHash is what is saved in place of Password (see secret.Hash). Never sent through the
	// API.
	PasswordHash string `toml:"password_hash,omitempty" json:"-"`
	// AllowRemote lets Listen be an address other computers can reach (a user name and password
	// are then required). Without it, only loopback addresses are accepted.
	AllowRemote bool `toml:"allow_remote,omitempty" json:"allow_remote,omitempty"`
}

type NIC struct {
	DefaultGateway bool     `toml:"default_gateway,omitempty" json:"default_gateway,omitempty"`
	Routes         []string `toml:"routes,omitempty" json:"routes,omitempty"`
	DNS            bool     `toml:"dns,omitempty" json:"dns,omitempty"`                 // VPN 側 DNS を OS に設定する
	DNSDomains     []string `toml:"dns_domains,omitempty" json:"dns_domains,omitempty"` // VPN 側 DNS で解決するドメイン (省略時は DHCP のドメイン名)
	// AcceptPublicRoutes applies routes to public addresses pushed by the hub (DHCP options 121
	// and 249). By default only routes to private networks are applied.
	AcceptPublicRoutes bool `toml:"accept_public_routes,omitempty" json:"accept_public_routes,omitempty"`
}

type Forward struct {
	Listen string `toml:"listen,omitempty" json:"listen,omitempty"`
	Target string `toml:"target,omitempty" json:"target,omitempty"`
	// AllowRemote lets Listen be an address other computers can reach. A port forward has no
	// password: anyone who reaches it reaches Target through the VPN.
	AllowRemote bool `toml:"allow_remote,omitempty" json:"allow_remote,omitempty"`
}

func (s Static) validate() error {
	if !s.Enabled() {
		if s.Gateway != "" || len(s.DNS) > 0 {
			return i18n.Errorf("cfg.staticNeedsAddress")
		}
		return nil
	}
	prefix, err := netip.ParsePrefix(s.Address)
	if err != nil || !prefix.Addr().Is4() {
		return i18n.Errorf("cfg.invalidAddress", s.Address)
	}
	if prefix.Addr() == prefix.Masked().Addr() && prefix.Bits() < 31 {
		return i18n.Errorf("cfg.networkAddress", s.Address)
	}
	if s.Gateway != "" {
		gw, err := netip.ParseAddr(s.Gateway)
		if err != nil || !gw.Is4() {
			return i18n.Errorf("cfg.invalidGateway", s.Gateway)
		}
		if !prefix.Masked().Contains(gw) {
			return i18n.Errorf("cfg.gatewayOutside", s.Gateway, s.Address)
		}
	}
	for _, d := range s.DNS {
		if a, err := netip.ParseAddr(d); err != nil || !a.Is4() {
			return i18n.Errorf("cfg.invalidDNS", d)
		}
	}
	return nil
}

var domainRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*\.?$`)

// ValidDomain reports whether d is a plain DNS name (letters, digits, '-' and '.').
// Domains are passed to scutil (macOS) and resolvectl (Linux) as root, so anything else is refused.
func ValidDomain(d string) bool { return len(d) <= 253 && domainRe.MatchString(d) }

// HasPassword reports whether the profile has a saved VPN password (or its hash).
func (p Profile) HasPassword() bool { return p.Password != "" || p.PasswordHash != "" }

// HasPassword reports whether a SOCKS5 password (or its hash) is saved.
func (s Socks) HasPassword() bool { return s.Password != "" || s.PasswordHash != "" }

// SoftEtherHash returns the saved password hash in the form the login uses, computed from the
// password if it is saved as is (nil if neither).
func (p Profile) SoftEtherHash() []byte {
	if p.Password != "" {
		h := proto.HashPassword(p.User, p.Password)
		return h[:]
	}
	h, _ := hex.DecodeString(p.PasswordHash)
	return h
}

// HashPasswords replaces the saved passwords that resecon never needs as they are by their hash:
// the VPN password of a profile that does not use RADIUS, and the SOCKS5 password. It reports
// whether anything changed. Called before the config file is written.
func (p *Profile) HashPasswords() (bool, error) {
	changed := p.dropped
	p.dropped = false
	if p.Password != "" && p.Auth != AuthRadius && !p.AskPassword {
		p.PasswordHash, p.Password = hex.EncodeToString(p.SoftEtherHash()), ""
		changed = true
	}
	if p.Socks.Password != "" {
		h, err := secret.Hash(p.Socks.Password)
		if err != nil {
			return changed, err
		}
		p.Socks.PasswordHash, p.Socks.Password = h, ""
		changed = true
	}
	return changed, nil
}

// HashPasswords hashes the passwords of every profile (see Profile.HashPasswords).
func (c *Config) HashPasswords() (bool, error) {
	changed := false
	for i := range c.Profiles {
		ch, err := c.Profiles[i].HashPasswords()
		if err != nil {
			return changed, err
		}
		changed = changed || ch
	}
	return changed, nil
}

// Redacted はパスワードを伏せた写し (API で返す用)。
func (p Profile) Redacted() Profile {
	if p.HasPassword() {
		p.Password, p.PasswordHash, p.PasswordSet = "", "", true
	}
	if p.Socks.HasPassword() {
		p.Socks.Password, p.Socks.PasswordHash, p.Socks.PasswordSet = "", "", true
	}
	if proxyPassword(p.Proxy) != "" {
		p.Proxy, p.ProxyPasswordSet = withProxyPassword(p.Proxy, ""), true
	}
	p.Forwards = append([]Forward(nil), p.Forwards...)
	return p
}

// ReentryError means a saved password cannot follow the change: it must be typed again.
type ReentryError struct {
	Proxy bool // the proxy password (else the VPN password)
	Cert  bool // to trust a new server certificate
}

func (e *ReentryError) Error() string {
	switch {
	case e.Proxy:
		return i18n.T("cfg.proxyPasswordRequired")
	case e.Cert:
		return i18n.T("cfg.passwordForCert")
	}
	return i18n.T("cfg.passwordRequired")
}

// KeepPasswords は API から受け取った p で、伏せたまま (PasswordSet) のパスワードを old から引き継ぐ。
// A saved password only follows changes that cannot send it somewhere else: see
// PasswordMustBeReentered and ProxyPasswordMustBeReentered. Otherwise it returns a *ReentryError.
func (p *Profile) KeepPasswords(old *Profile) error {
	if p.Password == "" && p.PasswordSet && old != nil && old.HasPassword() {
		if p.PasswordMustBeReentered(*old) {
			return &ReentryError{}
		}
		p.Password, p.PasswordHash = old.Password, old.PasswordHash
	}
	if p.Socks.Password == "" && p.Socks.PasswordSet && old != nil {
		p.Socks.Password, p.Socks.PasswordHash = old.Socks.Password, old.Socks.PasswordHash
	}
	if p.ProxyPasswordSet && old != nil && proxyPassword(p.Proxy) == "" {
		if pw := proxyPassword(old.Proxy); pw != "" {
			if p.ProxyPasswordMustBeReentered(*old) {
				return &ReentryError{Proxy: true}
			}
			p.Proxy = withProxyPassword(p.Proxy, pw)
		}
	}
	p.PasswordSet, p.Socks.PasswordSet, p.ProxyPasswordSet = false, false, false
	return nil
}

// PasswordMustBeReentered reports whether the VPN password saved for old must not be used by p:
// p sends it to another server, hub, user or proxy, with another authentication method, or with a
// certificate check that old would not accept. Anyone allowed to edit profiles could otherwise send
// a password they do not know wherever they like. The proxy's own user does not matter here: the
// VPN password goes through TLS, only where the proxy is does.
func (p Profile) PasswordMustBeReentered(old Profile) bool {
	return serverKey(p.Server) != serverKey(old.Server) ||
		p.Hub != old.Hub || p.User != old.User || p.Auth != old.Auth ||
		proxyHost(p.Proxy) != proxyHost(old.Proxy) ||
		certCheckWeakened(old, p)
}

// ProxyPasswordMustBeReentered reports whether the proxy password saved for old must not be sent to
// the proxy of p (another host, port or user).
func (p Profile) ProxyPasswordMustBeReentered(old Profile) bool {
	return proxyEndpoint(p.Proxy) != proxyEndpoint(old.Proxy)
}

// certCheckWeakened reports whether p checks the server certificate differently from old, in a
// way old would not accept. Going from no check to any check is fine; any other change is not.
func certCheckWeakened(old, p Profile) bool {
	oc, nc := old.CertCheck(), p.CertCheck()
	switch {
	case oc == CertCheckOff:
		return false
	case oc != nc:
		return true
	}
	return nc == CertCheckPinned && normalizePin(p.CertSHA256) != normalizePin(old.CertSHA256)
}

// Certificate checks (Profile.CertCheck).
const (
	CertCheckSystem = "system" // the system's trust store
	CertCheckPinned = "pinned" // the SHA-256 in cert_sha256
	CertCheckOff    = "off"    // none (insecure_skip_verify)
)

// CertCheck says how the server certificate is checked. A pin applies even with insecure_skip_verify.
func (p Profile) CertCheck() string {
	switch {
	case normalizePin(p.CertSHA256) != "":
		return CertCheckPinned
	case p.Insecure:
		return CertCheckOff
	}
	return CertCheckSystem
}

func normalizePin(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
}

// serverKey is host:port with the default port, for comparisons.
func serverKey(s string) string {
	if _, _, err := net.SplitHostPort(s); err != nil {
		s = net.JoinHostPort(s, "443")
	}
	return asciiLower(s)
}

// asciiLower lowers A-Z only. strings.ToLower would also fold 'İ' (U+0130) to 'i' and the Kelvin
// sign to 'k', making another name look like this one.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// validHost reports whether host is an IP address or a host name made of letters, digits, '-', '_'
// and '.'. The server name goes into the CONNECT request sent to the proxy and into the TLS check:
// a line break, a space or a '/' must never get there.
func validHost(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Zone() == ""
	}
	return len(host) <= 253 && hostRe.MatchString(host)
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?)*\.?$`)

// validPort reports whether port is a TCP port number (1-65535).
func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535 && port == strconv.Itoa(n)
}

// validListen reports whether addr is a listen address host:port with a port number (0 lets the
// system pick one; a service name such as "http" is refused, the system would turn it into a port
// below 1024) and an empty host, an IP address or a host name.
func validListen(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	return err == nil && (port == "0" || validPort(port)) && (host == "" || validHost(host))
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// proxyEndpoint is the proxy URL without its password: where the credentials would be sent.
func proxyEndpoint(raw string) string {
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return raw
	}
	if u.User != nil {
		u.User = url.User(u.User.Username())
	}
	u.Host = asciiLower(u.Host)
	return u.String()
}

// proxyHost is where the proxy is: its URL without user name or password.
func proxyHost(raw string) string {
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return raw
	}
	u.User = nil
	u.Host = asciiLower(u.Host)
	return u.String()
}

func proxyPassword(raw string) string {
	u, err := url.Parse(raw)
	if raw == "" || err != nil || u.User == nil {
		return ""
	}
	pw, _ := u.User.Password()
	return pw
}

// withProxyPassword returns the proxy URL raw with password pw ("" removes it).
func withProxyPassword(raw, pw string) string {
	u, err := url.Parse(raw)
	if raw == "" || err != nil || u.User == nil {
		return raw
	}
	if pw == "" {
		u.User = url.User(u.User.Username())
	} else {
		u.User = url.UserPassword(u.User.Username(), pw)
	}
	return u.String()
}

// WithProxyPassword returns the proxy URL raw with the password pw. raw must name a user
// (http://user@host:port).
func WithProxyPassword(raw, pw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil || u.User.Username() == "" {
		return "", i18n.Errorf("cfg.proxyNeedsUser")
	}
	return withProxyPassword(raw, pw), nil
}

// redactedURL is raw with any password hidden, for error messages.
func redactedURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		if strings.Contains(raw, "@") {
			return "(hidden)"
		}
		return raw
	}
	return u.Redacted()
}

// CheckListeners refuses SOCKS5 and port-forward listen addresses that other computers can reach,
// unless the profile allows it with allow_remote; a reachable SOCKS5 server also needs a user name
// and password. Otherwise anyone on the same network (a café's Wi-Fi, say) could use the VPN.
// It is checked when a profile is saved through the daemon and before listening, not when the
// config file is read, so that a file written by an older version still loads.
func (p *Profile) CheckListeners() error {
	if p.Mode == ModeSocks && (len(p.Socks.Username) > 255 || len(p.Socks.Password) > 255) {
		return errors.New("SOCKS5 credentials must fit in 255 bytes each")
	}
	if p.Mode == ModeSocks && p.Socks.Username != "" && !p.Socks.HasPassword() {
		return errors.New("a SOCKS5 user name requires a non-empty password")
	}
	if p.Mode == ModeSocks && p.Socks.Listen != "" && !isLoopback(p.Socks.Listen) {
		if !p.Socks.AllowRemote {
			return i18n.Errorf("cfg.remoteSocks", p.Socks.Listen)
		}
		if p.Socks.Username == "" || !p.Socks.HasPassword() {
			return i18n.Errorf("cfg.remoteSocksNeedsAuth", p.Socks.Listen)
		}
	}
	for _, f := range p.Forwards {
		if !f.AllowRemote && !isLoopback(f.Listen) {
			return i18n.Errorf("cfg.remoteForward", f.Listen)
		}
	}
	return nil
}

// CheckNewPrivilegedPorts refuses SOCKS5 and port-forward ports below 1024 that old (nil for a new
// profile) did not already listen on. The system daemon runs as root and could take such a port
// before the program it belongs to (a local DNS or print server, say): only root sets one, in the
// config file. Profiles saved through the daemon's socket are checked; the file is not. Normalize
// already requires port numbers (a service name such as "http" would get past this check).
func (p *Profile) CheckNewPrivilegedPorts(old *Profile) error {
	had := map[string]bool{}
	if old != nil {
		for _, l := range old.listenAddrs() {
			had[l] = true
		}
	}
	for _, l := range p.listenAddrs() {
		_, port, err := net.SplitHostPort(l)
		n, perr := strconv.Atoi(port)
		if (err != nil || perr != nil || (n >= 1 && n < 1024)) && !had[l] {
			return i18n.Errorf("cfg.privilegedPort", l)
		}
	}
	return nil
}

// listenAddrs are the addresses p listens on (SOCKS5, port forwards).
func (p *Profile) listenAddrs() []string {
	var out []string
	if p.Mode == ModeSocks && p.Socks.Listen != "" {
		out = append(out, p.Socks.Listen)
	}
	for _, f := range p.Forwards {
		out = append(out, f.Listen)
	}
	return out
}

// isLoopback reports whether the listen address hostport only accepts connections from this computer.
func isLoopback(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

// DefaultPath は既定の設定ファイルパス。
func DefaultPath() string { return defaultPath("resecon") }

// LegacyPath is where secon, the project resecon was forked from, kept the same config file.
// 'resecon service install' copies it to DefaultPath when DefaultPath does not exist yet.
func LegacyPath() string { return defaultPath("secon") }

func defaultPath(name string) string {
	if os.Geteuid() == 0 {
		return filepath.Join("/etc", name, "config.toml")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, name, "config.toml")
}

// Load rejects a missing file: treating it as empty would reset access controls.
func Load(path string) (*Config, error) {
	var c Config
	meta, err := toml.DecodeFile(path, &c)
	if err != nil {
		return nil, err
	}
	if err := c.API.checkKeys(meta, c.API.Managed); err != nil {
		return nil, err
	}
	if err := c.normalize(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

// LoadAPI reads only the [api] section of the config file, for when the profiles have an error:
// the daemon must still use the socket settings it gives (a group narrower
// than the default, say) rather than fall back to the defaults.
func LoadAPI(path string) (*API, error) {
	var c struct {
		API API `toml:"api"`
	}
	meta, err := toml.DecodeFile(path, &c)
	if err != nil {
		return nil, err
	}
	if err := c.API.checkKeys(meta, false); err != nil {
		return nil, err
	}
	return &c.API, nil
}

func (c *Config) normalize() error {
	return c.Validate()
}

// Validate は全プロファイルを検証し、既定値を補う。
func (c *Config) Validate() error {
	if err := c.API.applyPolicy(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range c.Profiles {
		p := &c.Profiles[i]
		if p.Name == "" {
			return i18n.Errorf("cfg.profileNameRequired", i+1)
		}
		if seen[p.Name] {
			return i18n.Errorf("cfg.duplicateName", p.Name)
		}
		seen[p.Name] = true
		p.Managed = c.API.Managed
		if p.Managed && p.HasPassword() {
			return fmt.Errorf("managed profile %q: remove saved VPN credentials", p.Name)
		}
		if err := p.Normalize(); err != nil {
			return i18n.Errorf("cfg.profileError", p.Name, err)
		}
		if p.Managed {
			if err := p.checkManaged(); err != nil {
				return fmt.Errorf("managed profile %q: %w", p.Name, err)
			}
		}
	}
	return nil
}

// Normalize はプロファイルを検証し、既定値を補う。
func (p *Profile) Normalize() error {
	if p.Name == "" {
		return i18n.Errorf("cfg.nameRequired")
	}
	if p.Server == "" {
		return i18n.Errorf("cfg.serverRequired")
	}
	if _, _, err := net.SplitHostPort(p.Server); err != nil {
		p.Server = net.JoinHostPort(p.Server, "443")
	}
	// Non-ASCII names could pass for another name in comparisons (see serverKey); IDNs are written
	// in their xn-- form
	host, port, _ := net.SplitHostPort(p.Server)
	if !isASCII(host) {
		return i18n.Errorf("cfg.nonASCIIHost", host)
	}
	if !validHost(host) || !validPort(port) {
		return i18n.Errorf("cfg.invalidServer", p.Server)
	}
	if p.Hub == "" {
		return i18n.Errorf("cfg.hubRequired")
	}
	if p.User == "" {
		return i18n.Errorf("cfg.userRequired")
	}
	switch p.Mode {
	case "":
		p.Mode = ModeSocks
	case ModeSocks, ModeNIC:
	default:
		return i18n.Errorf("cfg.unknownMode", p.Mode)
	}
	p.CertSHA256 = strings.ToLower(strings.ReplaceAll(p.CertSHA256, ":", ""))
	if p.Proxy != "" {
		u, err := url.Parse(p.Proxy)
		if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.Port() == "" {
			return i18n.Errorf("cfg.invalidProxy", redactedURL(p.Proxy))
		}
		if !isASCII(u.Hostname()) {
			return i18n.Errorf("cfg.nonASCIIHost", u.Hostname())
		}
		if !validHost(u.Hostname()) || !validPort(u.Port()) {
			return i18n.Errorf("cfg.invalidProxy", redactedURL(p.Proxy))
		}
	}
	if p.Auth != "" && p.Auth != AuthRadius {
		return i18n.Errorf("cfg.unknownAuth", p.Auth)
	}
	if p.AskPassword {
		if p.AutoConnect {
			return i18n.Errorf("cfg.askPasswordAutoConnect")
		}
		p.dropped = p.dropped || p.Password != "" || p.PasswordHash != ""
		p.Password, p.PasswordHash, p.PasswordSet = "", "", false // never saved
	}
	if p.PasswordHash != "" {
		if h, err := hex.DecodeString(p.PasswordHash); err != nil || len(h) != proto.SHA0Size {
			return i18n.Errorf("cfg.invalidPasswordHash")
		}
		if p.Auth == AuthRadius && p.Password == "" {
			return i18n.Errorf("cfg.radiusNeedsPassword")
		}
	}
	if p.Socks.PasswordHash != "" && !secret.Valid(p.Socks.PasswordHash) {
		return i18n.Errorf("cfg.invalidSocksPasswordHash")
	}
	if p.Mode == ModeSocks && p.Socks.Listen == "" {
		p.Socks.Listen = "127.0.0.1:1080"
	}
	if p.Socks.Listen != "" && !validListen(p.Socks.Listen) {
		return i18n.Errorf("cfg.invalidSocksListen", p.Socks.Listen)
	}
	if err := p.Static.validate(); err != nil {
		return err
	}
	for _, r := range p.NIC.Routes {
		if pr, err := netip.ParsePrefix(r); err != nil || !pr.Addr().Is4() {
			return i18n.Errorf("cfg.invalidRoute", r)
		}
	}
	for _, d := range p.NIC.DNSDomains {
		// macOS では scutil に、Linux では resolvectl に渡すので、ホスト名の文字以外は受け付けない
		if !ValidDomain(d) {
			return i18n.Errorf("cfg.invalidDNSDomain", d)
		}
	}
	if p.Socks.Username == "" && (p.Socks.HasPassword() || p.Socks.PasswordSet) {
		return i18n.Errorf("cfg.socksPasswordNeedsUser")
	}
	for _, f := range p.Forwards {
		if !validListen(f.Listen) {
			return i18n.Errorf("cfg.invalidForwardListen", f.Listen)
		}
		if _, _, err := net.SplitHostPort(f.Target); err != nil {
			return i18n.Errorf("cfg.invalidForwardTarget", f.Target)
		}
	}
	return nil
}

// Save は設定をファイルに書く (0600)。コメントは保持されない。
// The new content goes to a temporary file with a random name, created by this call (never an
// existing file, nor a link someone left there), which then replaces path.
func Save(path string, c *Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# resecon config file (resecon may rewrite it)\n\n")
	if err := toml.NewEncoder(&b).Encode(c); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.toml") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ProxyURL はプロキシ URL (未設定なら nil)。
func (p *Profile) ProxyURL() *url.URL {
	if p.Proxy == "" {
		return nil
	}
	u, _ := url.Parse(p.Proxy)
	return u
}

// AuthRadius は RADIUS / NT ドメイン認証 (パスワードを TLS 内で平文送信)。
const AuthRadius = "radius"
