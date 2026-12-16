//go:build resecon_debug

package main

import (
	"flag"
	"strings"
	"testing"
)

func TestDebugFlags(t *testing.T) {
	fs := flag.NewFlagSet("debug", flag.ContinueOnError)
	cf := addConnFlags(fs)
	*cf.server = "vpn.example.com"
	*cf.user = "alice"
	*cf.radius = true
	if _, err := cf.options(); err == nil {
		t.Error("RADIUS without pin")
	}
	*cf.pin = strings.Repeat("12", 32)
	if o, err := cf.options(); err != nil || !o.RequirePin || o.PinSHA256 != *cf.pin {
		t.Error("RADIUS pin missing")
	}
	*cf.proxy = "http://bob:secret@proxy:80"
	if _, err := cf.options(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Error("proxy password accepted or disclosed")
	}
	if !debugListenAllowed("127.0.0.1:1080") || debugListenAllowed("0.0.0.0:1080") || debugListenAllowed("[::1]:22") {
		t.Error("diagnostic listener policy")
	}
	if fs.Lookup("pass") != nil || fs.Lookup("insecure") != nil || fs.Lookup("cert-sha256") == nil {
		t.Fatal("unsafe diagnostic flags")
	}
}
