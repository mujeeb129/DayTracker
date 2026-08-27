package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/darkraken007/daytrack/internal/model"
)

const entrySelect = `
	SELECT e.id, e.day, e.template_block_id, e.category_id,
	       COALESCE(c.name, ''), COALESCE(c.color, ''),
	       e.title, e.description,
	       to_char(e.start_time, 'HH24:MI'), to_char(e.end_time, 'HH24:MI'),
	       e.planned_minutes, e.status, e.completed_at, e.actual_minutes,
	       e.mood, e.energy, e.note, e.tags,
	       e.is_required, e.remind_at_start, e.remind_if_missed, e.position
	  FROM entries e
	  LEFT JOIN categories c ON c.id = e.category_id`

func scanEntries(rows pgx.Rows) ([]model.Entry, error) {
	defer rows.Close()
	out := []model.Entry{}
	for rows.Next() {
		var (
			e          model.Entry
			day        time.Time
			start, end string
		)
		if err := rows.Scan(&e.ID, &day, &e.TemplateBlockID, &e.CategoryID,
			&e.CategoryName, &e.CategoryColor, &e.Title, &e.Description,
			&start, &end, &e.PlannedMinutes, &e.Status, &e.CompletedAt, &e.ActualMinutes,
			&e.Mood, &e.Energy, &e.Note, &e.Tags,
			&e.IsRequired, &e.RemindAtStart, &e.RemindIfMissed, &e.Position); err != nil {
			return nil, err
		}
		e.Day = model.NewDate(day)
		var err error
		if e.StartTime, err = model.ParseClock(start); err != nil {
			return nil, err
		}
		if e.EndTime, err = model.ParseClock(end); err != nil {
			return nil, err
		}
		if e.Tags == nil {
			e.Tags = []string{}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetDay returns a day with its entries. When generate is true and the day has
// never been generated, the active template is expanded into it first.
func (s *Store) GetDay(ctx context.Context, userID int64, d model.Date, generate bool) (model.Day, error) {
	var day model.Day
	if generate {
		if err := s.ensureDay(ctx, userID, d, false); err != nil {
			return day, err
		}
	}

	var (
		dayDate     time.Time
		generatedAt *time.Time
		updatedAt   time.Time
	)
	err := s.pool.QueryRow(ctx,
		`SELECT day, template_id, generated_at, note, mood, energy, updated_at
		   FROM days WHERE user_id = $1 AND day = $2::date`,
		userID, d.String(),
	).Scan(&dayDate, &day.TemplateID, &generatedAt, &day.Note, &day.Mood, &day.Energy, &updatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Never opened and generation not requested: report an empty shell.
		day.Day = d
		day.Entries = []model.Entry{}
		return day, nil
	case err != nil:
		return day, translate(err)
	}
	day.Day = model.NewDate(dayDate)
	day.Generated = generatedAt != nil
	day.UpdatedAt = updatedAt

	rows, err := s.pool.Query(ctx,
		entrySelect+` WHERE e.user_id = $1 AND e.day = $2::date ORDER BY e.start_time, e.position, e.id`,
		userID, d.String())
	if err != nil {
		return day, translate(err)
	}
	day.Entries, err = scanEntries(rows)
	if err != nil {
		return day, err
	}
	day.Stats = ComputeDayStats(day.Entries)
	return day, nil
}

// ensureDay creates the day row and, unless it has been generated already
// (or force is set), expands the active template into it.
func (s *Store) ensureDay(ctx context.Context, userID int64, d model.Date, force bool) error {
	weekday := int16(d.Weekday()) // 0 = Sunday

	return translate(s.inTx(ctx, func(tx pgx.Tx) error {
		var (
			generatedAt *time.Time
			dayID       int64
		)
		err := tx.QueryRow(ctx,
			`INSERT INTO days (user_id, day) VALUES ($1, $2::date)
			 ON CONFLICT (user_id, day) DO UPDATE SET user_id = EXCLUDED.user_id
			 RETURNING id, generated_at`,
			userID, d.String(),
		).Scan(&dayID, &generatedAt)
		if err != nil {
			return err
		}
		if generatedAt != nil && !force {
			return nil
		}

		var templateID int64
		err = tx.QueryRow(ctx, `SELECT id FROM templates WHERE user_id = $1 AND is_active`, userID).Scan(&templateID)
		if errors.Is(err, pgx.ErrNoRows) {
			// Nothing to generate from — mark it generated so we do not retry
			// on every read, but leave template_id null.
			_, err = tx.Exec(ctx,
				`UPDATE days SET generated_at = now(), updated_at = now() WHERE id = $1`, dayID)
			return err
		}
		if err != nil {
			return err
		}

		if force {
			// Drop generated entries that no longer belong to this day's plan —
			// the block was deleted, deactivated, moved to other weekdays, or the
			// active template changed. Anything you actually touched (a status
			// change, a note, logged minutes) is kept.
			if _, err := tx.Exec(ctx,
				`DELETE FROM entries e
				  WHERE e.user_id = $1 AND e.day = $2::date
				    AND e.template_block_id IS NOT NULL
				    AND e.status = 'pending'
				    AND e.note = '' AND e.actual_minutes IS NULL
				    AND e.mood IS NULL AND e.energy IS NULL
				    AND NOT EXISTS (
				          SELECT 1 FROM template_blocks tb
				           WHERE tb.id = e.template_block_id
				             AND tb.template_id = $3
				             AND tb.active
				             AND $4 = ANY (tb.days))`,
				userID, d.String(), templateID, weekday,
			); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx,
			`INSERT INTO entries
			     (user_id, day, template_block_id, category_id, title, description,
			      start_time, end_time, planned_minutes, tags, is_required,
			      remind_at_start, remind_if_missed, position)
			 SELECT $1, $2::date, tb.id, tb.category_id, tb.title, tb.description,
			        tb.start_time, tb.end_time,
			        (EXTRACT(EPOCH FROM (
			            CASE WHEN tb.end_time > tb.start_time
			                 THEN tb.end_time - tb.start_time
			                 ELSE tb.end_time - tb.start_time + INTERVAL '24 hours'
			            END)) / 60)::int,
			        tb.tags, tb.is_required, tb.remind_at_start, tb.remind_if_missed, tb.position
			   FROM template_blocks tb
			  WHERE tb.template_id = $3 AND tb.active AND $4 = ANY (tb.days)
			 ON CONFLICT (user_id, day, template_block_id) WHERE template_block_id IS NOT NULL
			 DO NOTHING`,
			userID, d.String(), templateID, weekday,
		); err != nil {
			return err
		}

		_, err = tx.Exec(ctx,
			`UPDATE days SET generated_at = now(), template_id = $2, updated_at = now() WHERE id = $1`,
			dayID, templateID)
		return err
	}))
}

// RegenerateDay re-applies the active template to a day, adding any blocks that
// are missing. Entries you already logged are left untouched.
func (s *Store) RegenerateDay(ctx context.Context, userID int64, d model.Date) error {
	return s.ensureDay(ctx, userID, d, true)
}

// UpdateDayMeta patches the day-level note and mood/energy ratings.
func (s *Store) UpdateDayMeta(ctx context.Context, userID int64, d model.Date, note *string, mood, energy **int) error {
	if err := s.ensureDay(ctx, userID, d, false); err != nil {
		return err
	}
	sets := []string{"updated_at = now()"}
	args := []any{userID, d.String()}
	if note != nil {
		args = append(args, *note)
		sets = append(sets, fmt.Sprintf("note = $%d", len(args)))
	}
	if mood != nil {
		args = append(args, *mood)
		sets = append(sets, fmt.Sprintf("mood = $%d", len(args)))
	}
	if energy != nil {
		args = append(args, *energy)
		sets = append(sets, fmt.Sprintf("energy = $%d", len(args)))
	}
	q := `UPDATE days SET ` + strings.Join(sets, ", ") + ` WHERE user_id = $1 AND day = $2::date`
	_, err := s.pool.Exec(ctx, q, args...)
	return translate(err)
}

// ComputeDayStats rolls a day's entries into a summary.
//
// The completion rate counts required entries only. "done" scores 1, "partial"
// scores 0.5, and "skipped" entries drop out of the denominator entirely — a
// block you consciously called off should not read as a failure.
func ComputeDayStats(entries []model.Entry) model.DayStats {
	var st model.DayStats
	var score, denom float64
	for _, e := range entries {
		st.Total++
		st.PlannedMinutes += e.PlannedMinutes
		if e.ActualMinutes != nil {
			st.ActualMinutes += *e.ActualMinutes
		}
		switch e.Status {
		case model.StatusDone:
			st.Done++
		case model.StatusPartial:
			st.Partial++
		case model.StatusSkipped:
			st.Skipped++
		case model.StatusMissed:
			st.Missed++
		default:
			st.Pending++
		}
		if !e.IsRequired {
			continue
		}
		st.Required++
		switch e.Status {
		case model.StatusSkipped:
			// excluded from the rate
		case model.StatusDone:
			score++
			denom++
		case model.StatusPartial:
			score += 0.5
			denom++
		default: // pending, missed
			denom++
		}
	}
	if denom > 0 {
		st.CompletionRate = score / denom
	}
	return st
}
