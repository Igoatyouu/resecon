//go:build !linux && !darwin

package api

func rootUID(int) bool { return false }
