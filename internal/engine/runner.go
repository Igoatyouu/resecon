package engine

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/forward"
	"github.com/Igoatyouu/resecon/internal/proto"
	"github.com/Igoatyouu/resecon/internal/secret"
	"github.com/Igoatyouu/resecon/internal/socks5"
	"github.com/Igoatyouu/resecon/internal/transport"
)

const (
	minBackoff = time.Second
	maxBackoff = time.Minute
)

// runner は 1 プロファイルの接続ループ。
type runner struct {
	profile config.Profile
	m       *Manager
	mac     net.HardwareAddr // プロファイルごとに固定 (DHCP で同じアドレスをもらうため)

	mu     sync.Mutex
	status Status
	// typed is the password given to Connect for a profile that does not save it (ask_password),
	// until it stops.
	typed  string
	cancel context.CancelFunc
	done   chan struct{}

	dialer atomic.Pointer[dialerBox]
	sess   atomic.Pointer[proto.Session] // 送受信量の取得用
}

type dialerBox struct{ d forward.Dialer }

func newRunner(p config.Profile, m *Manager) *runner {
	r := &runner{profile: p, m: m, mac: profileMAC(p.Name)}
	r.status = Status{Name: p.Name, Mode: p.Mode, Server: p.Server, Hub: p.Hub, User: p.User, State: StateDisconnected, Since: time.Now(), AutoConnect: p.AutoConnect, CertCheck: p.CertCheck(), PasswordSaved: p.HasPassword(), AskPassword: p.AskPassword}
	return r
}

// DialContext は現在のセッションで Dial する (未接続ならエラー)。リスナは再接続をまたいで生き続ける。
func (r *runner) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	b := r.dialer.Load()
	if b == nil {
		return nil, errors.New("vpn is not connected")
	}
	return b.d.DialContext(ctx, network, addr)
}

func (r *runner) getStatus() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.status
	s.DNS = append([]string(nil), s.DNS...)
	s.Forwards = append([]string(nil), s.Forwards...)
	s.Warnings = append([]string(nil), s.Warnings...)
	if s.Cert != nil {
		c := *s.Cert
		s.Cert = &c
	}
	if sess := r.sess.Load(); sess != nil && s.State == StateConnected {
		s.BytesIn, s.BytesOut, s.PacketsIn, s.PacketsOut = sess.Stats()
	}
	return s
}

func (r *runner) update(f func(s *Status)) {
	r.mu.Lock()
	prev := r.status.State
	f(&r.status)
	if r.status.State != prev {
		r.status.Since = time.Now()
	}
	r.mu.Unlock()
	r.m.notifyChanged()
}

func (r *runner) setState(st State, err error) {
	r.update(func(s *Status) {
		s.State = st
		s.Error = ""
		s.Cert = certProblem(err)
		if err != nil {
			s.Error = err.Error()
		}
		if st != StateConnected {
			s.Session, s.Address, s.Gateway, s.DNS, s.ServerInfo, s.Interface = "", "", "", nil, "", ""
			s.Networks, s.ExistingNetworks = nil, nil
			s.Warnings = nil
		}
	})
}

func (r *runner) start(password string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		return nil
	}
	if r.profile.AskPassword {
		if password == "" {
			return ErrPasswordRequired
		}
		r.typed = password
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	go r.run(ctx, r.done)
	return nil
}

// loginConfig is how to log in with profile p, password being the password of this connection
// (see runner.password). A profile that saves only its password's hash logs in with the hash.
func loginConfig(p config.Profile, password string) (proto.LoginConfig, error) {
	login := proto.LoginConfig{Hub: p.Hub, Username: p.User, Password: password, AuthType: proto.AuthPassword}
	switch {
	case p.AskPassword && password == "":
		// Stopping meanwhile forgot it: never fall back to an anonymous login
		return login, ErrPasswordRequired
	case p.Auth == config.AuthRadius && password != "":
		login.AuthType = proto.AuthPlainPassword
	case password != "":
	case !p.AskPassword && p.Auth != config.AuthRadius && p.PasswordHash != "":
		login.PasswordHash = p.SoftEtherHash()
	default:
		login.AuthType = proto.AuthAnonymous
	}
	return login, nil
}

// forgetPassword drops the password typed for this connection (ask_password).
func (r *runner) forgetPassword() {
	r.mu.Lock()
	r.typed = ""
	r.mu.Unlock()
}

// password is the VPN password of this connection: the saved one, or the one typed for it.
func (r *runner) password() string {
	if !r.profile.AskPassword {
		return r.profile.Password
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.typed
}

func (r *runner) stop() {
	r.mu.Lock()
	cancel, done := r.cancel, r.done
	r.cancel, r.done, r.typed = nil, nil, ""
	r.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (r *runner) logf(format string, args ...any) {
	r.m.Logf("[%s] "+format, append([]any{r.profile.Name}, args...)...)
}

func (r *runner) run(ctx context.Context, done chan struct{}) {
	defer close(done)

	lns, err := r.listen()
	if err != nil {
		r.logf("%v", err)
		r.forgetPassword()
		r.setState(StateFailed, err)
		r.stopSelf(done)
		return
	}
	defer func() {
		for _, ln := range lns {
			ln.Close()
		}
	}()

	backoff := minBackoff
	state := StateConnecting
	for {
		r.setState(state, nil)
		start := time.Now()
		err := r.session(ctx)
		if ctx.Err() != nil {
			break
		}
		if certProblem(err) != nil {
			// Nothing was sent to the server. Retrying cannot help until someone checks the
			// certificate (the app asks, 'resecon trust' pins it): stay stopped until then
			r.logf("stopped: %v", err)
			for _, ln := range lns {
				ln.Close() // before stopSelf: a Connect right after must find the ports free
			}
			r.forgetPassword() // before the state: whoever sees "failed" sees it gone
			r.setState(StateFailed, err)
			r.stopSelf(done)
			return
		}
		r.logf("disconnected: %v", err)
		var se *proto.ServerError
		if r.profile.AskPassword && errors.As(err, &se) && se.Code == errAuthFailed {
			// A typed password that the server refuses is not tried again: it is asked for again
			for _, ln := range lns {
				ln.Close()
			}
			r.forgetPassword() // before the state: whoever sees "failed" sees it gone
			r.setState(StateFailed, err)
			r.stopSelf(done)
			return
		}
		if errors.As(err, &se) && (se.Code == 8 || se.Code == 9 || se.Code == 7) {
			// HUB 無し・認証失敗は再試行しても直らないが、設定変更までゆっくり再試行する
			backoff = maxBackoff
		} else if time.Since(start) > maxBackoff {
			backoff = minBackoff
		}
		r.setState(StateReconnecting, err)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if ctx.Err() != nil {
			break
		}
		backoff = min(backoff*2, maxBackoff)
		state = StateReconnecting
	}
	r.setState(StateDisconnected, nil)
	r.logf("stopped")
}

// errAuthFailed is the server's error for a wrong user name or password (ERR_AUTH_FAILED).
const errAuthFailed = 9

// stopSelf marks the runner as stopped from inside run (done is the run's channel), so that the
// next Connect starts it again.
func (r *runner) stopSelf(done chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done == done {
		r.cancel()
		r.cancel, r.done, r.typed = nil, nil, ""
	}
}

// certProblem describes err if the server certificate was refused (nil otherwise).
func certProblem(err error) *CertInfo {
	var ue *transport.UntrustedCertError
	var me *transport.CertMismatchError
	switch {
	case errors.As(err, &ue):
		return &CertInfo{Problem: CertUntrusted, SHA256: ue.Fingerprint, Subject: ue.Subject, Issuer: ue.Issuer, NotAfter: ue.NotAfter,
			PinRequired: errors.Is(err, transport.ErrPinRequired)}
	case errors.As(err, &me):
		return &CertInfo{Problem: CertChanged, SHA256: me.Fingerprint}
	}
	return nil
}

// listen はプロファイルのリスナ (SOCKS5 / ポートフォワード) を開く。
func (r *runner) listen() ([]net.Listener, error) {
	p := r.profile
	// Also checked when a profile is saved; a config file edited by hand gets here
	if err := p.CheckListeners(); err != nil {
		return nil, err
	}
	var lns []net.Listener
	fail := func(err error) ([]net.Listener, error) {
		for _, ln := range lns {
			ln.Close()
		}
		return nil, err
	}
	var socksAddr string
	var fwds []string
	if p.Mode == config.ModeSocks && p.Socks.Listen != "" {
		ln, err := listenTCP(p.Socks.Listen)
		if err != nil {
			return fail(fmt.Errorf("socks5 listen: %w", err))
		}
		lns = append(lns, ln)
		socksAddr = ln.Addr().String()
		srv := &socks5.Server{Dialer: r, Username: p.Socks.Username, CheckPassword: socksPasswordCheck(p.Socks), Logf: r.logf}
		go srv.Serve(ln)
	}
	for _, f := range p.Forwards {
		ln, err := listenTCP(f.Listen)
		if err != nil {
			return fail(fmt.Errorf("forward listen: %w", err))
		}
		lns = append(lns, ln)
		fwds = append(fwds, ln.Addr().String()+" -> "+f.Target)
		go forward.Serve(ln, r, f.Target, r.logf)
	}
	r.update(func(s *Status) { s.Socks, s.Forwards = socksAddr, fwds })
	return lns, nil
}

// session は 1 回分の接続を行い、切断されるまでブロックする。
func (r *runner) session(ctx context.Context) error {
	p := r.profile
	conn, err := transport.Dial(ctx, transportOptions(p))
	if err != nil {
		return err
	}
	login, err := loginConfig(p, r.password())
	if err != nil {
		conn.Close()
		return err
	}
	sess, hello, err := proto.Handshake(conn, login)
	if err != nil {
		conn.Close()
		return err
	}
	defer sess.Close()
	r.sess.Store(sess)
	defer r.sess.Store(nil)
	r.update(func(s *Status) {
		s.ServerInfo = fmt.Sprintf("%s (ver %d.%02d build %d)", hello.Server, hello.Version/100, hello.Version%100, hello.Build)
	})
	r.logf("session %s established (%s)", sess.Welcome.SessionName, p.Server)
	if sess.Welcome.Message != "" {
		r.logf("server message: %q", sess.Welcome.Message) // quoted: the server chooses it
	}

	mode, ok := modes[p.Mode]
	if !ok {
		return fmt.Errorf("mode %q is not supported on this platform", p.Mode)
	}
	return mode(ctx, r, sess)
}

// transportOptions is how to reach the server of p. With default_gateway, IPv6 is blocked outside
// the local networks (see nic.Apply): the connection to the server must then use IPv4.
func transportOptions(p config.Profile) transport.Options {
	o := transport.Options{
		Server:             p.Server,
		Proxy:              p.ProxyURL(),
		InsecureSkipVerify: p.Insecure,
		PinSHA256:          p.CertSHA256,
		// RADIUS sends the password as is: only to a pinned certificate
		RequirePin: p.Auth == config.AuthRadius,
	}
	if p.Mode == config.ModeNIC && p.NIC.DefaultGateway {
		o.Network = "tcp4"
	}
	return o
}

// connected は接続完了をステータスに反映する。
// warnings is what the connection lacks without being unsafe (see nic.Apply).
func (r *runner) connected(sess *proto.Session, iface, addr, gw string, dns, warnings []string) {
	r.update(func(s *Status) {
		s.State, s.Error = StateConnected, ""
		s.Session, s.Interface, s.Address, s.Gateway, s.DNS = sess.Welcome.SessionName, iface, addr, gw, dns
		s.Warnings = warnings
	})
}

// modeFunc は接続済みセッションを各モードで動かし、終了するまでブロックする。
type modeFunc func(ctx context.Context, r *runner, sess *proto.Session) error

var modes = map[string]modeFunc{
	config.ModeSocks: runSocksMode,
}

// profileMAC はプロファイル名とホスト名から安定した MAC アドレスを作る。
func profileMAC(name string) net.HardwareAddr {
	host, _ := os.Hostname()
	h := proto.SHA0([]byte("secon-mac:" + host + ":" + name))
	mac := net.HardwareAddr(h[:6])
	mac[0] = 0x5e // ローカル管理・ユニキャスト
	return mac
}

// socksPasswordCheck checks the SOCKS5 password against the saved one, or its hash.
func socksPasswordCheck(s config.Socks) func(string) bool {
	if s.PasswordHash != "" {
		return secret.NewVerifier(s.PasswordHash).Verify
	}
	want := []byte(s.Password)
	return func(pass string) bool { return subtle.ConstantTimeCompare([]byte(pass), want) == 1 }
}

// localhost is allowed as a local-only address. Avoid resolving it to any
// non-loopback interface through DNS or a host file.
func listenTCP(addr string) (net.Listener, error) {
	if host, port, err := net.SplitHostPort(addr); err == nil && strings.EqualFold(host, "localhost") {
		addr = net.JoinHostPort("127.0.0.1", port)
	}
	return net.Listen("tcp", addr)
}
