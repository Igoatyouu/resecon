package main

import (
	"os"
	"path/filepath"
)

// autostartFlag は自動起動時に付ける引数 (このときはウィンドウを出さずトレイに常駐するだけ)。
const autostartFlag = "-autostart"

// guiExecutable は自動起動に登録する resecon-gui の実体のパス。
func guiExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// migrateAutostart replaces the login item left by secon, the project resecon was forked from,
// with resecon's own, so the old app does not start at login any more.
func migrateAutostart() {
	old := legacyAutostartPath()
	if old == "" {
		return
	}
	if _, err := os.Stat(old); err != nil {
		return
	}
	if err := setAutostart(true); err == nil {
		os.Remove(old)
	}
}
