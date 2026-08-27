package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/darkraken007/daytrack/internal/model"
)

// EntryPatch carries partial updates. A nil pointer means "leave alone".
type EntryPatch struct {
	Title          *string   `json:"title"`
	Description    *string   `json:"description"`
	CategoryID     **int64   `json:"category_id"`
	StartTime      *string   `json:"start_time"`
	EndTime        *string   `json:"end_time"`
	Status         *string   `json:"status"`
	ActualMinutes  **int     `json:"actual_minutes"`
	Mood           **int     `json:"mood"`
	Energy         **int     `json:"energy"`
	Note           *string   `json:"note"`
	Tags           *[]string `json:"tags"`
	IsRequired     *bool     `json:"is_required"`
	RemindAtStart  *bool     `json:"remind_at_start"`
	RemindIfMissed *bool     `json:"remind_if_missed"`
	Position       *int      `json:"position"`
}

// CreateEntry adds a one-off entry to a day (not tied to any template block).
func (s *Store) CreateEntry(ctx context.Context, userID int64, e model.Entry) (model.Entry, error) {
	e.Title = strings.TrimSpace(e.Title)
	if e.Title == "" {
		return e, fmt.Errorf("%w: title is required", ErrBadInput)
	}
	if e.StartTime == e.EndTime {
		return e, fmt.Errorf("%w: start and end time cannot be the same", ErrBadInput)
	}
	if e.Status == "" {
		e.Status = model.StatusPending
	}
	if !model.ValidStatus(e.Status) {
		return e, fmt.Errorf("%w: unknown status %q", ErrBadInput, e.Status)
	}
	if e.Tags == nil {
		e.Tags = []string{}
	}
	if err := s.ensureDay(ctx, userID, e.Day, false); err != nil {
		return e, err
	}
	e.PlannedMinutes = model.DurationMinutes(e.StartTime, e.EndTime)

	err := s.pool.QueryRow(ctx,
		`INSERT INTO entries
		     (user_id, day, category_id, title, description, start_time, end_time,
		      planned_minutes, status, note, tags, is_required, remind_at_start,
		      remind_if_missed, position)
		 VALUES ($1, $2::date, $3, $4, $5, $6::time, $7::time, $8, $9, $10, $11, $12, $13, $14, $15)
		 RETURNING id`,
		userID, e.Day.String(), e.CategoryID, e.Title, e.Description,
		e.StartTime.String(), e.EndTime.String(), e.PlannedMinutes, e.Status,
		e.Note, e.Tags, e.IsRequired, e.RemindAtStart, e.RemindIfMissed, e.Position,
	).Scan(&e.ID)
	if err != nil {
		return e, translate(err)
	}
	return s.EntryByID(ctx, userID, e.ID)
}

// EntryByID loads a single entry.
func (s *Store) EntryByID(ctx context.Context, userID, id int64) (model.Entry, error) {
	rows, err := s.pool.Query(ctx, entrySelect+` WHERE e.user_id = $1 AND e.id = $2`, userID, id)
	if err != nil {
		return model.Entry{}, translate(err)
	}
	list, err := scanEntries(rows)
	if err != nil {
		return model.Entry{}, err
	}
	if len(list) == 0 {
		return model.Entry{}, ErrNotFound
	}
	return list[0], nil
}

// PatchEntry applies a partial update and returns the fresh row.
func (s *Store) PatchEntry(ctx context.Context, userID, id int64, p EntryPatch) (model.Entry, error) {
	sets := []string{"updated_at = now()"}
	args := []any{userID, id}

	add := func(expr string, val any) {
		args = append(args, val)
		sets = append(sets, fmt.Sprintf(expr, len(args)))
	}

	if p.Title != nil {
		t := strings.TrimSpace(*p.Title)
		if t == "" {
			return model.Entry{}, fmt.Errorf("%w: title cannot be empty", ErrBadInput)
		}
		add("title = $%d", t)
	}
	if p.Description != nil {
		add("description = $%d", *p.Description)
	}
	if p.CategoryID != nil {
		add("category_id = $%d", *p.CategoryID)
	}
	if p.Note != nil {
		add("note = $%d", *p.Note)
	}
	if p.Tags != nil {
		tags := make([]string, 0, len(*p.Tags))
		for _, t := range *p.Tags {
			t = strings.ToLower(strings.TrimSpace(t))
			if t != "" {
				tags = append(tags, t)
			}
		}
		add("tags = $%d", tags)
	}
	if p.IsRequired != nil {
		add("is_required = $%d", *p.IsRequired)
	}
	if p.RemindAtStart != nil {
		add("remind_at_start = $%d", *p.RemindAtStart)
	}
	if p.RemindIfMissed != nil {
		add("remind_if_missed = $%d", *p.RemindIfMissed)
	}
	if p.Position != nil {
		add("position = $%d", *p.Position)
	}
	if p.ActualMinutes != nil {
		if v := *p.ActualMinutes; v != nil && (*v < 0 || *v > 1440) {
			return model.Entry{}, fmt.Errorf("%w: actual_minutes must be between 0 and 1440", ErrBadInput)
		}
		add("actual_minutes = $%d", *p.ActualMinutes)
	}
	if p.Mood != nil {
		if err := checkRating("mood", *p.Mood); err != nil {
			return model.Entry{}, err
		}
		add("mood = $%d", *p.Mood)
	}
	if p.Energy != nil {
		if err := checkRating("energy", *p.Energy); err != nil {
			return model.Entry{}, err
		}
		add("energy = $%d", *p.Energy)
	}

	// Times move together with the recomputed planned duration.
	if p.StartTime != nil || p.EndTime != nil {
		cur, err := s.EntryByID(ctx, userID, id)
		if err != nil {
			return model.Entry{}, err
		}
		start, end := cur.StartTime, cur.EndTime
		if p.StartTime != nil {
			if start, err = model.ParseClock(*p.StartTime); err != nil {
				return model.Entry{}, fmt.Errorf("%w: %v", ErrBadInput, err)
			}
		}
		if p.EndTime != nil {
			if end, err = model.ParseClock(*p.EndTime); err != nil {
				return model.Entry{}, fmt.Errorf("%w: %v", ErrBadInput, err)
			}
		}
		if start == end {
			return model.Entry{}, fmt.Errorf("%w: start and end time cannot be the same", ErrBadInput)
		}
		add("start_time = $%d::time", start.String())
		add("end_time = $%d::time", end.String())
		add("planned_minutes = $%d", model.DurationMinutes(start, end))
	}

	if p.Status != nil {
		st := *p.Status
		if !model.ValidStatus(st) {
			return model.Entry{}, fmt.Errorf("%w: unknown status %q", ErrBadInput, st)
		}
		add("status = $%d", st)
		if st == model.StatusDone || st == model.StatusPartial {
			sets = append(sets, "completed_at = COALESCE(completed_at, now())")
		} else {
			sets = append(sets, "completed_at = NULL")
		}
	}

	if len(sets) == 1 {
		return s.EntryByID(ctx, userID, id)
	}

	tag, err := s.pool.Exec(ctx,
		`UPDATE entries SET `+strings.Join(sets, ", ")+` WHERE user_id = $1 AND id = $2`, args...)
	if err != nil {
		return model.Entry{}, translate(err)
	}
	if tag.RowsAffected() == 0 {
		return model.Entry{}, ErrNotFound
	}
	return s.EntryByID(ctx, userID, id)
}

// DeleteEntry removes an entry from a day.
func (s *Store) DeleteEntry(ctx context.Context, userID, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM entries WHERE user_id = $1 AND id = $2`, userID, id)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkMissed flips still-pending entries to "missed" once their end time has
// passed by the grace period. Returns how many rows changed.
//
// The comparison is done in the user's timezone, and blocks that wrap past
// midnight get an extra day added to their end.
func (s *Store) MarkMissed(ctx context.Context, userID int64, now time.Time, grace time.Duration, tz string) (int64, error) {
	tag, err := s.pool.Exec(ctx,
		`UPDATE entries
		    SET status = 'missed', updated_at = now()
		  WHERE user_id = $1
		    AND status = 'pending'
		    AND (
		          (day + end_time
		            + CASE WHEN end_time <= start_time THEN INTERVAL '1 day' ELSE INTERVAL '0' END
		          ) AT TIME ZONE $3
		        ) + $4::interval < $2`,
		userID, now, tz, fmt.Sprintf("%d seconds", int(grace.Seconds())))
	if err != nil {
		return 0, translate(err)
	}
	return tag.RowsAffected(), nil
}

// DueEntry is a reminder candidate produced by the scheduler queries.
type DueEntry struct {
	ID       int64
	Title    string
	Start    string
	End      string
	Category string
	Day      string
}

// EntriesStartingBetween returns entries whose start time falls in (from, to]
// in the user's timezone and that still want a start reminder.
func (s *Store) EntriesStartingBetween(ctx context.Context, userID int64, from, to time.Time, tz string) ([]DueEntry, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT e.id, e.title, to_char(e.start_time, 'HH24:MI'), to_char(e.end_time, 'HH24:MI'),
		        COALESCE(c.name, ''), to_char(e.day, 'YYYY-MM-DD')
		   FROM entries e
		   LEFT JOIN categories c ON c.id = e.category_id
		  WHERE e.user_id = $1
		    AND e.remind_at_start
		    AND e.status = 'pending'
		    AND ((e.day + e.start_time) AT TIME ZONE $4) >  $2
		    AND ((e.day + e.start_time) AT TIME ZONE $4) <= $3
		  ORDER BY e.start_time`,
		userID, from, to, tz)
	if err != nil {
		return nil, translate(err)
	}
	return scanDue(rows)
}

// EntriesEndedBetween returns still-pending entries whose end time fell in
// (from, to] in the user's timezone and that want a missed nudge.
func (s *Store) EntriesEndedBetween(ctx context.Context, userID int64, from, to time.Time, tz string) ([]DueEntry, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT e.id, e.title, to_char(e.start_time, 'HH24:MI'), to_char(e.end_time, 'HH24:MI'),
		        COALESCE(c.name, ''), to_char(e.day, 'YYYY-MM-DD')
		   FROM entries e
		   LEFT JOIN categories c ON c.id = e.category_id
		  WHERE e.user_id = $1
		    AND e.remind_if_missed
		    AND e.status = 'pending'
		    AND ((e.day + e.end_time
		          + CASE WHEN e.end_time <= e.start_time THEN INTERVAL '1 day' ELSE INTERVAL '0' END
		         ) AT TIME ZONE $4) >  $2
		    AND ((e.day + e.end_time
		          + CASE WHEN e.end_time <= e.start_time THEN INTERVAL '1 day' ELSE INTERVAL '0' END
		         ) AT TIME ZONE $4) <= $3
		  ORDER BY e.end_time`,
		userID, from, to, tz)
	if err != nil {
		return nil, translate(err)
	}
	return scanDue(rows)
}

func scanDue(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
	Close()
}) ([]DueEntry, error) {
	defer rows.Close()
	out := []DueEntry{}
	for rows.Next() {
		var d DueEntry
		if err := rows.Scan(&d.ID, &d.Title, &d.Start, &d.End, &d.Category, &d.Day); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func checkRating(name string, v *int) error {
	if v == nil {
		return nil
	}
	if *v < 1 || *v > 5 {
		return fmt.Errorf("%w: %s must be between 1 and 5", ErrBadInput, name)
	}
	return nil
}
