package api

import (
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

type Server struct {
	manager           *vm.Manager
	token, gatewayKey string
	mu                sync.Mutex
	sessions          map[string]time.Time
}

func New(manager *vm.Manager, web fs.FS, token, gatewayKey string) (http.Handler, error) {
	if (token == "" && gatewayKey == "") || (token != "" && len(token) < 16) || (gatewayKey != "" && len(gatewayKey) < 32) {
		return nil, errors.New("configure TINYBOX_TOKEN (at least 16 characters) or an independent trusted gateway key")
	}
	s := &Server{manager: manager, token: token, gatewayKey: gatewayKey, sessions: make(map[string]time.Time)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /api/v1/login", s.login)
	mux.HandleFunc("POST /api/v1/logout", s.logout)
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
	case vm.ErrInvalid:
		fail(w, 400, err.Error())
	case vm.ErrExists, vm.ErrRunning, vm.ErrCapacity:
		fail(w, 409, err.Error())
	case vm.ErrMissing:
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
		s.mu.Lock()
		expires := s.sessions[sessionID(r)]
		s.mu.Unlock()
		if !s.bearer(r) && time.Now().After(expires) {
			fail(w, 401, "请使用访问密钥登录")
			return
		}
		next(w, r)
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
	delete(s.sessions, sessionID(r))
	for k, exp := range s.sessions {
		if time.Now().After(exp) {
			delete(s.sessions, k)
		}
	}
	if len(s.sessions) >= 128 {
		fail(w, 429, "登录会话过多，请稍后再试")
		return
	}
	id := rand.Text()
	s.sessions[id] = time.Now().Add(12 * time.Hour)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: id, Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: gateway || r.TLS != nil || strings.HasPrefix(r.Header.Get("Origin"), "https://"), MaxAge: 43200})
	w.WriteHeader(204)
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	delete(s.sessions, sessionID(r))
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/api/v1", HttpOnly: true, MaxAge: -1})
	w.WriteHeader(204)
}
func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	boxes, err := s.manager.List(r.Context())
	if err != nil {
		report(w, err)
		return
	}
	reply(w, 200, map[string]any{"instances": boxes, "budget_mib": s.manager.Budget(), "exchange": s.manager.Exchange(), "lazycat": s.gatewayKey != ""})
}
func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var spec vm.Spec
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&spec) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "实例参数无效")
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
