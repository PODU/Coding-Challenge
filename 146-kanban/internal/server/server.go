// Package server serves the JSON API and the embedded browser app.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"kanban/internal/store"
)

//go:embed static
var staticFS embed.FS

const cookieName = "kanban_session"

// Options tune a Server. The zero value is fine for local use.
type Options struct {
	// SecureCookies marks the session cookie Secure even when the request
	// arrived over plain HTTP, e.g. from a TLS-terminating reverse proxy.
	SecureCookies bool
	// AuthAttempts caps sign-in and sign-up requests per IP per minute.
	// Zero means 10.
	AuthAttempts int
}

// Server handles HTTP requests for one store.
type Server struct {
	store   *store.Store
	opts    Options
	mux     *http.ServeMux
	authLim *limiter
}

// New builds the handler tree.
func New(st *store.Store, opts Options) *Server {
	if opts.AuthAttempts <= 0 {
		opts.AuthAttempts = 10
	}
	s := &Server{
		store:   st,
		opts:    opts,
		mux:     http.NewServeMux(),
		authLim: newLimiter(opts.AuthAttempts, time.Minute),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; img-src 'self' data:; frame-ancestors 'none'")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	static, _ := fs.Sub(staticFS, "static")
	files := http.FileServerFS(static)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Serve files only; FileServer would otherwise list directories.
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})))

	s.mux.HandleFunc("GET /login", s.loginPage)
	s.mux.HandleFunc("GET /{$}", s.appPage)
	s.mux.HandleFunc("GET /boards/{id}", s.appPage)

	s.mux.HandleFunc("POST /api/signup", s.authLim.limited(s.signUp))
	s.mux.HandleFunc("POST /api/signin", s.authLim.limited(s.signIn))
	s.mux.HandleFunc("POST /api/signout", s.signOut)
	s.mux.HandleFunc("GET /api/me", s.auth(s.me))

	s.mux.HandleFunc("GET /api/boards", s.auth(s.listBoards))
	s.mux.HandleFunc("POST /api/boards", s.auth(s.createBoard))
	s.mux.HandleFunc("GET /api/boards/{id}", s.auth(s.getBoard))
	s.mux.HandleFunc("PATCH /api/boards/{id}", s.auth(s.renameBoard))
	s.mux.HandleFunc("DELETE /api/boards/{id}", s.auth(s.deleteBoard))
	s.mux.HandleFunc("POST /api/boards/{id}/members", s.auth(s.addMember))
	s.mux.HandleFunc("DELETE /api/boards/{id}/members/{userID}", s.auth(s.removeMember))

	s.mux.HandleFunc("POST /api/boards/{id}/columns", s.auth(s.addColumn))
	s.mux.HandleFunc("PATCH /api/columns/{id}", s.auth(s.updateColumn))
	s.mux.HandleFunc("DELETE /api/columns/{id}", s.auth(s.deleteColumn))

	s.mux.HandleFunc("POST /api/boards/{id}/labels", s.auth(s.createLabel))
	s.mux.HandleFunc("PATCH /api/labels/{id}", s.auth(s.updateLabel))
	s.mux.HandleFunc("DELETE /api/labels/{id}", s.auth(s.deleteLabel))

	s.mux.HandleFunc("POST /api/columns/{id}/cards", s.auth(s.createCard))
	s.mux.HandleFunc("PATCH /api/cards/{id}", s.auth(s.updateCard))
	s.mux.HandleFunc("POST /api/cards/{id}/move", s.auth(s.moveCard))
	s.mux.HandleFunc("DELETE /api/cards/{id}", s.auth(s.deleteCard))

	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
}

type userKey struct{}

func currentUser(r *http.Request) store.User {
	return r.Context().Value(userKey{}).(store.User)
}

func (s *Server) sessionUser(r *http.Request) (store.User, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return store.User{}, store.ErrUnauthenticated
	}
	return s.store.SessionUser(r.Context(), c.Value)
}

// auth requires a session, and a JSON body for writes. A cross-site page can't
// send application/json without a CORS preflight, so that doubles as CSRF
// protection.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.sessionUser(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		if !requireJSON(w, r) {
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	}
}

func requireJSON(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodDelete {
		return true
	}
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send a JSON body with Content-Type: application/json")
		return false
	}
	return true
}

func (s *Server) secure(r *http.Request) bool { return s.opts.SecureCookies || r.TLS != nil }

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User) {
	token, expires, err := s.store.CreateSession(r.Context(), u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.secure(r),
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) appPage(w http.ResponseWriter, r *http.Request) {
	if _, err := s.sessionUser(r); err != nil {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	servePage(w, "static/index.html")
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if _, err := s.sessionUser(r); err == nil {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
	}
	servePage(w, "static/login.html")
}

// safeNext keeps post-sign-in redirects on this site.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	return next
}

func servePage(w http.ResponseWriter, name string) {
	b, err := staticFS.ReadFile(name)
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

type errorBody struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorBody{Error: msg})
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("internal error: %v", err)
	writeError(w, http.StatusInternalServerError, "something went wrong")
}

// fail maps a store error to an HTTP response.
func fail(w http.ResponseWriter, err error) {
	var v *store.ValidationError
	var c *store.ConflictError
	switch {
	case errors.As(err, &v):
		writeError(w, http.StatusBadRequest, v.Msg)
	case errors.As(err, &c):
		writeError(w, http.StatusConflict, c.Msg)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrForbidden):
		writeError(w, http.StatusForbidden, store.ErrForbidden.Error())
	case errors.Is(err, store.ErrUnauthenticated):
		writeError(w, http.StatusUnauthorized, err.Error())
	default:
		serverError(w, err)
	}
}

const maxBody = 64 << 10

// decode writes the 400 itself on failure.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

// pathID parses a numeric path segment. Malformed ids look like missing ones.
func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

// PurgeSessionsEvery removes expired sessions periodically until ctx ends.
func (s *Server) PurgeSessionsEvery(ctx context.Context, d time.Duration) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		if err := s.store.PurgeExpiredSessions(ctx); err != nil && ctx.Err() == nil {
			log.Printf("purge sessions: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
