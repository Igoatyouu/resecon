package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"
	"path/filepath"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/service"
)

func runService(args []string) error {
	if len(args) < 1 || (args[0] != "install" && args[0] != "uninstall") {
		return errors.New("usage: resecon service install|uninstall [--user | --managed] [-config path]")
	}
	fs := flag.NewFlagSet("service "+args[0], flag.ExitOnError)
	managed := fs.Bool("managed", false, "install only with an existing managed configuration")
	user := fs.Bool("user", false, "register for the current user (SOCKS mode only, no root)")
	cfgPath := fs.String("config", config.DefaultPath(), "config file passed to the daemon")
	fs.Parse(args[1:])
	if fs.NArg() != 0 || *managed && (*user || args[0] != "install") {
		return errors.New("usage: resecon service install [--user | --managed] [-config path] or service uninstall [--user]")
	}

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

	if !*user && os.Geteuid() != 0 {
		return errors.New("system service requires root (use sudo, or --user for a SOCKS-only user service)")
	}
	if !*user {
		// The root daemon reads and rewrites this file: a user who could change it, or the folder
		// it is in, could steer the daemon or have it overwrite another file as root
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			return err
		}
		if err := service.CheckRootOnly(cfg); err != nil {
			return fmt.Errorf("config file %s: %w", cfg, err)
		}
	}
	if _, err := os.Stat(cfg); !*managed && errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			return err
		}
		legacy := config.LegacyPath()
		// As root, a file a user could have written must not become the root daemon's config
		legacyOK := *user || service.CheckRootOnly(legacy) == nil
		if _, err := os.Stat(legacy); err == nil && cfg == config.DefaultPath() && !legacyOK {
			fmt.Fprintf(os.Stderr, "warning: %s is not owned by root alone: not copied\n", legacy)
		}
		if b, err := os.ReadFile(legacy); err == nil && cfg == config.DefaultPath() && legacyOK {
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
	// Validate access controls before replacing a binary or stopping a service.
	a, err := servicePolicy(cfg, *user, *managed)
	if err != nil {
		return fmt.Errorf("config file %s: %w", cfg, err)
	}

	o.Group, o.Managed = a.Group, a.Managed
	// The system daemon runs as root: run a root-owned copy, never a file the user can replace
	if !*user {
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
	path, err := service.Install(o)
	if err != nil {
		return err
	}
	fmt.Println(i18n.T("cli.installed", path))
	return nil
}

func servicePolicy(path string, userService, requireManaged bool) (*config.API, error) {
	c, err := loadConfig(path)
	if err != nil {
		return nil, err
	}
	if requireManaged && !c.API.Managed {
		return nil, errors.New("expected api.managed = true")
	}
	if userService {
		if c.API.Managed {
			return nil, errors.New("managed mode requires the system daemon")
		}
		return &config.API{}, nil
	}
	if group := c.API.Group; group != "" {
		if _, err := user.LookupGroup(group); err != nil {
			return nil, fmt.Errorf("api group: %w", err)
		}
	}
	return &c.API, nil
}
