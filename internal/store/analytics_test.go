package store

import (
	"math"
	"testing"
	"time"

	"github.com/darkraken007/daytrack/internal/model"
)

func day(s string) model.Date {
	d, err := model.ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func point(date string, rate float64, denom int) DailyPoint {
	return DailyPoint{Day: day(date), CompletionRate: rate, Denominator: denom, Score: rate * float64(denom)}
}

func TestComputeDayStats(t *testing.T) {
	entries := []model.Entry{
		{Status: model.StatusDone, IsRequired: true, PlannedMinutes: 60, ActualMinutes: ptr(55)},
		{Status: model.StatusPartial, IsRequired: true, PlannedMinutes: 30},
		{Status: model.StatusMissed, IsRequired: true, PlannedMinutes: 45},
		{Status: model.StatusSkipped, IsRequired: true, PlannedMinutes: 20},
		{Status: model.StatusPending, IsRequired: false, PlannedMinutes: 15},
	}
	got := ComputeDayStats(entries)

	if got.Total != 5 {
		t.Errorf("Total = %d, want 5", got.Total)
	}
	if got.Required != 4 {
		t.Errorf("Required = %d, want 4", got.Required)
	}
	if got.PlannedMinutes != 170 {
		t.Errorf("PlannedMinutes = %d, want 170", got.PlannedMinutes)
	}
	if got.ActualMinutes != 55 {
		t.Errorf("ActualMinutes = %d, want 55", got.ActualMinutes)
	}
	// done(1) + partial(0.5) over 3 scoring entries (skipped drops out,
	// the optional pending one is not required).
	want := 1.5 / 3.0
	if math.Abs(got.CompletionRate-want) > 1e-9 {
		t.Errorf("CompletionRate = %v, want %v", got.CompletionRate, want)
	}
}

func TestComputeDayStatsEmpty(t *testing.T) {
	got := ComputeDayStats(nil)
	if got.CompletionRate != 0 || got.Total != 0 {
		t.Errorf("empty day should be all zeroes, got %+v", got)
	}
}

func TestComputeDayStatsAllSkipped(t *testing.T) {
	// A day you deliberately called off should not read as 0% — there is
	// nothing in the denominator to fail.
	got := ComputeDayStats([]model.Entry{
		{Status: model.StatusSkipped, IsRequired: true},
		{Status: model.StatusSkipped, IsRequired: true},
	})
	if got.CompletionRate != 0 {
		t.Errorf("CompletionRate = %v, want 0 (nothing scored)", got.CompletionRate)
	}
	if got.Skipped != 2 {
		t.Errorf("Skipped = %d, want 2", got.Skipped)
	}
}

func TestComputeStreaks(t *testing.T) {
	today := day("2026-08-27")
	tests := []struct {
		name        string
		daily       []DailyPoint
		wantCurrent int
		wantLongest int
	}{
		{
			name: "unbroken run ending today",
			daily: []DailyPoint{
				point("2026-08-25", 1.0, 4),
				point("2026-08-26", 0.9, 4),
				point("2026-08-27", 0.85, 4),
			},
			wantCurrent: 3, wantLongest: 3,
		},
		{
			name: "broken in the middle",
			daily: []DailyPoint{
				point("2026-08-23", 1.0, 4),
				point("2026-08-24", 1.0, 4),
				point("2026-08-25", 0.2, 4),
				point("2026-08-26", 1.0, 4),
				point("2026-08-27", 1.0, 4),
			},
			wantCurrent: 2, wantLongest: 2,
		},
		{
			name: "lapsed — last on-target day is too old",
			daily: []DailyPoint{
				point("2026-08-20", 1.0, 4),
				point("2026-08-21", 1.0, 4),
			},
			wantCurrent: 0, wantLongest: 2,
		},
		{
			name: "empty days are neutral, not breaks",
			daily: []DailyPoint{
				point("2026-08-25", 1.0, 4),
				point("2026-08-26", 0.0, 0), // nothing planned
				point("2026-08-27", 1.0, 4),
			},
			wantCurrent: 2, wantLongest: 2,
		},
		{
			name:        "no data",
			daily:       nil,
			wantCurrent: 0, wantLongest: 0,
		},
		{
			name: "yesterday still counts as current",
			daily: []DailyPoint{
				point("2026-08-25", 1.0, 4),
				point("2026-08-26", 1.0, 4),
			},
			wantCurrent: 2, wantLongest: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeStreaks(tc.daily, 0.8, today)
			if got.Current != tc.wantCurrent {
				t.Errorf("Current = %d, want %d", got.Current, tc.wantCurrent)
			}
			if got.Longest != tc.wantLongest {
				t.Errorf("Longest = %d, want %d", got.Longest, tc.wantLongest)
			}
		})
	}
}

func TestSummarise(t *testing.T) {
	daily := []DailyPoint{
		{Day: day("2026-08-25"), Total: 4, Score: 4, Denominator: 4, CompletionRate: 1.0, PlannedMinutes: 200, ActualMinutes: 180},
		{Day: day("2026-08-26"), Total: 4, Score: 1, Denominator: 4, CompletionRate: 0.25, PlannedMinutes: 200, ActualMinutes: 60},
	}
	got := summarise(daily, 0.8)

	if got.DaysTracked != 2 {
		t.Errorf("DaysTracked = %d, want 2", got.DaysTracked)
	}
	if got.DaysHitTarget != 1 {
		t.Errorf("DaysHitTarget = %d, want 1", got.DaysHitTarget)
	}
	if got.CompletionRate != 0.625 {
		t.Errorf("CompletionRate = %v, want 0.625", got.CompletionRate)
	}
	if got.BestDay != "2026-08-25" || got.WorstDay != "2026-08-26" {
		t.Errorf("best/worst = %s/%s, want 2026-08-25/2026-08-26", got.BestDay, got.WorstDay)
	}
	if got.AdherenceMinutes != 0.6 {
		t.Errorf("AdherenceMinutes = %v, want 0.6", got.AdherenceMinutes)
	}
}

func TestDurationMinutesWrapsMidnight(t *testing.T) {
	tests := []struct {
		start, end string
		want       int
	}{
		{"09:00", "10:30", 90},
		{"23:00", "01:00", 120}, // wraps past midnight
		{"22:30", "06:00", 450},
		{"00:00", "00:30", 30},
	}
	for _, tc := range tests {
		s, err := model.ParseClock(tc.start)
		if err != nil {
			t.Fatal(err)
		}
		e, err := model.ParseClock(tc.end)
		if err != nil {
			t.Fatal(err)
		}
		if got := model.DurationMinutes(s, e); got != tc.want {
			t.Errorf("DurationMinutes(%s, %s) = %d, want %d", tc.start, tc.end, got, tc.want)
		}
	}
}

func TestParseClockRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "25:00", "9am", "09:60:61", "abc"} {
		if _, err := model.ParseClock(bad); err == nil {
			t.Errorf("ParseClock(%q) should have failed", bad)
		}
	}
}

func TestDateJSONRoundTrip(t *testing.T) {
	d := model.NewDate(time.Date(2026, 8, 27, 23, 45, 0, 0, time.UTC))
	b, err := d.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `"2026-08-27"` {
		t.Fatalf("MarshalJSON = %s, want \"2026-08-27\"", b)
	}
	var back model.Date
	if err := back.UnmarshalJSON(b); err != nil {
		t.Fatal(err)
	}
	if back.String() != d.String() {
		t.Errorf("round trip = %s, want %s", back, d)
	}
}

func ptr[T any](v T) *T { return &v }
