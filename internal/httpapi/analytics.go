package httpapi

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/darkraken007/daytrack/internal/model"
	"github.com/darkraken007/daytrack/internal/notify"
)

// rangeParams reads ?from=&to=, or ?days=N counting back from today.
func (s *Server) rangeParams(r *http.Request, defaultDays int) (model.Date, model.Date, error) {
	q := r.URL.Query()
	today := s.today()

	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 3660 {
			return model.Date{}, model.Date{}, fmt.Errorf("days must be between 1 and 3660")
		}
		return model.NewDate(today.AddDate(0, 0, -(n - 1))), today, nil
	}

	from := model.NewDate(today.AddDate(0, 0, -(defaultDays - 1)))
	to := today
	var err error
	if v := q.Get("from"); v != "" {
		if from, err = model.ParseDate(v); err != nil {
			return model.Date{}, model.Date{}, err
		}
	}
	if v := q.Get("to"); v != "" {
		if to, err = model.ParseDate(v); err != nil {
			return model.Date{}, model.Date{}, err
		}
	}
	if to.Before(from.Time) {
		return model.Date{}, model.Date{}, fmt.Errorf("`to` must not be before `from`")
	}
	if to.Sub(from.Time) > 3660*24*time.Hour {
		return model.Date{}, model.Date{}, fmt.Errorf("range is too large (max 10 years)")
	}
	return from, to, nil
}

func (s *Server) handleAnalytics(w http.ResponseWriter, r *http.Request, u sessionUser) {
	from, to, err := s.rangeParams(r, 30)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	threshold := s.cfg.StreakThreshold
	if v := r.URL.Query().Get("threshold"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f <= 1 {
			threshold = f
		}
	}
	rep, err := s.store.Analytics(r.Context(), u.ID, from, to, threshold, s.today())
	if err != nil {
		s.fail(w, err, "analytics")
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleHeatmap(w http.ResponseWriter, r *http.Request, u sessionUser) {
	from, to, err := s.rangeParams(r, 365)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := s.store.Heatmap(r.Context(), u.ID, from, to)
	if err != nil {
		s.fail(w, err, "heatmap")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from.String(), "to": to.String(), "days": m,
	})
}

func (s *Server) handleExportJSON(w http.ResponseWriter, r *http.Request, u sessionUser) {
	from, to, err := s.rangeParams(r, 365)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	days := []model.Day{}
	for d := from; !d.After(to.Time); d = model.NewDate(d.AddDate(0, 0, 1)) {
		day, err := s.store.GetDay(r.Context(), u.ID, d, false)
		if err != nil {
			s.fail(w, err, "export")
			return
		}
		if day.Stats.Total > 0 {
			days = append(days, day)
		}
	}
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="daytrack-%s-to-%s.json"`, from, to))
	writeJSON(w, http.StatusOK, map[string]any{
		"exported_at": time.Now().In(s.cfg.Timezone).Format(time.RFC3339),
		"timezone":    s.cfg.TimezoneName,
		"from":        from.String(),
		"to":          to.String(),
		"days":        days,
	})
}

func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request, u sessionUser) {
	from, to, err := s.rangeParams(r, 365)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="daytrack-%s-to-%s.csv"`, from, to))

	cw := csv.NewWriter(w)
	defer cw.Flush()
	_ = cw.Write([]string{
		"day", "weekday", "start", "end", "title", "category", "tags",
		"status", "required", "planned_minutes", "actual_minutes",
		"mood", "energy", "completed_at", "note",
	})

	for d := from; !d.After(to.Time); d = model.NewDate(d.AddDate(0, 0, 1)) {
		day, err := s.store.GetDay(r.Context(), u.ID, d, false)
		if err != nil {
			s.log.Error("export csv", "error", err)
			return
		}
		for _, e := range day.Entries {
			_ = cw.Write([]string{
				e.Day.String(),
				e.Day.Weekday().String(),
				e.StartTime.String(),
				e.EndTime.String(),
				e.Title,
				e.CategoryName,
				strings.Join(e.Tags, "|"),
				e.Status,
				strconv.FormatBool(e.IsRequired),
				strconv.Itoa(e.PlannedMinutes),
				intPtrStr(e.ActualMinutes),
				intPtrStr(e.Mood),
				intPtrStr(e.Energy),
				timePtrStr(e.CompletedAt, s.cfg.Timezone),
				e.Note,
			})
		}
	}
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request, u sessionUser) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	list, err := s.store.ListNotifications(r.Context(), u.ID, limit)
	if err != nil {
		s.fail(w, err, "list notifications")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleTestNotification(w http.ResponseWriter, r *http.Request, u sessionUser) {
	if !s.notifier.Enabled() {
		writeError(w, http.StatusPreconditionFailed,
			"no notification channel configured — set DAYTRACK_NTFY_URL, DAYTRACK_TELEGRAM_* or DAYTRACK_WEBHOOK_URL")
		return
	}
	channel, err := s.notifier.Send(r.Context(), notify.Message{
		Title:    "✅ daytrack test",
		Body:     "Reminders are wired up correctly.",
		Priority: notify.PriorityNormal,
		Tags:     []string{"white_check_mark"},
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent", "channel": channel})
}

func intPtrStr(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

func timePtrStr(p *time.Time, loc *time.Location) string {
	if p == nil {
		return ""
	}
	return p.In(loc).Format(time.RFC3339)
}
