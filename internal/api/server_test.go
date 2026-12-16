package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

func TestSetSocketGroupRefusesALink(t *testing.T) {
	dir, err := os.MkdirTemp("", "rsc") // short: socket paths are limited to about 100 bytes
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := SetSocketGroup(sock, "nonexistent-group-resecon"); os.Geteuid() == 0 && err == nil {
		t.Error("unknown group accepted")
	}
	if err := SetSocketGroup(sock, ""); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(sock); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	file := filepath.Join(dir, "file")
	os.WriteFile(file, nil, 0o644)
	link := filepath.Join(dir, "link")
	os.Symlink(file, link)
	for _, p := range []string{link, file} {
		if err := SetSocketGroup(p, ""); err == nil {
			t.Errorf("%s: accepted, not a socket", p)
		}
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o644 {
		t.Errorf("the link was followed: %v", fi.Mode().Perm())
	}
}

// When a request changes the socket's group, the connections opened before (the app's event
// stream, say) are closed: their rights were checked against the old group.
func TestGroupChangeDropsConnections(t *testing.T) {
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
	var gen atomic.Uint64
	srv := &Server{Manager: m, Store: &fakeStore{}, SocketGroupGen: gen.Load}
	srv.Reload = func() error { gen.Add(1); return nil }
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	started, ended := make(chan struct{}), make(chan error, 1)
	var once sync.Once
	go func() {
		ended <- NewClient(sock).Events(context.Background(), func([]engine.Status) { once.Do(func() { close(started) }) })
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	if err := NewClient(sock).Reload(context.Background()); err != nil {
		t.Fatalf("reload: %v", err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the event stream survived the group change")
	}
}

func TestChmodNoFollowLeavesTheTargetAlone(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	chmodNoFollow(link, 0o666) // refused on Linux, changes the link itself on macOS
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o600 {
		t.Errorf("the link was followed: target mode %v", fi.Mode().Perm())
	}
	if err := chmodNoFollow(target, 0o640); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want 0640", fi.Mode().Perm())
	}
}

func TestManagedAdministration(t *testing.T) {
	s := &Server{Managed: func() bool { return true }, Reload: func() error { t.Fatal("unprivileged reload"); return nil }}
	for _, h := range []http.HandlerFunc{s.reload, s.shutdown} {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(http.MethodPost, "/", nil))
		if w.Code != http.StatusForbidden {
			t.Errorf("missing peer credentials: %d", w.Code)
		}
	}
}

func TestUnixPeerOwner(t *testing.T) {
	dir, err := os.MkdirTemp("", "rsc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "sock")
	ln, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if peerIsRoot(conn) != (os.Geteuid() == 0) {
		t.Error("wrong peer identity")
	}
}

func TestRevokedRequestIsRejected(t *testing.T) {
	s := Server{SocketGroupGen: func() uint64 { return 2 }}
	r := httptest.NewRequest(http.MethodPost, "/v1/reload", nil)
	r = r.WithContext(context.WithValue(r.Context(), generationKey{}, uint64(1)))
	w := httptest.NewRecorder()
	s.guard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("old connection reached handler") })).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status %d", w.Code)
	}
}

func TestListenPreservesUnrelatedFile(t *testing.T) {
	dir, err := os.MkdirTemp("", "rsc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "control")
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if ln, err := Listen(path, ""); err == nil {
		ln.Close()
		t.Fatal("replaced a regular file")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "existing" {
		t.Fatal("lost file")
	}
}

func TestRootOnlyRejectsUnidentifiedPeer(t *testing.T) {
	s := Server{RootOnly: func() bool { return true }}
	w := httptest.NewRecorder()
	s.guard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("allowed unidentified peer") })).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/status", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status %d", w.Code)
	}
}
