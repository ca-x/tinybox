package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ca-x/tinybox/internal/vm"
)

type loginSession struct {
	ctx    context.Context
	revoke context.CancelFunc
}

type Server struct {
	manager           *vm.Manager
	token, gatewayKey string
	mu                sync.Mutex
	sessions          map[string]loginSession
}

func New(manager *vm.Manager, web fs.FS, token, gatewayKey string) (http.Handler, error) {
	if (token == "" && gatewayKey == "") || (token != "" && len(token) < 16) || (gatewayKey != "" && len(gatewayKey) < 32) {
		return nil, errors.New("configure TINYBOX_TOKEN (at least 16 characters) or an independent trusted gateway key")
	}
	s := &Server{manager: manager, token: token, gatewayKey: gatewayKey, sessions: make(map[string]loginSession)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /api/v1/login", s.login)
	mux.HandleFunc("POST /api/v1/logout", s.logout)
	mux.HandleFunc("PUT /api/v1/settings", s.protect(s.settings))
	mux.HandleFunc("POST /api/v1/images/{name}/pull", s.protect(s.pullImage))
	mux.HandleFunc("GET /api/v1/pulls/{id}", s.protect(s.pullStatus))
	mux.HandleFunc("DELETE /api/v1/pulls/{id}", s.protect(s.cancelPull))
	mux.HandleFunc("POST /api/v1/images/{name}", s.protect(s.importImage))
	mux.HandleFunc("DELETE /api/v1/images/{name}", s.protect(s.removeImage))
	mux.HandleFunc("PUT /api/v1/instances/{id}", s.protect(s.create))
	mux.HandleFunc("GET /api/v1/instances", s.protect(s.list))
	mux.HandleFunc("POST /api/v1/instances", s.protect(s.create))
	mux.HandleFunc("POST /api/v1/instances/{id}/{action}", s.protect(s.change))
	mux.HandleFunc("DELETE /api/v1/instances/{id}", s.protect(s.change))
	mux.HandleFunc("POST /api/v1/instances/{id}/exec", s.protect(s.exec))
	mux.HandleFunc("GET /api/v1/instances/{id}/terminal", s.protect(s.terminal))
	mux.Handle("GET /", http.FileServerFS(web))
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		mux.ServeHTTP(w, r)
	})), nil
}

func reply(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(data)
}

func fail(w http.ResponseWriter, code int, message string) {
	reply(w, code, map[string]string{"error": message})
}

func report(w http.ResponseWriter, err error) {
	switch err {
	case vm.ErrInvalid, vm.ErrUsername, vm.ErrCredential, vm.ErrAccount, vm.ErrMirror, vm.ErrReference, vm.ErrBudget, vm.ErrImageName, vm.ErrImageArchive, vm.ErrImagePlatform, vm.ErrShell:
		fail(w, 400, err.Error())
	case vm.ErrExists, vm.ErrRunning, vm.ErrCapacity, vm.ErrImageMissing, vm.ErrImageBusy, vm.ErrImageDuplicate, vm.ErrImageUsed, vm.ErrStale:
		fail(w, 409, err.Error())
	case vm.ErrMissing, vm.ErrPullMissing:
		fail(w, 404, err.Error())
	default:
		slog.Error("operation failed", "error", err)
		fail(w, 500, "操作失败，请查看服务端日志")
	}
}

func matches(key, provided string) bool {
	return key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(provided)) == 1
}

func (s *Server) bearer(r *http.Request) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && matches(s.token, token)
}

const cookieName = "tinybox-session"

func sessionID(r *http.Request) string {
	if c, e := r.Cookie(cookieName); e == nil {
		return c.Value
	}
	return ""
}

func (s *Server) protect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.bearer(r) {
			next(w, r)
			return
		}
		s.mu.Lock()
		session, ok := s.sessions[sessionID(r)]
		s.mu.Unlock()
		if !ok || session.ctx.Err() != nil {
			if s.gatewayKey != "" {
				w.Header().Set("X-TinyBox-Login", "gateway")
			}
			fail(w, 401, "请使用访问密钥登录")
			return
		}
		// A hijacked WebSocket can outlive the HTTP request that logged in.
		// A logout or session rotation must also disconnect existing tabs.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stop := context.AfterFunc(session.ctx, cancel)
		defer stop()
		next(w, r.WithContext(ctx))
	}
}

// Caller holds s.mu.
func (s *Server) revoke(id string) {
	if session, ok := s.sessions[id]; ok {
		session.revoke()
		delete(s.sessions, id)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	// Only the authenticated LPK request hook knows this key. Never trust an
	// identity header, forwarded proto, or a browser-provided user name alone.
	gateway := matches(s.gatewayKey, r.Header.Get("X-TinyBox-Gateway"))
	if !gateway && !s.bearer(r) {
		fail(w, 401, "访问密钥不正确")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revoke(sessionID(r))
	for k, session := range s.sessions {
		if session.ctx.Err() != nil {
			s.revoke(k)
		}
	}
	if len(s.sessions) >= 128 {
		fail(w, 429, "登录会话过多，请稍后再试")
		return
	}
	id := rand.Text()
	ctx, revoke := context.WithTimeout(context.Background(), 12*time.Hour)
	s.sessions[id] = loginSession{ctx, revoke}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: id, Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: gateway || r.TLS != nil || strings.HasPrefix(r.Header.Get("Origin"), "https://"), MaxAge: 43200})
	w.WriteHeader(204)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.revoke(sessionID(r))
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/api/v1", HttpOnly: true, MaxAge: -1})
	w.WriteHeader(204)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	fleet, err := s.manager.Fleet(r.Context())
	if err != nil {
		report(w, err)
		return
	}
	fleet.Lazycat = s.gatewayKey != ""
	reply(w, 200, fleet)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "配置参数无效")
		return false
	}
	return true
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	var p vm.Preferences
	if !decode(w, r, &p) {
		return
	}
	if err := s.manager.SavePreferences(r.Context(), p); err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) importImage(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > vm.MaxArchive {
		fail(w, 413, vm.ErrImageArchive.Error())
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Minute))
	if err := s.manager.Import(r.Context(), r.PathValue("name"), r.URL.Query().Get("platform"), http.MaxBytesReader(w, r.Body, vm.MaxArchive)); err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) pullImage(w http.ResponseWriter, r *http.Request) {
	var req vm.PullRequest
	if !decode(w, r, &req) {
		return
	}
	status, err := s.manager.BeginPull(r.PathValue("name"), req)
	if err != nil {
		report(w, err)
		return
	}
	reply(w, 202, status)
}

func (s *Server) cancelPull(w http.ResponseWriter, r *http.Request) {
	if err := s.manager.CancelPull(r.PathValue("id")); err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) pullStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.manager.PullStatus(r.PathValue("id"))
	if err != nil {
		report(w, err)
		return
	}
	reply(w, 200, status)
}

func (s *Server) removeImage(w http.ResponseWriter, r *http.Request) {
	if err := s.manager.RemoveImage(r.Context(), r.PathValue("name")); err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var spec vm.InstanceInput
	if !decode(w, r, &spec) {
		return
	}
	if r.Method == http.MethodPut {
		status, err := s.manager.Edit(r.Context(), r.PathValue("id"), spec)
		if err != nil {
			report(w, err)
			return
		}
		reply(w, 200, status)
		return
	}
	status, err := s.manager.Create(r.Context(), spec)
	if err != nil {
		report(w, err)
		return
	}
	reply(w, 201, status)
}

func (s *Server) change(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if r.Method == http.MethodDelete {
		action = "delete"
	} else {
		switch action {
		case "start", "stop", "restart", "autostart", "manual":
		default:
			http.NotFound(w, r)
			return
		}
	}
	b, err := s.manager.Change(r.Context(), r.PathValue("id"), action)
	if err != nil {
		report(w, err)
		return
	}
	reply(w, 200, b)
}

func (s *Server) terminal(w http.ResponseWriter, r *http.Request) {
	pool := s.manager.Terminal(r.PathValue("id"))
	if pool == nil {
		fail(w, 409, "实例未运行")
		return
	}
	pool.ServeHTTP(w, r)
}

func (s *Server) exec(w http.ResponseWriter, r *http.Request) {
	var argv []string
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	if d.Decode(&argv) != nil || d.Decode(new(any)) != io.EOF || len(argv) == 0 || argv[0] == "" {
		fail(w, 400, "需要命令和参数数组")
		return
	}
	res, err := s.manager.Exec(r.Context(), r.PathValue("id"), argv)
	if err != nil {
		report(w, err)
		return
	}
	code := res.ExitCode
	if res.Signal != 0 {
		code = 128 + int(res.Signal)
	}
	reply(w, 200, map[string]any{"stdout": []byte(res.Stdout), "stderr": []byte(res.Stderr), "exit_code": code})
}
