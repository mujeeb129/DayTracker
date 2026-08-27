package store

import (
	"context"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/darkraken007/daytrack/internal/model"
)

// DailyPoint is one day's roll-up in a time series.
type DailyPoint struct {
	Day            model.Date `json:"day"`
	Weekday        int        `json:"weekday"`
	Total          int        `json:"total"`
	Required       int        `json:"required"`
	Done           int        `json:"done"`
	Partial        int        `json:"partial"`
	Skipped        int        `json:"skipped"`
	Missed         int        `json:"missed"`
	Pending        int        `json:"pending"`
	Score          float64    `json:"-"`
	Denominator    int        `json:"-"`
	CompletionRate float64    `json:"completion_rate"`
	PlannedMinutes int        `json:"planned_minutes"`
	ActualMinutes  int        `json:"actual_minutes"`
	Mood           *float64   `json:"mood"`
	Energy         *float64   `json:"energy"`
}

// GroupStat is a completion roll-up for a category, tag, weekday or hour.
type GroupStat struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Color   string `json:"color,omitempty"`
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	Missed  int    `json:"missed"`
	Skipped int    `json:"skipped"`
	// Scored is how many entries actually counted toward the rate. It is zero
	// for a group made entirely of optional or skipped entries, where a
	// completion rate would be meaningless rather than 0%.
	Scored         int     `json:"scored"`
	CompletionRate float64 `json:"completion_rate"`
	PlannedMinutes int     `json:"planned_minutes"`
	ActualMinutes  int     `json:"actual_minutes"`
	AvgMood        float64 `json:"avg_mood"`
	AvgEnergy      float64 `json:"avg_energy"`
}

// Summary is the headline block of the analytics report.
type Summary struct {
	DaysTracked      int     `json:"days_tracked"`
	DaysHitTarget    int     `json:"days_hit_target"`
	TotalEntries     int     `json:"total_entries"`
	Done             int     `json:"done"`
	Partial          int     `json:"partial"`
	Skipped          int     `json:"skipped"`
	Missed           int     `json:"missed"`
	Pending          int     `json:"pending"`
	CompletionRate   float64 `json:"completion_rate"`
	PlannedMinutes   int     `json:"planned_minutes"`
	ActualMinutes    int     `json:"actual_minutes"`
	AvgMood          float64 `json:"avg_mood"`
	AvgEnergy        float64 `json:"avg_energy"`
	BestDay          string  `json:"best_day"`
	BestDayRate      float64 `json:"best_day_rate"`
	WorstDay         string  `json:"worst_day"`
	WorstDayRate     float64 `json:"worst_day_rate"`
	AdherenceMinutes float64 `json:"adherence_minutes"` // actual / planned, where logged
}

// StreakInfo describes the current and best runs of on-target days.
type StreakInfo struct {
	Threshold     float64 `json:"threshold"`
	Current       int     `json:"current"`
	Longest       int     `json:"longest"`
	LongestStart  string  `json:"longest_start"`
	LongestEnd    string  `json:"longest_end"`
	LastTargetDay string  `json:"last_target_day"`
}

// Report is the full analytics payload.
type Report struct {
	From       model.Date   `json:"from"`
	To         model.Date   `json:"to"`
	Summary    Summary      `json:"summary"`
	Daily      []DailyPoint `json:"daily"`
	Categories []GroupStat  `json:"categories"`
	Tags       []GroupStat  `json:"tags"`
	Weekdays   []GroupStat  `json:"weekdays"`
	Hours      []GroupStat  `json:"hours"`
	Streaks    StreakInfo   `json:"streaks"`
}

const scoreExpr = `
	SUM(CASE WHEN e.is_required AND e.status = 'done'    THEN 1.0
	         WHEN e.is_required AND e.status = 'partial' THEN 0.5
	         ELSE 0 END)`

const denomExpr = `
	COUNT(*) FILTER (WHERE e.is_required AND e.status <> 'skipped')`

// Analytics builds the full report for a date range (inclusive).
func (s *Store) Analytics(ctx context.Context, userID int64, from, to model.Date, threshold float64, today model.Date) (Report, error) {
	rep := Report{From: from, To: to}

	daily, err := s.DailySeries(ctx, userID, from, to)
	if err != nil {
		return rep, err
	}
	rep.Daily = daily
	rep.Summary = summarise(daily, threshold)
	rep.Streaks = ComputeStreaks(daily, threshold, today)

	if rep.Categories, err = s.groupBy(ctx, userID, from, to, groupCategory); err != nil {
		return rep, err
	}
	if rep.Tags, err = s.groupBy(ctx, userID, from, to, groupTag); err != nil {
		return rep, err
	}
	if rep.Weekdays, err = s.groupBy(ctx, userID, from, to, groupWeekday); err != nil {
		return rep, err
	}
	if rep.Hours, err = s.groupBy(ctx, userID, from, to, groupHour); err != nil {
		return rep, err
	}
	return rep, nil
}

// DailySeries returns one point per day that has entries, ascending.
func (s *Store) DailySeries(ctx context.Context, userID int64, from, to model.Date) ([]DailyPoint, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT e.day,
		        COUNT(*)                                                  AS total,
		        COUNT(*) FILTER (WHERE e.is_required)                     AS required,
		        COUNT(*) FILTER (WHERE e.status = 'done')                 AS done,
		        COUNT(*) FILTER (WHERE e.status = 'partial')              AS partial,
		        COUNT(*) FILTER (WHERE e.status = 'skipped')              AS skipped,
		        COUNT(*) FILTER (WHERE e.status = 'missed')               AS missed,
		        COUNT(*) FILTER (WHERE e.status = 'pending')              AS pending,
		        COALESCE(`+scoreExpr+`, 0)::float8                        AS score,
		        `+denomExpr+`                                             AS denom,
		        COALESCE(SUM(e.planned_minutes), 0)                       AS planned,
		        COALESCE(SUM(e.actual_minutes), 0)                        AS actual,
		        AVG(e.mood)::float8                                       AS mood,
		        AVG(e.energy)::float8                                     AS energy
		   FROM entries e
		  WHERE e.user_id = $1 AND e.day BETWEEN $2::date AND $3::date
		  GROUP BY e.day
		  ORDER BY e.day`,
		userID, from.String(), to.String())
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	out := []DailyPoint{}
	for rows.Next() {
		var (
			p   DailyPoint
			day time.Time
		)
		if err := rows.Scan(&day, &p.Total, &p.Required, &p.Done, &p.Partial, &p.Skipped,
			&p.Missed, &p.Pending, &p.Score, &p.Denominator, &p.PlannedMinutes,
			&p.ActualMinutes, &p.Mood, &p.Energy); err != nil {
			return nil, err
		}
		p.Day = model.NewDate(day)
		p.Weekday = int(day.Weekday())
		if p.Denominator > 0 {
			p.CompletionRate = p.Score / float64(p.Denominator)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type groupKind int

const (
	groupCategory groupKind = iota
	groupTag
	groupWeekday
	groupHour
)

func (s *Store) groupBy(ctx context.Context, userID int64, from, to model.Date, kind groupKind) ([]GroupStat, error) {
	var source, keyExpr, labelExpr, colorExpr string

	switch kind {
	case groupCategory:
		source = `entries e LEFT JOIN categories c ON c.id = e.category_id`
		keyExpr = `COALESCE(c.id::text, 'none')`
		labelExpr = `COALESCE(c.name, 'Uncategorised')`
		colorExpr = `COALESCE(c.color, '#94a3b8')`
	case groupTag:
		source = `entries e, LATERAL unnest(e.tags) AS tag`
		keyExpr = `tag`
		labelExpr = `tag`
		colorExpr = `''::text`
	case groupWeekday:
		source = `entries e`
		keyExpr = `EXTRACT(DOW FROM e.day)::int::text`
		labelExpr = `trim(to_char(e.day, 'Dy'))`
		colorExpr = `''::text`
	case groupHour:
		source = `entries e`
		keyExpr = `EXTRACT(HOUR FROM e.start_time)::int::text`
		labelExpr = `lpad(EXTRACT(HOUR FROM e.start_time)::int::text, 2, '0') || ':00'`
		colorExpr = `''::text`
	}

	// Grouped in SQL, ordered in Go: Postgres will not accept an output alias
	// inside an ORDER BY expression, and the numeric orderings need a cast.
	q := `SELECT ` + keyExpr + ` AS key,
	             MIN(` + labelExpr + `) AS label,
	             MIN(` + colorExpr + `) AS color,
	             COUNT(*) AS total,
	             COUNT(*) FILTER (WHERE e.status = 'done')    AS done,
	             COUNT(*) FILTER (WHERE e.status = 'missed')  AS missed,
	             COUNT(*) FILTER (WHERE e.status = 'skipped') AS skipped,
	             COALESCE(` + scoreExpr + `, 0)::float8       AS score,
	             ` + denomExpr + `                            AS denom,
	             COALESCE(SUM(e.planned_minutes), 0)          AS planned,
	             COALESCE(SUM(e.actual_minutes), 0)           AS actual,
	             COALESCE(AVG(e.mood)::float8, 0)             AS mood,
	             COALESCE(AVG(e.energy)::float8, 0)           AS energy
	        FROM ` + source + `
	       WHERE e.user_id = $1 AND e.day BETWEEN $2::date AND $3::date
	       GROUP BY key
	       ORDER BY total DESC`

	rows, err := s.pool.Query(ctx, q, userID, from.String(), to.String())
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	out := []GroupStat{}
	for rows.Next() {
		var (
			g     GroupStat
			score float64
			denom int
		)
		if err := rows.Scan(&g.Key, &g.Label, &g.Color, &g.Total, &g.Done, &g.Missed, &g.Skipped,
			&score, &denom, &g.PlannedMinutes, &g.ActualMinutes, &g.AvgMood, &g.AvgEnergy); err != nil {
			return nil, err
		}
		g.Scored = denom
		if denom > 0 {
			g.CompletionRate = score / float64(denom)
		}
		g.AvgMood = round2(g.AvgMood)
		g.AvgEnergy = round2(g.AvgEnergy)
		g.CompletionRate = round4(g.CompletionRate)
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if kind == groupWeekday || kind == groupHour {
		sort.Slice(out, func(i, j int) bool {
			a, _ := strconv.Atoi(out[i].Key)
			b, _ := strconv.Atoi(out[j].Key)
			return a < b
		})
	}
	return out, nil
}

func summarise(daily []DailyPoint, threshold float64) Summary {
	var (
		s          Summary
		score      float64
		denom      int
		moodSum    float64
		moodDays   int
		energySum  float64
		energyDays int
	)
	s.WorstDayRate = math.NaN()

	for _, p := range daily {
		s.DaysTracked++
		s.TotalEntries += p.Total
		s.Done += p.Done
		s.Partial += p.Partial
		s.Skipped += p.Skipped
		s.Missed += p.Missed
		s.Pending += p.Pending
		s.PlannedMinutes += p.PlannedMinutes
		s.ActualMinutes += p.ActualMinutes
		score += p.Score
		denom += p.Denominator

		if p.Denominator == 0 {
			continue
		}
		if p.CompletionRate >= threshold {
			s.DaysHitTarget++
		}
		if s.BestDay == "" || p.CompletionRate > s.BestDayRate {
			s.BestDay, s.BestDayRate = p.Day.String(), p.CompletionRate
		}
		if s.WorstDay == "" || p.CompletionRate < s.WorstDayRate {
			s.WorstDay, s.WorstDayRate = p.Day.String(), p.CompletionRate
		}
		if p.Mood != nil {
			moodSum += *p.Mood
			moodDays++
		}
		if p.Energy != nil {
			energySum += *p.Energy
			energyDays++
		}
	}

	if denom > 0 {
		s.CompletionRate = round4(score / float64(denom))
	}
	if moodDays > 0 {
		s.AvgMood = round2(moodSum / float64(moodDays))
	}
	if energyDays > 0 {
		s.AvgEnergy = round2(energySum / float64(energyDays))
	}
	if s.PlannedMinutes > 0 {
		s.AdherenceMinutes = round4(float64(s.ActualMinutes) / float64(s.PlannedMinutes))
	}
	if math.IsNaN(s.WorstDayRate) {
		s.WorstDayRate = 0
	}
	s.BestDayRate = round4(s.BestDayRate)
	s.WorstDayRate = round4(s.WorstDayRate)
	return s
}

// ComputeStreaks derives the current and longest run of on-target days.
//
// Days with nothing required (an empty Sunday, say) are neutral: they neither
// extend nor break a streak. The current streak is only "live" if the most
// recent scored day is today or yesterday — otherwise it has lapsed.
func ComputeStreaks(daily []DailyPoint, threshold float64, today model.Date) StreakInfo {
	info := StreakInfo{Threshold: threshold}

	type run struct{ start, end string }
	var (
		cur     int
		curRun  run
		bestRun run
		lastDay model.Date
		haveDay bool
	)

	for _, p := range daily {
		if p.Denominator == 0 {
			continue
		}
		lastDay, haveDay = p.Day, true
		if p.CompletionRate >= threshold {
			if cur == 0 {
				curRun.start = p.Day.String()
			}
			cur++
			curRun.end = p.Day.String()
			info.LastTargetDay = p.Day.String()
			if cur > info.Longest {
				info.Longest = cur
				bestRun = curRun
			}
		} else {
			cur = 0
			curRun = run{}
		}
	}

	info.LongestStart, info.LongestEnd = bestRun.start, bestRun.end

	// A streak only counts as current if the last scored day is recent.
	if haveDay && cur > 0 {
		gap := int(today.Sub(lastDay.Time).Hours() / 24)
		if gap <= 1 {
			info.Current = cur
		}
	}
	return info
}

// Heatmap returns a compact date -> completion-rate map for calendar views.
func (s *Store) Heatmap(ctx context.Context, userID int64, from, to model.Date) (map[string]float64, error) {
	daily, err := s.DailySeries(ctx, userID, from, to)
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(daily))
	for _, p := range daily {
		if p.Denominator > 0 {
			out[p.Day.String()] = round4(p.CompletionRate)
		}
	}
	return out, nil
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }
func round4(f float64) float64 { return math.Round(f*10000) / 10000 }
