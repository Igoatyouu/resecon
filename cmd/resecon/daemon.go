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
	"sync"
	"syscall"

	"github.com/Igoatyouu/resecon/internal/api"
	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/nic"
	"github.com/Igoatyouu/resecon/internal/service"
)

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	cfgPath := fs.String("config", config.DefaultPath(), "config file")
	socket := fs.String("socket", "", "control socket (default: api.socket from the config file, or "+api.DefaultSocket()+")")
	fs.Parse(args)

	// 設定ファイルに誤りがあっても起動する (起動失敗→再起動を繰り返さないように)。
	// その場合は接続設定なしで動き、修正後の 'resecon reload' で反映する
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Printf("config: %v (starting without profiles; fix it and run 'resecon reload')", err)
		cfg = &config.Config{}
	}
	if *socket == "" {
		*socket = cfg.API.Socket
	}
	if *socket == "" {
		*socket = api.DefaultSocket()
	}
	group := cfg.API.Group
	if group == "" {
		group = defaultAPIGroup()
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
		log.Printf("started on demand by launchd")
	} else {
		// 先にソケットを確保する。別のデーモンが動いていたら、接続を始める前にここで終わる
		if ln, err = api.Listen(*socket, group); err != nil {
			return err
		}
		defer os.Remove(*socket)
	}

	nic.CleanupStale(log.Printf) // 前回の異常終了で残った DNS 設定など
	m := engine.NewManager()
	defer m.Close()
	store := &configStore{path: *cfgPath, cfg: cfg, m: m}
	m.Apply(cfg)

	quit := make(chan struct{})
	var once sync.Once
	shutdown := func() { once.Do(func() { stopDaemon(quit, activated) }) }
	srv := &api.Server{Manager: m, Store: store, Reload: store.reload, Shutdown: shutdown}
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
			if err := srv.Reload(); err != nil {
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

// configStore は設定ファイルとデーモンの状態を同期させる。
type configStore struct {
	path string
	m    *engine.Manager

	mu  sync.Mutex
	cfg *config.Config
}

// reload は設定ファイルを読み直して反映する。保存 (update) と同じロックの中で行い、
// 読み込みと反映の間に保存が割り込んで古い設定に戻ることを防ぐ。
func (s *configStore) reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := config.Load(s.path)
	if err != nil {
		return err
	}
	s.cfg = c
	s.m.Apply(c)
	log.Printf("config reloaded")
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
	next, err := config.Load(s.path)
	if err != nil {
		return i18n.Errorf("cfg.fileError", err)
	}
	if err := f(next); err != nil {
		return err
	}
	if err := next.Validate(); err != nil {
		return err
	}
	if err := config.Save(s.path, next); err != nil {
		return err
	}
	s.cfg = next
	s.m.Apply(next)
	return nil
}

func (s *configStore) PutProfile(oldName string, p config.Profile) error {
	return s.update(func(c *config.Config) error {
		if oldName == "" {
			p.KeepPasswords(nil)
			c.Profiles = append(c.Profiles, p)
			return nil
		}
		for i := range c.Profiles {
			if c.Profiles[i].Name == oldName {
				p.KeepPasswords(&c.Profiles[i])
				c.Profiles[i] = p
				return nil
			}
		}
		return fmt.Errorf("%w: %s", engine.ErrNoProfile, oldName)
	})
}

func (s *configStore) DeleteProfile(name string) error {
	return s.update(func(c *config.Config) error {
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
// engine keeps every runner and nothing reconnects.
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
