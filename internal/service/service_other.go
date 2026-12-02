//go:build !linux && !darwin

package service

import "errors"

var errUnsupported = errors.New("service management is not supported on this platform")

func Install(o Options) (string, error)   { return "", errUnsupported }
func Uninstall(o Options) (string, error) { return "", errUnsupported }
func Installed(user bool) bool            { return false }
func Start(user bool) error               { return errUnsupported }
func Managed() bool                       { return false }
func StopSelf(user bool) error            { return errUnsupported }
func StartSystem(prompt string) error     { return errUnsupported }
func OnDemand() bool                      { return false }

const SystemBinary = ""

func InstallBinary(src string) (string, error) { return "", errUnsupported }
func RemoveBinary() error                      { return errUnsupported }
func CheckRootOnly(path string) error          { return errUnsupported }

func RemoveLegacy(user bool) (string, error) { return "", nil }
