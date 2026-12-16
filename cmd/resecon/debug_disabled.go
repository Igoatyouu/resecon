//go:build !resecon_debug

package main

import "errors"

func runDebug([]string) error {
	return errors.New("diagnostics are disabled in this build")
}
