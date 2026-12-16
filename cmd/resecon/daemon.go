package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"os/user"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/Igoatyouu/resecon/internal/api"
	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/nic"
	"github.com/Igoatyouu/resecon/internal/service"
	"github.com/Igoatyouu/resecon/internal/transport"
)

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	managed := fs.Bool("managed", false, "require managed policy at startup")
	cfgPath := fs.String("config", config.DefaultPath(), "config file")
	socket := fs.String("socket", "", "control socket (default: api.socket from the config file, or "+api.DefaultSocket()+")")
	fs.Parse(args)

	// 設定ファイルに誤りがあっても起動する (起動失敗→再起動を繰り返さないように)。
	// その場合は接続設定なしで動き、修正後の 'resecon reload' で反映する
	cfg, loadErr := loadConfig(*cfgPath)
	if *managed {
		if loadErr != nil {
			return fmt.Errorf("managed configuration: %w", loadErr)
		}
		if !cfg.API.Managed {
			return fmt.Errorf("managed service requires api.managed = true")
		}
	}
	if loadErr != nil {
		log.Printf("config: %v (starting without profiles; fix it and run 'resecon reload')", loadErr)
		cfg = &config.Config{}
		if a, err := loadAPISection(*cfgPath); err == nil {
			cfg.API = *a
		}
	}
	if cfg.API.Managed && (os.Geteuid() != 0 || *socket != "" && *socket != api.SystemSocket) {
		return fmt.Errorf("managed mode requires the system daemon and the default socket")
	}
	if *socket == "" {
		*socket = cfg.API.Socket
	}
	if *socket == "" {
		*socket = api.DefaultSocket()
	}
	group, err := socketGroup(*cfgPath, cfg, loadErr)
	if err != nil {
		// The file may name a narrower group than the default: until it can be read, only root
		// can use the socket ('sudo resecon reload' then applies the group of the file)
		log.Printf("config: %v (only root can use the socket until the file is fixed)", err)
	}

	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.Printf("resecon daemon starting (config %s, socket %s)", *cfgPath, *socket)

	// macOS のソケット起動では launchd が待ち受けているソケットを受け取る。ソケットは launchd の
	// ものなので終了時に消さない (消すと次の接続で起動できなくなる)
	ln, err := service.ActivatedListener(service.SocketName)
	if err != nil {
		return err
	}
	activated := ln != nil
	if activated {
		if err := checkActivatedGroup(group); err != nil {
			ln.Close()
			return err
		}
		log.Printf("started on demand by launchd")
	} else {
		// 先にソケットを確保する。別のデーモンが動いていたら、接続を始める前にここで終わる
		if ln, err = api.Listen(*socket, group); err != nil {
			return err
		}
		defer ln.Close()
	}

	nic.CleanupStale(log.Printf) // 前回の異常終了で残った DNS 設定など
	m := engine.NewManager()
	defer m.Close()
	if loadErr == nil {
		hashSavedPasswords(*cfgPath, cfg)
	}
	store := &configStore{path: *cfgPath, cfg: cfg, m: m, activated: activated, group: group}
	if !activated {
		// The group of the socket follows the file (launchd's socket follows the plist instead)
		store.socket = *socket
	}
	m.Apply(cfg)

	quit := make(chan struct{})
	var once sync.Once
	shutdown := func() { once.Do(func() { stopDaemon(quit, activated) }) }
	srv := &api.Server{Manager: m, Store: store, Reload: store.reload, Shutdown: shutdown, SocketGroupGen: store.groupGen.Load,
		Managed: store.managed, RootOnly: store.rootOnly.Load}
	go func() {
		if err := srv.Serve(ln); err != nil {
			log.Printf("api: %v", err)
		}
	}()
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	for {
		select {
		case <-ctx.Done():
			log.Printf("shutting down")
			return nil
		case <-quit:
			log.Printf("shutting down (requested via API)")
			return nil
		case <-hup:
			if err := srv.ReloadFromSignal(); err != nil {
				log.Printf("reload: %v", err)
			}
		}
	}
}

// stopDaemon は API からの停止要求を処理する。launchd / systemd 管理下ならそちらに止めてもらい
// (自分で終了すると KeepAlive / Restart で起動し直される)、そうでなければ quit を閉じて終了する。
// ソケット起動 (activated) なら KeepAlive が無いのでそのまま終了する。launchd に止めてもらう
// (bootout) と登録ごと外れて、次の接続で起動されなくなる。
func stopDaemon(quit chan struct{}, activated bool) {
	if service.Managed() && !activated {
		err := service.StopSelf(os.Geteuid() != 0)
		if err == nil {
			log.Printf("stop requested via API; asking the service manager to stop")
			return
		}
		log.Printf("stop via service manager: %v (exiting instead)", err)
	}
	close(quit)
}

// loadConfig reads the config file. As root, the file and its folders must belong to root and be
// writable only by root (see service.CheckRootOnly): the daemon would otherwise follow, and
// rewrite, a file that a user can change.
func loadConfig(path string) (*config.Config, error) {
	if checkConfigOwner && os.Geteuid() == 0 {
		if err := service.CheckRootOnly(path); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := tightenConfigMode(path); err != nil {
		return nil, err
	}
	return config.Load(path)
}

// hashSavedPasswords replaces, in c and in the file at path, the saved passwords resecon does not
// need as they are by their hash (see config.Profile.HashPasswords): a file from an older
// version, or written by hand, held them in clear. Comments of a hand-written file are lost, as
// with any change saved by the daemon.
//
// c changes only if the file could be written: otherwise each reload would hash the SOCKS5
// password again with a new salt, so the profile would look changed and reconnect.
func hashSavedPasswords(path string, c *config.Config) {
	next := *c
	next.Profiles = append([]config.Profile(nil), c.Profiles...)
	changed, err := next.HashPasswords()
	if err != nil {
		log.Printf("config: hashing the saved passwords: %v", err)
		return
	}
	if !changed {
		return
	}
	if err := config.Save(path, &next); err != nil {
		log.Printf("config: saving %s with the passwords hashed: %v (they stay in clear in the file)", path, err)
		return
	}
	c.Profiles = next.Profiles
	log.Printf("config: replaced the saved passwords in %s by their hash", path)
}

// tightenConfigMode makes the config file readable by its owner only, as resecon creates it: it
// holds RADIUS and proxy passwords in clear and the hashes of the others, and a file rewritten by
// hand (sudo vim, a copy) may come back readable by everyone.
func tightenConfigMode(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular config file", path)
	}
	if fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%s must be private and owned by the daemon user", path)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("make config private: %w", err)
	}
	log.Printf("config: made %s readable by its owner only", path)
	return nil
}

// loadAPISection reads only the [api] section of the config file, with the same owner check as
// loadConfig.
func loadAPISection(path string) (*config.API, error) {
	if checkConfigOwner && os.Geteuid() == 0 {
		if err := service.CheckRootOnly(path); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := tightenConfigMode(path); err != nil {
		return nil, err
	}
	return config.LoadAPI(path)
}

// socketGroup is the group allowed to use the socket of the daemon whose config file at path loaded
// as cfg (loadErr: why it did not). When the profiles have an error, the [api] section still
// applies. When the file cannot be read at all, it returns "" (only root) and an error: falling back
// to the default group could open the socket to more people than the file allows.
func socketGroup(path string, cfg *config.Config, loadErr error) (string, error) {
	a := cfg.API
	if loadErr != nil {
		sec, err := loadAPISection(path)
		if err != nil {
			return "", err
		}
		a = *sec
	}
	if a.Group == "" {
		return defaultAPIGroup(), nil
	}
	return a.Group, nil
}

// checkConfigOwner is turned off by the tests, which may run as root with files in /tmp.
var checkConfigOwner = true

// configStore は設定ファイルとデーモンの状態を同期させる。
type configStore struct {
	path string
	m    *engine.Manager

	// socket, if set, is the daemon's own socket, whose group (group) follows the [api] group of the
	// file at each reload
	socket string
	group  string
	// groupGen changes with group (see api.Server.SocketGroupGen)
	groupGen  atomic.Uint64
	rootOnly  atomic.Bool
	activated bool

	mu  sync.Mutex
	cfg *config.Config
}

// reload は設定ファイルを読み直して反映する。保存 (update) と同じロックの中で行い、
// 読み込みと反映の間に保存が割り込んで古い設定に戻ることを防ぐ。
func (s *configStore) reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := loadConfig(s.path)
	if err != nil {
		return err
	}
	if s.cfg.API.Managed && !c.API.Managed {
		return fmt.Errorf("restart the service to disable managed mode")
	}
	if c.API.Managed && !s.activated && (os.Geteuid() != 0 || s.socket != api.SystemSocket) {
		return fmt.Errorf("managed mode requires the system daemon and the default socket")
	}
	if err := s.applySocketGroup(c); err != nil {
		return err
	}
	hashSavedPasswords(s.path, c)
	s.cfg = c
	s.m.Apply(c)
	log.Printf("config reloaded")
	return nil
}

func (s *configStore) managed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.API.Managed
}

// launchd owns this socket. A changed config alone cannot change its group.
func checkActivatedGroup(group string) error {
	fi, err := os.Lstat(api.SystemSocket)
	if err != nil {
		return err
	}
	g, err := user.LookupGroup(group)
	if err != nil {
		return fmt.Errorf("launchd socket group: %w", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || fi.Mode().Type() != os.ModeSocket || st.Uid != 0 || fi.Mode().Perm() != 0660 || strconv.Itoa(int(st.Gid)) != g.Gid {
		return fmt.Errorf("launchd socket permissions do not match the configuration: run sudo resecon service install")
	}
	return nil
}

// Revoke old connections even if the group lookup or chmod fails. Keep the
// previous profiles and limit access to root until a successful reload.
func (s *configStore) applySocketGroup(c *config.Config) error {
	if s.socket == "" && !s.activated {
		return nil
	}
	group, err := socketGroup(s.path, c, nil)
	if err != nil {
		return err
	}
	if group == s.group && !s.rootOnly.Load() && !s.activated && !c.API.Managed {
		return nil
	}
	if s.activated {
		err = checkActivatedGroup(group)
	} else {
		err = api.SetSocketGroup(s.socket, group)
	}
	if err != nil {
		s.rootOnly.Store(true)
		s.groupGen.Add(1)
		if !s.activated {
			if restrictErr := api.SetSocketGroup(s.socket, ""); restrictErr != nil {
				log.Printf("restrict socket: %v (API restricted to root)", restrictErr)
			}
		}
		return fmt.Errorf("socket group %q: %w (API restricted to root)", group, err)
	}
	if group != s.group || s.rootOnly.Load() || c.API.Managed {
		s.group = group
		s.rootOnly.Store(false)
		s.groupGen.Add(1)
	}
	return nil
}

// Profiles はパスワードを伏せた接続設定の一覧 (API で返す)。
func (s *configStore) Profiles() []config.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]config.Profile, 0, len(s.cfg.Profiles))
	for _, p := range s.cfg.Profiles {
		out = append(out, p.Redacted())
	}
	return out
}

// update は設定ファイルを読み直したうえで変更し、検証・保存・反映する。
// メモリ上の設定から書き出すと、手で編集してまだ reload していない内容を消してしまうため。
func (s *configStore) update(f func(c *config.Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.API.Managed || s.rootOnly.Load() {
		return config.ErrProfilesLocked
	}
	next, err := loadConfig(s.path)
	if err != nil {
		return i18n.Errorf("cfg.fileError", err)
	}
	// Do not let a request authorized under the old policy implicitly
	// reload a different access policy from disk.
	if next.API != s.cfg.API {
		return fmt.Errorf("API policy changed: reload the daemon first")
	}
	if err := f(next); err != nil {
		return err
	}
	if err := next.Validate(); err != nil {
		return err
	}
	if _, err := next.HashPasswords(); err != nil {
		return err
	}
	if err := config.Save(s.path, next); err != nil {
		return err
	}
	s.cfg = next
	s.m.Apply(next)
	return nil
}

// PutProfile adds p (oldName "") or replaces profile oldName with it. Saved passwords sent back
// redacted are kept only if p does not send them somewhere else (see config.KeepPasswords).
func (s *configStore) PutProfile(oldName string, p config.Profile) error {
	// Normalize first: the listener check must see the mode and addresses that will be used
	if err := p.Normalize(); err != nil {
		return err
	}
	return s.update(func(c *config.Config) error {
		if c.API.LockProfiles {
			return config.ErrProfilesLocked
		}
		if oldName == "" {
			if err := p.KeepPasswords(nil); err != nil {
				return err
			}
			if err := p.CheckNewPrivilegedPorts(nil); err != nil {
				return err
			}
			// After KeepPasswords: the check must see the passwords that will really be used
			if err := p.CheckListeners(); err != nil {
				return err
			}
			c.Profiles = append(c.Profiles, p)
			return nil
		}
		for i := range c.Profiles {
			if c.Profiles[i].Name == oldName {
				if err := p.KeepPasswords(&c.Profiles[i]); err != nil {
					return err
				}
				if err := p.CheckNewPrivilegedPorts(&c.Profiles[i]); err != nil {
					return err
				}
				if err := p.CheckListeners(); err != nil {
					return err
				}
				c.Profiles[i] = p
				return nil
			}
		}
		return fmt.Errorf("%w: %s", engine.ErrNoProfile, oldName)
	})
}

// TrustCert pins the server certificate that the last connection attempt of profile name refused
// as untrusted, if its SHA-256 is fp.
//
// Having received the certificate proves little: the daemon sets the routes and DNS of every
// profile, so a program that can reach the socket can make a profile's server name lead to a host
// of its own (with another profile). So a profile with a saved password is pinned only with that
// password (password, which replaces the saved one): a saved password is never sent to a
// certificate it was not saved with. The proxy password is kept (it is sent before TLS anyway).
func (s *configStore) TrustCert(name, fp, password string) error {
	fp = transport.NormalizeFingerprint(fp)
	ci, used, err := s.m.PendingCert(name)
	if err != nil {
		return err
	}
	if ci == nil || ci.Problem != engine.CertUntrusted || ci.SHA256 != fp {
		return i18n.Errorf("api.certNotPresented", name)
	}
	return s.update(func(c *config.Config) error {
		if c.API.LockProfiles {
			return config.ErrProfilesLocked
		}
		for i := range c.Profiles {
			p := &c.Profiles[i]
			if p.Name != name {
				continue
			}
			// The certificate came from this server, through this proxy
			if p.Server != used.Server || p.Proxy != used.Proxy || p.CertSHA256 != used.CertSHA256 || p.Insecure != used.Insecure {
				return i18n.Errorf("api.profileChanged", name)
			}
			if p.HasPassword() && password == "" {
				return &config.ReentryError{Cert: true}
			}
			if password != "" && !p.AskPassword { // never saved for those
				p.Password = password
			}
			p.CertSHA256, p.Insecure = fp, false
			return nil
		}
		return fmt.Errorf("%w: %s", engine.ErrNoProfile, name)
	})
}

func (s *configStore) DeleteProfile(name string) error {
	return s.update(func(c *config.Config) error {
		if c.API.LockProfiles {
			return config.ErrProfilesLocked
		}
		for i := range c.Profiles {
			if c.Profiles[i].Name == name {
				c.Profiles = append(c.Profiles[:i], c.Profiles[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("%w: %s", engine.ErrNoProfile, name)
	})
}

// MoveProfile moves name to position index (clamped to the list). Only the order changes, so the
// engine keeps every runner and nothing reconnects. Allowed with lock_profiles: the order changes
// nothing a profile does.
func (s *configStore) MoveProfile(name string, index int) error {
	return s.update(func(c *config.Config) error {
		from := -1
		for i := range c.Profiles {
			if c.Profiles[i].Name == name {
				from = i
			}
		}
		if from < 0 {
			return fmt.Errorf("%w: %s", engine.ErrNoProfile, name)
		}
		p := c.Profiles[from]
		rest := append(c.Profiles[:from:from], c.Profiles[from+1:]...)
		index = max(0, min(index, len(rest)))
		c.Profiles = append(rest[:index:index], append([]config.Profile{p}, rest[index:]...)...)
		return nil
	})
}

// defaultAPIGroup は root デーモンのソケットを操作できるグループの既定値。
func defaultAPIGroup() string {
	if os.Geteuid() != 0 {
		return ""
	}
	candidates := []string{"resecon", "secon", "sudo", "wheel"} // secon: group made for the original project
	if runtime.GOOS == "darwin" {
		candidates = []string{"admin"}
	}
	for _, g := range candidates {
		if _, err := user.LookupGroup(g); err == nil {
			return g
		}
	}
	return ""
}
