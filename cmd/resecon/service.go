package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/service"
)

func runService(args []string) error {
	if len(args) < 1 || (args[0] != "install" && args[0] != "uninstall") {
		return errors.New("usage: resecon service install|uninstall [--user] [-config path]")
	}
	fs := flag.NewFlagSet("service "+args[0], flag.ExitOnError)
	user := fs.Bool("user", false, "register for the current user (SOCKS mode only, no root)")
	cfgPath := fs.String("config", config.DefaultPath(), "config file passed to the daemon")
	fs.Parse(args[1:])

	exe, err := service.Executable()
	if err != nil {
		return err
	}
	cfg, err := filepath.Abs(*cfgPath)
	if err != nil {
		return err
	}
	o := service.Options{User: *user, Executable: exe, Config: cfg}

	if args[0] == "uninstall" {
		path, err := service.Uninstall(o)
		if err != nil {
			return err
		}
		fmt.Println(i18n.T("cli.removed", path))
		if !*user {
			if err := service.RemoveBinary(); err != nil {
				return err
			}
			fmt.Println(i18n.T("cli.removed", service.SystemBinary))
		}
		return nil
	}

	// The system daemon runs as root: run a root-owned copy, never a file the user can replace
	if !*user {
		if os.Geteuid() != 0 {
			return errors.New("system service requires root (use sudo, or --user for a SOCKS-only user service)")
		}
		if o.Executable, err = service.InstallBinary(exe); err != nil {
			return fmt.Errorf("copy the daemon binary: %w", err)
		}
		fmt.Println(i18n.T("cli.installed", o.Executable))
	}

	// Take over from secon (the project resecon was forked from): stop its daemon and reuse its profiles
	if path, err := service.RemoveLegacy(*user); err != nil {
		return fmt.Errorf("remove the secon service: %w", err)
	} else if path != "" {
		fmt.Println(i18n.T("cli.removed", path))
	}
	if _, err := os.Stat(cfg); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			return err
		}
		legacy := config.LegacyPath()
		if b, err := os.ReadFile(legacy); err == nil && cfg == config.DefaultPath() {
			if err := os.WriteFile(cfg, b, 0o600); err != nil {
				return err
			}
			fmt.Println(i18n.T("cli.migratedConfig", legacy, cfg))
		} else {
			if err := os.WriteFile(cfg, []byte(i18n.T("cli.sampleConfig")), 0o600); err != nil {
				return err
			}
			fmt.Println(i18n.T("cli.createdConfig", cfg))
		}
	}
	path, err := service.Install(o)
	if err != nil {
		return err
	}
	fmt.Println(i18n.T("cli.installed", path))
	return nil
}
