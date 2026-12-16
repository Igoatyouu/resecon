package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
)

// Store はプロファイル設定の読み書き (設定ファイルへの保存とデーモンへの反映を行う)。
type Store interface {
	Profiles() []config.Profile
	PutProfile(oldName string, p config.Profile) error // oldName が空なら追加
	DeleteProfile(name string) error
	MoveProfile(name string, index int) error // index: new position (0 = first)
	// TrustCert pins the certificate the last connection attempt refused, if its SHA-256 is
	// fingerprint. A profile with a saved password needs it (password).
	TrustCert(name, fingerprint, password string) error
}

// Server は制御 API サーバ。
type Server struct {
	Manager  *engine.Manager
	Store    Store
	Reload   func() error // 設定ファイルの再読み込み
	Shutdown func()       // デーモンを止める (応答を返した後に呼ぶ)
	// SocketGroupGen, if set, changes each time the group allowed to use the socket changes (see
	// DropConnections).
	SocketGroupGen func() uint64
	Managed        func() bool  // only root may reload or shut down a managed system daemon
	RootOnly       func() bool  // socket permissions could not be updated
	policy         sync.RWMutex // serialize a reload with control requests, including SIGHUP

	mu     sync.Mutex // guards srv, closed and conns: Close may run while Serve starts
	srv    *http.Server
	closed bool
	conns  map[net.Conn]struct{}
}

type connKey struct{}
type generationKey struct{}

func peerIsRoot(c net.Conn) bool {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return false
	}
	var root bool
	err = raw.Control(func(fd uintptr) { root = rootUID(int(fd)) })
	return err == nil && root
}

func rootRequest(r *http.Request) bool {
	c, _ := r.Context().Value(connKey{}).(net.Conn)
	return peerIsRoot(c)
}

func (s *Server) generation() uint64 {
	if s.SocketGroupGen == nil {
		return 0
	}
	return s.SocketGroupGen()
}

func (s *Server) authorized(r *http.Request) bool {
	generation, _ := r.Context().Value(generationKey{}).(uint64)
	return generation == s.generation() && (s.RootOnly == nil || !s.RootOnly() || rootRequest(r))
}

// A closed connection may already have a request waiting on the policy lock.
// Reject it before it can touch the new configuration.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/reload":
			s.policy.Lock()
			defer s.policy.Unlock()
		case (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/v1/events":
			// Streams stay open. Each snapshot checks the generation separately.
		default:
			s.policy.RLock()
			defer s.policy.RUnlock()
		}
		if !s.authorized(r) {
			writeJSON(w, http.StatusForbidden, errorBody{"socket access changed"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) ReloadFromSignal() error {
	s.policy.Lock()
	defer s.policy.Unlock()
	gen := s.generation()
	err := s.Reload()
	if s.generation() != gen {
		s.DropConnections(nil)
	}
	return err
}

// DropConnections closes the open connections but keep (nil: all of them), such as the event
// stream of the app. The rights of a connection are checked when it is opened: when the group of
// the socket changes, users no longer in it would otherwise keep their connections.
func (s *Server) DropConnections(keep net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		if c != keep {
			c.Close()
			delete(s.conns, c)
		}
	}
}

func (s *Server) trackConn(c net.Conn, st http.ConnState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch st {
	case http.StateNew:
		if s.conns == nil {
			s.conns = map[net.Conn]struct{}{}
		}
		s.conns[c] = struct{}{}
	case http.StateClosed, http.StateHijacked:
		delete(s.conns, c)
	}
}

// A reload can change socket permissions. Close the other connections
// immediately and the requesting connection after its response.
func (s *Server) changing(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.SocketGroupGen == nil {
			h(w, r)
			return
		}
		w.Header().Set("Connection", "close")
		gen := s.SocketGroupGen()
		h(w, r)
		if s.SocketGroupGen() != gen {
			c, _ := r.Context().Value(connKey{}).(net.Conn)
			s.DropConnections(c)
		}
	}
}

// Listen はソケットを作成する。group が空でなく root 実行なら、そのグループに操作を許可する。
func Listen(path, group string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// Only reclaim a stale Unix socket. A failed connection may also mean
	// permission denied, a busy daemon, or an unrelated file at this path.
	if fi, err := os.Lstat(path); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); !ok || fi.Mode().Type() != os.ModeSocket || int(st.Uid) != os.Geteuid() {
			return nil, fmt.Errorf("refusing to replace %s", path)
		}
		c, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			c.Close()
			return nil, fmt.Errorf("another daemon is listening on %s", path)
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := SetSocketGroup(path, group); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// SetSocketGroup lets group use the socket at path (mode 0660, owner root), or only its owner when
// group is "" or the process is not root (0600). The path must be the socket itself, not a link.
func SetSocketGroup(path, group string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode().Type() != os.ModeSocket {
		return fmt.Errorf("%s is not a socket", path)
	}
	if group == "" || os.Geteuid() != 0 {
		return chmodNoFollow(path, 0o600)
	}
	// Remove access before changing ownership. Failure leaves a private socket.
	if err := chmodNoFollow(path, 0o600); err != nil {
		return err
	}
	g, err := user.LookupGroup(group)
	if err != nil {
		return fmt.Errorf("api group: %w", err)
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return fmt.Errorf("api group %s: %w", group, err)
	}
	if err := os.Lchown(path, 0, gid); err != nil {
		return err
	}
	// Neither change follows a link left in place of the socket since Lstat
	return chmodNoFollow(path, 0o660)
}

// Serve は ln で API を提供する。
func (s *Server) Serve(ln net.Listener) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", s.status)
	mux.HandleFunc("POST /v1/profiles/{name}/connect", s.connect)
	mux.HandleFunc("POST /v1/profiles/{name}/disconnect", s.disconnect)
	mux.HandleFunc("POST /v1/reload", s.changing(s.reload))
	mux.HandleFunc("POST /v1/shutdown", s.shutdown)
	mux.HandleFunc("GET /v1/events", s.events)
	mux.HandleFunc("GET /v1/config/profiles", s.listProfiles)
	mux.HandleFunc("POST /v1/config/profiles", s.putProfile)
	mux.HandleFunc("PUT /v1/config/profiles/{name}", s.putProfile)
	mux.HandleFunc("DELETE /v1/config/profiles/{name}", s.deleteProfile)
	mux.HandleFunc("POST /v1/config/profiles/{name}/move", s.moveProfile)
	mux.HandleFunc("POST /v1/config/profiles/{name}/trust", s.trustCert)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		ln.Close()
		return nil
	}
	srv := &http.Server{
		Handler:           s.guard(mux),
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ConnState:         s.trackConn,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			ctx = context.WithValue(ctx, generationKey{}, s.generation())
			return context.WithValue(ctx, connKey{}, c)
		},
	}
	s.srv = srv
	s.mu.Unlock()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Close stops the server, including one whose Serve has not started yet.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	srv := s.srv
	s.mu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Close()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, engine.ErrNoProfile):
		code = http.StatusNotFound
	case errors.Is(err, config.ErrProfilesLocked):
		code = http.StatusForbidden
	case errors.Is(err, engine.ErrPasswordRequired):
		code = http.StatusUnauthorized
	}
	writeJSON(w, code, errorBody{err.Error()})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Manager.Status())
}

// connectRequest is the optional body of POST /v1/profiles/{name}/connect.
type connectRequest struct {
	Password string `json:"password,omitempty"` // for a profile that does not save it (ask_password)
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	var req connectRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, errorBody{err.Error()})
		return
	}
	if err := s.Manager.Connect(r.PathValue("name"), req.Password); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) disconnect(w http.ResponseWriter, r *http.Request) {
	if err := s.Manager.Disconnect(r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) reload(w http.ResponseWriter, r *http.Request) {
	if s.Managed != nil && s.Managed() && !rootRequest(r) {
		writeJSON(w, http.StatusForbidden, errorBody{"managed service: administrator required"})
		return
	}
	if err := s.Reload(); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) shutdown(w http.ResponseWriter, r *http.Request) {
	if s.Managed != nil && s.Managed() && !rootRequest(r) {
		writeJSON(w, http.StatusForbidden, errorBody{"managed service: administrator required"})
		return
	}
	if s.Shutdown == nil {
		writeJSON(w, http.StatusNotImplemented, errorBody{"shutdown is not supported"})
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
	go s.Shutdown()
}

func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Store.Profiles())
}

func (s *Server) putProfile(w http.ResponseWriter, r *http.Request) {
	var p config.Profile
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{err.Error()})
		return
	}
	if err := s.Store.PutProfile(r.PathValue("name"), p); err != nil {
		if errors.Is(err, config.ErrProfilesLocked) {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusBadRequest, errorBody{err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteProfile(r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// moveRequest is the body of POST /v1/config/profiles/{name}/move.
type moveRequest struct {
	Index int `json:"index"`
}

func (s *Server) moveProfile(w http.ResponseWriter, r *http.Request) {
	var req moveRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{err.Error()})
		return
	}
	if err := s.Store.MoveProfile(r.PathValue("name"), req.Index); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// trustRequest is the body of POST /v1/config/profiles/{name}/trust.
type trustRequest struct {
	SHA256   string `json:"cert_sha256"`
	Password string `json:"password,omitempty"` // required when the profile has a saved password
}

func (s *Server) trustCert(w http.ResponseWriter, r *http.Request) {
	var req trustRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{err.Error()})
		return
	}
	if err := s.Store.TrustCert(r.PathValue("name"), req.SHA256, req.Password); err != nil {
		if errors.Is(err, engine.ErrNoProfile) || errors.Is(err, config.ErrProfilesLocked) {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusConflict, errorBody{err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// events は状態が変わるたびに全プロファイルの状態を SSE で送る。
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	ctrl := http.NewResponseController(w)
	ch, unsub := s.Manager.Subscribe()
	defer unsub()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	send := func() error {
		s.policy.RLock()
		if !s.authorized(r) {
			s.policy.RUnlock()
			return errors.New("socket access changed")
		}
		b, _ := json.Marshal(s.Manager.Status())
		s.policy.RUnlock()
		// Streams can be idle indefinitely. Bound each write separately.
		if err := ctrl.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return err
		}
		return ctrl.Flush()
	}
	if send() != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			if send() != nil {
				return
			}
		}
	}
}
