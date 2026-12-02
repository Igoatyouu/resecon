package api

import (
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

	mu     sync.Mutex // guards srv and closed: Close may run while Serve starts
	srv    *http.Server
	closed bool
}

// Listen はソケットを作成する。group が空でなく root 実行なら、そのグループに操作を許可する。
func Listen(path, group string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// 前回の異常終了で残ったソケットを消す (使用中なら接続できるので消さない)
	if c, err := net.Dial("unix", path); err == nil {
		c.Close()
		return nil, fmt.Errorf("another daemon is listening on %s", path)
	}
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	mode := os.FileMode(0o600)
	if group != "" && os.Geteuid() == 0 {
		g, err := user.LookupGroup(group)
		if err != nil {
			ln.Close()
			return nil, fmt.Errorf("api group: %w", err)
		}
		gid, _ := strconv.Atoi(g.Gid)
		if err := os.Chown(path, 0, gid); err != nil {
			ln.Close()
			return nil, err
		}
		mode = 0o660
	}
	if err := os.Chmod(path, mode); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// Serve は ln で API を提供する。
func (s *Server) Serve(ln net.Listener) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", s.status)
	mux.HandleFunc("POST /v1/profiles/{name}/connect", s.connect)
	mux.HandleFunc("POST /v1/profiles/{name}/disconnect", s.disconnect)
	mux.HandleFunc("POST /v1/reload", s.reload)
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
	srv := &http.Server{Handler: mux}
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
	defer s.mu.Unlock()
	s.closed = true
	if s.srv == nil {
		return nil
	}
	return s.srv.Close()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	if errors.Is(err, engine.ErrNoProfile) {
		code = http.StatusNotFound
	}
	writeJSON(w, code, errorBody{err.Error()})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Manager.Status())
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	if err := s.Manager.Connect(r.PathValue("name")); err != nil {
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
	if err := s.Reload(); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) shutdown(w http.ResponseWriter, r *http.Request) {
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
		if errors.Is(err, engine.ErrNoProfile) {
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
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch, unsub := s.Manager.Subscribe()
	defer unsub()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	send := func() error {
		b, _ := json.Marshal(s.Manager.Status())
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return err
		}
		fl.Flush()
		return nil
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
