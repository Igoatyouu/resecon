// Package transport は VPN サーバまでの TCP / HTTP CONNECT / TLS 接続を扱う。
package transport

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// Options は VPN サーバへの接続設定。
type Options struct {
	Server string   // host:port
	Proxy  *url.URL // http://[user:pass@]host:port。nil なら直結

	// サーバ証明書の検証。PinSHA256 (DER の SHA-256, hex) が空でなければ一致を要求する。
	// どちらも指定が無い場合は OS の信頼ストアで検証する。
	InsecureSkipVerify bool
	PinSHA256          string
	// RequirePin refuses any certificate that is not pinned, even one the system trusts and even
	// with InsecureSkipVerify, with an *UntrustedCertError whose Err is ErrPinRequired: for
	// credentials sent as they are (RADIUS), which a server that passes the check would receive.
	RequirePin bool

	Timeout time.Duration // TCP 接続〜TLS ハンドシェイクまで

	// Network is "tcp4" to connect over IPv4 only (to the server, or to the proxy). Empty: "tcp".
	Network string

	rootCAs *x509.CertPool // tests: in place of the system's trust store
}

// ErrPinRequired: the certificate is refused because it is not pinned (Options.RequirePin).
var ErrPinRequired = errors.New("this profile sends its password as is (RADIUS), so the server certificate must be pinned, even one the system trusts")

// ErrProxyAuth はプロキシ認証の失敗。
var ErrProxyAuth = errors.New("proxy authentication failed")

// Dial は TCP (必要ならプロキシ経由) → TLS まで行う。
func Dial(ctx context.Context, opts Options) (*tls.Conn, error) {
	if opts.Timeout == 0 {
		opts.Timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	host, _, err := net.SplitHostPort(opts.Server)
	if err != nil {
		return nil, err
	}
	network := opts.Network
	if network == "" {
		network = "tcp"
	}

	var d net.Dialer
	var raw net.Conn
	if opts.Proxy != nil {
		raw, err = d.DialContext(ctx, network, opts.Proxy.Host)
		if err != nil {
			return nil, fmt.Errorf("connect to proxy: %w", err)
		}
		if err := httpConnect(ctx, raw, opts.Proxy, opts.Server); err != nil {
			raw.Close()
			return nil, err
		}
	} else {
		raw, err = d.DialContext(ctx, network, opts.Server)
		if err != nil {
			return nil, err
		}
	}

	cfg := &tls.Config{ServerName: host, RootCAs: opts.rootCAs}
	switch pin := NormalizeFingerprint(opts.PinSHA256); {
	case pin != "":
		// SoftEther サーバは自己署名証明書が普通なので、ピン留めは独自に検証する
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if got := CertFingerprint(cs); got != pin {
				return &CertMismatchError{Fingerprint: got, Pinned: pin}
			}
			return nil
		}
	case opts.RequirePin:
		// The handshake stops here: nothing is sent, and the user sees the fingerprint to pin
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the server presented no certificate")
			}
			return newUntrustedCert(cs.PeerCertificates[0], ErrPinRequired)
		}
	case opts.InsecureSkipVerify:
		cfg.InsecureSkipVerify = true
	}
	// The handshake ends before anything else is sent: a refused certificate never sees the login
	conn := tls.Client(raw, cfg)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		var cve *tls.CertificateVerificationError
		if errors.As(err, &cve) && len(cve.UnverifiedCertificates) > 0 {
			return nil, newUntrustedCertError(cve)
		}
		var me *CertMismatchError
		if errors.As(err, &me) {
			return nil, me
		}
		var ue *UntrustedCertError
		if errors.As(err, &ue) {
			return nil, ue
		}
		return nil, fmt.Errorf("tls handshake: %w", err)
	}
	return conn, nil
}

// UntrustedCertError is returned when the server certificate is not pinned and the system does not
// trust it (a self-signed certificate, usually). Nothing was sent to the server.
type UntrustedCertError struct {
	Fingerprint string // SHA-256 of the certificate (DER), hex
	Subject     string
	Issuer      string
	NotAfter    time.Time
	Err         error // why the system refused it
}

func newUntrustedCertError(cve *tls.CertificateVerificationError) *UntrustedCertError {
	return newUntrustedCert(cve.UnverifiedCertificates[0], cve.Err)
}

func newUntrustedCert(c *x509.Certificate, why error) *UntrustedCertError {
	sum := sha256.Sum256(c.Raw)
	return &UntrustedCertError{
		Fingerprint: hex.EncodeToString(sum[:]),
		Subject:     c.Subject.String(),
		Issuer:      c.Issuer.String(),
		NotAfter:    c.NotAfter,
		Err:         why,
	}
}

func (e *UntrustedCertError) Error() string {
	if errors.Is(e.Err, ErrPinRequired) {
		return fmt.Sprintf("the server certificate is not pinned (SHA-256 %s): %v", FormatFingerprint(e.Fingerprint), e.Err)
	}
	return fmt.Sprintf("the server certificate is not trusted (SHA-256 %s): %v", FormatFingerprint(e.Fingerprint), e.Err)
}

func (e *UntrustedCertError) Unwrap() error { return e.Err }

// CertMismatchError is returned when the server certificate is not the pinned one. Nothing was sent
// to the server.
type CertMismatchError struct {
	Fingerprint string // SHA-256 of the certificate the server presented, hex
	Pinned      string
}

func (e *CertMismatchError) Error() string {
	return fmt.Sprintf("the server certificate changed: SHA-256 %s, pinned %s", FormatFingerprint(e.Fingerprint), FormatFingerprint(e.Pinned))
}

// NormalizeFingerprint returns a SHA-256 fingerprint in lower-case hex without colons.
func NormalizeFingerprint(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
}

// FormatFingerprint writes a hex fingerprint as upper-case byte pairs separated by colons, the way
// certificate dialogs show it.
func FormatFingerprint(hexFP string) string {
	s := strings.ToUpper(NormalizeFingerprint(hexFP))
	var b strings.Builder
	for i := 0; i < len(s); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(s[i:min(i+2, len(s))])
	}
	return b.String()
}

// CertFingerprint はサーバ証明書 (リーフ) DER の SHA-256 を hex で返す。
func CertFingerprint(cs tls.ConnectionState) string {
	if len(cs.PeerCertificates) == 0 {
		return ""
	}
	sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
	return hex.EncodeToString(sum[:])
}

// httpConnect は HTTP プロキシに CONNECT を送ってトンネルを張る。
func httpConnect(ctx context.Context, conn net.Conn, proxy *url.URL, target string) error {
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
		defer conn.SetDeadline(time.Time{})
	}
	host, _, _ := net.SplitHostPort(target)
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.0\r\n", target)
	fmt.Fprintf(&b, "Host: %s\r\n", host)
	b.WriteString("Content-Length: 0\r\nProxy-Connection: Keep-Alive\r\nPragma: no-cache\r\n")
	// 本家と同じく、ユーザ名とパスワードが両方あるときだけ認証ヘッダを送る
	if u := proxy.User; u != nil {
		if pass, ok := u.Password(); ok && u.Username() != "" && pass != "" {
			cred := base64.StdEncoding.EncodeToString([]byte(u.Username() + ":" + pass))
			fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", cred)
		}
	}
	b.WriteString("\r\n")
	if _, err := conn.Write([]byte(b.String())); err != nil {
		return err
	}

	// TLS 開始前にサーバからデータは来ないが、念のため 1 バイトずつ読んで先読みしない
	r := bufio.NewReaderSize(&byteReader{conn}, 16)
	status, err := r.ReadString('\n')
	if err != nil {
		return fmt.Errorf("proxy response: %w", err)
	}
	f := strings.Fields(status)
	if len(f) < 2 || !strings.HasPrefix(f[0], "HTTP/1.") {
		return fmt.Errorf("proxy: invalid response %q", strings.TrimSpace(status))
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return fmt.Errorf("proxy response: %w", err)
		}
		if strings.TrimRight(line, "\r\n") == "" {
			break
		}
	}
	switch {
	case strings.HasPrefix(f[1], "2"):
		return nil
	case f[1] == "401" || f[1] == "403" || f[1] == "407":
		return ErrProxyAuth
	default:
		return fmt.Errorf("proxy: CONNECT failed: %s", strings.TrimSpace(status))
	}
}

// byteReader は 1 回の Read で 1 バイトだけ読む (bufio に先読みさせないため)。
type byteReader struct{ c net.Conn }

func (b *byteReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return b.c.Read(p[:1])
}
