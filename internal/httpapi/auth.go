package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/darkraken007/daytrack/internal/auth"
	"github.com/darkraken007/daytrack/internal/store"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	user, err := s.store.Authenticate(r.Context(), req.Username, req.Password)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// Deliberately vague: do not reveal which half was wrong.
			writeError(w, http.StatusUnauthorized, "incorrect username or password")
			return
		}
		s.fail(w, err, "authenticate")
		return
	}

	token, exp, err := s.issuer.Issue(user.ID, user.Username)
	if err != nil {
		s.fail(w, err, "issue token")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    token,
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"token":      token, // for API clients that cannot hold cookies
		"expires_at": exp.Format(time.RFC3339),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "signed out"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, u sessionUser) {
	user, err := s.store.UserByID(r.Context(), u.ID)
	if err != nil {
		s.fail(w, err, "load user")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":             user,
		"timezone":         s.cfg.TimezoneName,
		"today":            s.today().String(),
		"streak_threshold": s.cfg.StreakThreshold,
		"notifiers":        s.notifier.Channels(),
	})
}

type passwordRequest struct {
	Current string `json:"current"`
	New     string `json:"new"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, u sessionUser) {
	var req passwordRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	if err := s.store.SetPassword(r.Context(), u.ID, req.Current, req.New); err != nil {
		s.fail(w, err, "change password")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "password updated"})
}
