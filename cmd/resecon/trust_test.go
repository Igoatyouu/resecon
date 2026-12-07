package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Igoatyouu/resecon/internal/api"
	"github.com/Igoatyouu/resecon/internal/config"
)

// withStdin makes os.Stdin read input until the test ends.
func withStdin(t *testing.T, input string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString(input)
	w.Close()
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close() })
}

// The first connection to a server with a self-signed certificate stops and says how to trust
// it; 'resecon trust' with the right fingerprint and the profile's password pins it.
func TestTrustCommandPinsTheCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r) // not a VPN server: after the certificate, the connection fails later on
	}))
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	fp := hex.EncodeToString(sum[:])

	dir, err := os.MkdirTemp("", "rsc") // short: Unix socket paths are limited to about 100 bytes
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	cfgPath, sock := filepath.Join(dir, "config.toml"), filepath.Join(dir, "s")
	file := "[[profile]]\nname = \"office\"\nserver = \"" + srv.Listener.Addr().String() + "\"\nhub = \"VPN\"\nuser = \"u\"\npassword = \"secret\"\nmode = \"socks\"\n\n[profile.socks]\nlisten = \"127.0.0.1:0\"\n"
	if err := os.WriteFile(cfgPath, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RESECON_SOCKET", sock)
	done := make(chan error, 1)
	go func() { done <- runDaemon([]string{"-config", cfgPath, "-socket", sock}) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		api.NewClient(sock).Shutdown(ctx)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("daemon did not stop")
		}
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not start")
		}
	}

	err = runConnect([]string{"office"})
	if err == nil || !strings.Contains(err.Error(), "resecon trust office") {
		t.Fatalf("connect = %v, want a hint to run 'resecon trust office'", err)
	}
	if err := runTrust([]string{"office", strings.Repeat("00", 32)}); err == nil {
		t.Fatal("trusted a fingerprint the server did not present")
	}
	// The profile has a saved password: trusting asks for it (read from standard input here)
	withStdin(t, "")
	if err := runTrust([]string{"office", fp}); err == nil {
		t.Fatal("trusted without the password")
	}
	withStdin(t, "secret\n")
	err = runTrust([]string{"office", strings.ToUpper(fp)})
	if err == nil || strings.Contains(err.Error(), "certificate") {
		// It connects right after trusting; the test server is not a VPN server, so that fails
		t.Fatalf("trust = %v, want a later (non-certificate) connection error", err)
	}
	c, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if p := c.Profiles[0]; p.CertSHA256 != fp || p.PasswordHash != hashOf("u", "secret") {
		t.Errorf("profile after trust: %+v", p)
	}
}
