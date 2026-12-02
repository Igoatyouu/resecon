package api

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
)

type fakeStore struct {
	trusted []string
	err     error
}

func (f *fakeStore) Profiles() []config.Profile              { return nil }
func (f *fakeStore) PutProfile(string, config.Profile) error { return f.err }
func (f *fakeStore) DeleteProfile(string) error              { return f.err }
func (f *fakeStore) MoveProfile(string, int) error           { return f.err }
func (f *fakeStore) TrustCert(name, fingerprint, password string) error {
	f.trusted = append(f.trusted, name, fingerprint, password)
	return f.err
}

func serve(t *testing.T, st Store) *Client {
	t.Helper()
	// A short directory: Unix socket paths are limited to about 100 bytes
	dir, err := os.MkdirTemp("", "rsc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	m := engine.NewManager()
	t.Cleanup(m.Close)
	srv := &Server{Manager: m, Store: st}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return NewClient(sock)
}

func TestTrustCertRequest(t *testing.T) {
	st := &fakeStore{}
	c := serve(t, st)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.TrustCert(ctx, "my vpn/1", "AB:CD", "pw"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"my vpn/1", "AB:CD", "pw"}; strings.Join(st.trusted, "|") != strings.Join(want, "|") {
		t.Errorf("store got %q, want %q", st.trusted, want)
	}
	st.err = errors.New("not the presented certificate")
	if err := c.TrustCert(ctx, "x", "00", ""); err == nil || !strings.Contains(err.Error(), "not the presented certificate") {
		t.Errorf("error not passed on: %v", err)
	}
}

// Close may run before Serve got going (a daemon stopped right after it started): Serve must then
// return at once, and neither may race on the server (go test -race).
func TestCloseBeforeServe(t *testing.T) {
	dir, err := os.MkdirTemp("", "rsc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Manager: engine.NewManager(), Store: &fakeStore{}}
	srv.Close()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve after Close = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept serving after Close")
	}
}
