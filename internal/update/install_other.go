//go:build !darwin

package update

import "errors"

// CanInstall is false outside macOS: the GUI only links to the release page (Linux users run the
// CLI from the release archive and build the GUI from source).
const CanInstall = false

var errNoInstall = errors.New("update: installing updates is only supported on macOS")

func CurrentApp() string                                         { return "" }
func VerifyApp(app, version string) error                        { return errNoInstall }
func Install(zipPath, sum, version, target, prompt string) error { return errNoInstall }
func Relaunch(app string) error                                  { return errNoInstall }
