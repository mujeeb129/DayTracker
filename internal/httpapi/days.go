package httpapi

import (
	"net/http"
	"strconv"

	"github.com/darkraken007/daytrack/internal/model"
	"github.com/darkraken007/daytrack/internal/store"
)

func (s *Server) handleGetDay(w http.ResponseWriter, r *http.Request, u sessionUser) {
	d, err := s.dateParam(r.PathValue("date"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	generate := r.URL.Query().Get("generate") != "false"
	day, err := s.store.GetDay(r.Context(), u.ID, d, generate)
	if err != nil {
		s.fail(w, err, "get day")
		return
	}
	writeJSON(w, http.StatusOK, day)
}

// handleDayRange returns several consecutive days at once, for the week strip.
// GET /api/v1/days/{date}/range?days=7 walks forward from {date}.
func (s *Server) handleDayRange(w http.ResponseWriter, r *http.Request, u sessionUser) {
	d, err := s.dateParam(r.PathValue("date"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	n := 7
	if v := r.URL.Query().Get("days"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 && parsed <= 31 {
			n = parsed
		}
	}
	out := make([]model.Day, 0, n)
	for i := 0; i < n; i++ {
		cur := model.NewDate(d.AddDate(0, 0, i))
		// Only generate up to and including today — do not silently materialise
		// weeks of future days just because the UI scrolled past them.
		generate := !cur.After(s.today().Time)
		day, err := s.store.GetDay(r.Context(), u.ID, cur, generate)
		if err != nil {
			s.fail(w, err, "get day range")
			return
		}
		out = append(out, day)
	}
	writeJSON(w, http.StatusOK, out)
}

type dayPatch struct {
	Note   *string `json:"note"`
	Mood   **int   `json:"mood"`
	Energy **int   `json:"energy"`
}

func (s *Server) handlePatchDay(w http.ResponseWriter, r *http.Request, u sessionUser) {
	d, err := s.dateParam(r.PathValue("date"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var p dayPatch
	if err := decode(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	if err := s.store.UpdateDayMeta(r.Context(), u.ID, d, p.Note, p.Mood, p.Energy); err != nil {
		s.fail(w, err, "patch day")
		return
	}
	day, err := s.store.GetDay(r.Context(), u.ID, d, false)
	if err != nil {
		s.fail(w, err, "get day")
		return
	}
	writeJSON(w, http.StatusOK, day)
}

func (s *Server) handleRegenerateDay(w http.ResponseWriter, r *http.Request, u sessionUser) {
	d, err := s.dateParam(r.PathValue("date"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.RegenerateDay(r.Context(), u.ID, d); err != nil {
		s.fail(w, err, "regenerate day")
		return
	}
	day, err := s.store.GetDay(r.Context(), u.ID, d, false)
	if err != nil {
		s.fail(w, err, "get day")
		return
	}
	writeJSON(w, http.StatusOK, day)
}

type createEntryRequest struct {
	Day            model.Date `json:"day"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	CategoryID     *int64     `json:"category_id"`
	StartTime      string     `json:"start_time"`
	EndTime        string     `json:"end_time"`
	Note           string     `json:"note"`
	Tags           []string   `json:"tags"`
	IsRequired     *bool      `json:"is_required"`
	RemindAtStart  *bool      `json:"remind_at_start"`
	RemindIfMissed *bool      `json:"remind_if_missed"`
	Status         string     `json:"status"`
}

func (s *Server) handleCreateEntry(w http.ResponseWriter, r *http.Request, u sessionUser) {
	var req createEntryRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	start, err := model.ParseClock(req.StartTime)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	end, err := model.ParseClock(req.EndTime)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	day := req.Day
	if day.IsZero() {
		day = s.today()
	}
	e := model.Entry{
		Day:            day,
		Title:          req.Title,
		Description:    req.Description,
		CategoryID:     req.CategoryID,
		StartTime:      start,
		EndTime:        end,
		Note:           req.Note,
		Tags:           req.Tags,
		Status:         req.Status,
		IsRequired:     boolOr(req.IsRequired, true),
		RemindAtStart:  boolOr(req.RemindAtStart, true),
		RemindIfMissed: boolOr(req.RemindIfMissed, true),
	}
	created, err := s.store.CreateEntry(r.Context(), u.ID, e)
	if err != nil {
		s.fail(w, err, "create entry")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handlePatchEntry(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	var p store.EntryPatch
	if err := decode(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	entry, err := s.store.PatchEntry(r.Context(), u.ID, id, p)
	if err != nil {
		s.fail(w, err, "patch entry")
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleDeleteEntry(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	if err := s.store.DeleteEntry(r.Context(), u.ID, id); err != nil {
		s.fail(w, err, "delete entry")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}
