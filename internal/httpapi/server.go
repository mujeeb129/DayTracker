// Package httpapi wires the REST API and serves the embedded PWA.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/darkraken007/daytrack/internal/auth"
	"github.com/darkraken007/daytrack/internal/config"
	"github.com/darkraken007/daytrack/internal/model"
	"github.com/darkraken007/daytrack/internal/notify"
	"github.com/darkraken007/daytrack/internal/store"
)

// Server holds the API dependencies.
type Server struct {
	cfg      *config.Config
	store    *store.Store
	issuer   *auth.Issuer
	notifier *notify.Notifier
	log      *slog.Logger
	webFS    fs.FS
}

// New builds the server. webFS should contain the built PWA (index.html at root).
func New(cfg *config.Config, st *store.Store, issuer *auth.Issuer, n *notify.Notifier, webFS fs.FS, log *slog.Logger) *Server {
	return &Server{cfg: cfg, store: st, issuer: issuer, notifier: n, webFS: webFS, log: log}
}

// Handler returns the fully-wired HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// --- health, unauthenticated ---------------------------------------
	mux.HandleFunc("GET /healthz", s.handleHealth)

	// --- auth -----------------------------------------------------------
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.Handle("GET /api/v1/auth/me", s.authed(s.handleMe))
	mux.Handle("POST /api/v1/auth/password", s.authed(s.handleChangePassword))

	// --- days & entries --------------------------------------------------
	mux.Handle("GET /api/v1/days/{date}", s.authed(s.handleGetDay))
	mux.Handle("PATCH /api/v1/days/{date}", s.authed(s.handlePatchDay))
	mux.Handle("POST /api/v1/days/{date}/regenerate", s.authed(s.handleRegenerateDay))
	mux.Handle("GET /api/v1/days/{date}/range", s.authed(s.handleDayRange))

	mux.Handle("POST /api/v1/entries", s.authed(s.handleCreateEntry))
	mux.Handle("PATCH /api/v1/entries/{id}", s.authed(s.handlePatchEntry))
	mux.Handle("DELETE /api/v1/entries/{id}", s.authed(s.handleDeleteEntry))

	// --- categories -------------------------------------------------------
	mux.Handle("GET /api/v1/categories", s.authed(s.handleListCategories))
	mux.Handle("POST /api/v1/categories", s.authed(s.handleCreateCategory))
	mux.Handle("PATCH /api/v1/categories/{id}", s.authed(s.handleUpdateCategory))
	mux.Handle("DELETE /api/v1/categories/{id}", s.authed(s.handleDeleteCategory))

	// --- templates --------------------------------------------------------
	mux.Handle("GET /api/v1/templates", s.authed(s.handleListTemplates))
	mux.Handle("POST /api/v1/templates", s.authed(s.handleCreateTemplate))
	mux.Handle("PATCH /api/v1/templates/{id}", s.authed(s.handleUpdateTemplate))
	mux.Handle("DELETE /api/v1/templates/{id}", s.authed(s.handleDeleteTemplate))
	mux.Handle("POST /api/v1/templates/{id}/activate", s.authed(s.handleActivateTemplate))
	mux.Handle("POST /api/v1/templates/{id}/duplicate", s.authed(s.handleDuplicateTemplate))
	mux.Handle("POST /api/v1/templates/{id}/blocks", s.authed(s.handleCreateBlock))
	mux.Handle("PATCH /api/v1/blocks/{id}", s.authed(s.handleUpdateBlock))
	mux.Handle("DELETE /api/v1/blocks/{id}", s.authed(s.handleDeleteBlock))

	// --- analytics & data --------------------------------------------------
	mux.Handle("GET /api/v1/analytics", s.authed(s.handleAnalytics))
	mux.Handle("GET /api/v1/analytics/heatmap", s.authed(s.handleHeatmap))
	mux.Handle("GET /api/v1/export.json", s.authed(s.handleExportJSON))
	mux.Handle("GET /api/v1/export.csv", s.authed(s.handleExportCSV))
	mux.Handle("GET /api/v1/notifications", s.authed(s.handleListNotifications))
	mux.Handle("POST /api/v1/notifications/test", s.authed(s.handleTestNotification))

	// --- PWA ----------------------------------------------------------------
	mux.Handle("GET /", s.staticHandler())

	return s.withRecovery(s.withLogging(s.withSecurityHeaders(mux)))
}

// ------------------------------------------------------------ middleware

type ctxKey string

const userKey ctxKey = "daytrack.user"

type sessionUser struct {
	ID       int64
	Username string
}

func userFrom(ctx context.Context) sessionUser {
	u, _ := ctx.Value(userKey).(sessionUser)
	return u
}

// authed wraps a handler with token verification.
func (s *Server) authed(h func(http.ResponseWriter, *http.Request, sessionUser)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := ""
		if c, err := r.Cookie(auth.CookieName); err == nil {
			token = c.Value
		}
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			token = strings.TrimPrefix(h, "Bearer ")
		}
		if token == "" {
			writeError(w, http.StatusUnauthorized, "not signed in")
			return
		}
		id, username, err := s.issuer.Parse(token)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "session expired — sign in again")
			return
		}
		u := sessionUser{ID: id, Username: username}
		h(w, r.WithContext(context.WithValue(r.Context(), userKey, u)), u)
	})
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		// The PWA is fully self-contained: no external origins at all.
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
				"script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)
		if strings.HasPrefix(r.URL.Path, "/api/") || rec.status >= 400 {
			s.log.Info("request",
				"method", r.Method, "path", r.URL.Path,
				"status", rec.status, "dur", time.Since(start).Round(time.Millisecond))
		}
	})
}

func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic serving request", "path", r.URL.Path, "panic", v)
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ------------------------------------------------------------ static PWA

func (s *Server) staticHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(r.URL.Path, "/")
		if clean == "" {
			clean = "index.html"
		}
		if _, err := fs.Stat(s.webFS, clean); err != nil {
			// Unknown path: hand it to the single-page app.
			r = r.Clone(r.Context())
			r.URL.Path = "/"
			w.Header().Set("Cache-Control", "no-cache")
			fileServer.ServeHTTP(w, r)
			return
		}
		switch {
		case clean == "index.html" || clean == "sw.js":
			w.Header().Set("Cache-Control", "no-cache")
		default:
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		fileServer.ServeHTTP(w, r)
	})
}

// ------------------------------------------------------------ helpers

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Response already started; nothing useful left to do but note it.
		_ = err
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail maps store sentinels onto HTTP statuses.
func (s *Server) fail(w http.ResponseWriter, err error, action string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrBadInput):
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "invalid input: "))
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, strings.TrimPrefix(err.Error(), "conflict: "))
	default:
		s.log.Error(action, "error", err)
		writeError(w, http.StatusInternalServerError, "something went wrong on the server")
	}
}

// decode reads a JSON body with a size limit.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	return nil
}

func pathInt(r *http.Request, name string) (int64, error) {
	return strconv.ParseInt(r.PathValue(name), 10, 64)
}

// dateParam reads a path or query date, defaulting to today in the app timezone.
func (s *Server) dateParam(raw string) (model.Date, error) {
	if raw == "" || raw == "today" {
		return model.NewDate(time.Now().In(s.cfg.Timezone)), nil
	}
	return model.ParseDate(raw)
}

func (s *Server) today() model.Date {
	return model.NewDate(time.Now().In(s.cfg.Timezone))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "database unreachable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"time":      time.Now().In(s.cfg.Timezone).Format(time.RFC3339),
		"timezone":  s.cfg.TimezoneName,
		"notifiers": s.notifier.Channels(),
	})
}
