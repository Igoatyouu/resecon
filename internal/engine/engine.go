// Package engine はプロファイルごとの VPN 接続を管理する (接続・再接続・リスナ)。
package engine

import (
	"errors"
	"fmt"
	"log"
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
)

// State は接続状態。
type State string

const (
	StateDisconnected State = "disconnected"
	StateConnecting   State = "connecting"
	StateConnected    State = "connected"
	StateReconnecting State = "reconnecting"
	StateFailed       State = "failed" // 設定エラーなど、再試行しても直らない
)

// Status はプロファイルの状態 (API でそのまま返す)。
type Status struct {
	Name       string    `json:"name"`
	Mode       string    `json:"mode"`
	Server     string    `json:"server"`
	Hub        string    `json:"hub"`
	User       string    `json:"user"`
	State      State     `json:"state"`
	Error      string    `json:"error,omitempty"`
	Since      time.Time `json:"since"`
	Session    string    `json:"session,omitempty"`
	ServerInfo string    `json:"server_info,omitempty"` // サーバ製品名・ビルド
	Interface  string    `json:"interface,omitempty"`   // NIC モードの仮想 NIC 名
	BytesIn    uint64    `json:"bytes_in,omitempty"`
	BytesOut   uint64    `json:"bytes_out,omitempty"`
	PacketsIn  uint64    `json:"packets_in,omitempty"`
	PacketsOut uint64    `json:"packets_out,omitempty"`
	Address    string    `json:"address,omitempty"`
	Gateway    string    `json:"gateway,omitempty"`
	DNS        []string  `json:"dns,omitempty"`
	// Networks: in nic mode, the networks the profile routes through the tunnel besides its subnet
	// (Address): the routes of nic.routes and pushed by the hub that resecon added (a route that
	// already existed is left as it is and not listed). Not the full-tunnel routes of default_gateway. resecon route and the SSH config use them to tell which profile
	// reaches an address.
	Networks []string `json:"networks,omitempty"`
	// ExistingNetworks: in nic mode, the networks of nic.routes and pushed by the hub that already
	// had a route (another VPN, the local network), which resecon left as it is: their traffic may
	// not go through the tunnel.
	ExistingNetworks []string `json:"existing_networks,omitempty"`
	// Warnings: what the connection lacks without being unsafe, such as the VPN's DNS servers when
	// they could not be set outside default_gateway.
	Warnings    []string `json:"warnings,omitempty"`
	Socks       string   `json:"socks,omitempty"`
	Forwards    []string `json:"forwards,omitempty"`
	AutoConnect bool     `json:"auto_connect"`
	// AskPassword: connecting needs the password (the profile does not save it).
	AskPassword bool `json:"ask_password,omitempty"`
	// CertCheck is how the server certificate is checked (config.CertCheckSystem, Pinned or Off).
	CertCheck string `json:"cert_check,omitempty"`
	// PasswordSaved: the profile has a saved password (trusting a new certificate then needs it).
	PasswordSaved bool `json:"password_saved,omitempty"`
	// Cert is set when the last attempt stopped on the server certificate. The profile then stays
	// stopped (state failed) until it is connected again: retrying cannot help.
	Cert *CertInfo `json:"cert,omitempty"`
}

// Certificate problems (CertInfo.Problem).
const (
	CertUntrusted = "untrusted" // not pinned, and the system does not trust it
	CertChanged   = "changed"   // not the pinned certificate
)

// CertInfo describes a server certificate that was refused. Nothing was sent to that server.
type CertInfo struct {
	Problem  string    `json:"problem"`
	SHA256   string    `json:"sha256"` // hex
	Subject  string    `json:"subject,omitempty"`
	Issuer   string    `json:"issuer,omitempty"`
	NotAfter time.Time `json:"not_after,omitzero"`
	// PinRequired: refused only because it is not pinned, which RADIUS profiles require, perhaps
	// although the system trusts it (Problem is CertUntrusted).
	PinRequired bool `json:"pin_required,omitempty"`
}

// ErrNoProfile は存在しないプロファイル名。
var ErrNoProfile = errors.New("no such profile")

// ErrPasswordRequired: the profile asks for its password at each connection (ask_password), and
// none was given.
var ErrPasswordRequired = errors.New("this profile asks for its password at each connection: type it")

// Manager は全プロファイルを管理する。
type Manager struct {
	Logf func(format string, args ...any)

	mu       sync.Mutex
	profiles map[string]*runner
	order    []string
	notify   []chan struct{}
}

func NewManager() *Manager {
	return &Manager{Logf: log.Printf, profiles: map[string]*runner{}}
}

// Apply は設定を反映する。変更・削除されたプロファイルは切断し、auto_connect のものは接続する。
func (m *Manager) Apply(cfg *config.Config) {
	m.mu.Lock()
	next := map[string]*runner{}
	var order []string
	var stopping []*runner
	var starting []*runner
	for _, p := range cfg.Profiles {
		order = append(order, p.Name)
		if r, ok := m.profiles[p.Name]; ok && reflect.DeepEqual(r.profile, p) {
			next[p.Name] = r
			continue
		}
		if r, ok := m.profiles[p.Name]; ok {
			stopping = append(stopping, r)
		}
		r := newRunner(p, m)
		next[p.Name] = r
		if p.AutoConnect {
			starting = append(starting, r)
		}
	}
	for name, r := range m.profiles {
		if _, ok := next[name]; !ok {
			stopping = append(stopping, r)
		}
	}
	m.profiles, m.order = next, order
	m.changed()
	m.mu.Unlock()

	// 停止中の runner は状態通知のため m.mu を取るので、ロックの外で待つ
	var wg sync.WaitGroup
	for _, r := range stopping {
		wg.Add(1)
		go func() { defer wg.Done(); r.stop() }()
	}
	wg.Wait()
	for _, r := range starting {
		r.start("") // auto_connect: never with ask_password
	}
}

func (m *Manager) get(name string) (*runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.profiles[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoProfile, name)
	}
	return r, nil
}

// Connect はプロファイルを接続状態にする (既に接続中なら何もしない)。
// password is for a profile that asks for it at each connection (ask_password), and ignored by
// others: it is kept in memory until the profile stops.
func (m *Manager) Connect(name, password string) error {
	// 取得と開始をロック内で行う。間に Apply が入って置き換え済みの古い runner を
	// 開始してしまうと、どこからも止められなくなるため (start は待たないのでロック内で安全)
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.profiles[name]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNoProfile, name)
	}
	return r.start(password)
}

// PendingCert returns the certificate the last attempt of profile name refused (nil if none), with
// the settings that attempt used.
func (m *Manager) PendingCert(name string) (*CertInfo, config.Profile, error) {
	r, err := m.get(name)
	if err != nil {
		return nil, config.Profile{}, err
	}
	return r.getStatus().Cert, r.profile, nil
}

// Disconnect はプロファイルを切断する。
func (m *Manager) Disconnect(name string) error {
	r, err := m.get(name)
	if err != nil {
		return err
	}
	r.stop()
	return nil
}

// Status は全プロファイルの状態を設定ファイルの順に返す。
func (m *Manager) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.order))
	for _, name := range m.order {
		out = append(out, m.profiles[name].getStatus())
	}
	return out
}

// Subscribe は状態変化のたびに通知を受け取るチャネルを返す (取りこぼしはまとめられる)。
func (m *Manager) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.notify = append(m.notify, ch)
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		for i, c := range m.notify {
			if c == ch {
				m.notify = append(m.notify[:i], m.notify[i+1:]...)
				break
			}
		}
	}
}

// changed は購読者に通知する (m.mu を保持して呼ぶ)。
func (m *Manager) changed() {
	for _, c := range m.notify {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) notifyChanged() {
	m.mu.Lock()
	m.changed()
	m.mu.Unlock()
}

// Close は全プロファイルを切断する。
func (m *Manager) Close() {
	m.mu.Lock()
	rs := make([]*runner, 0, len(m.profiles))
	for _, r := range m.profiles {
		rs = append(rs, r)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, r := range rs {
		wg.Add(1)
		go func() { defer wg.Done(); r.stop() }()
	}
	wg.Wait()
}

// Names はプロファイル名一覧 (補完用)。
func (m *Manager) Names() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := append([]string(nil), m.order...)
	sort.Strings(names)
	return names
}
