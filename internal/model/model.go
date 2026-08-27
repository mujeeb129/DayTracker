// Package model holds the wire + storage types shared by the store and the API.
package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Status values an entry can hold.
const (
	StatusPending = "pending"
	StatusDone    = "done"
	StatusPartial = "partial"
	StatusSkipped = "skipped"
	StatusMissed  = "missed"
)

// ValidStatus reports whether s is a status the API accepts.
func ValidStatus(s string) bool {
	switch s {
	case StatusPending, StatusDone, StatusPartial, StatusSkipped, StatusMissed:
		return true
	}
	return false
}

// CountsAsDone reports whether a status contributes to the completion rate.
// A partial counts as half — see store.Analytics.
func CountsAsDone(s string) bool { return s == StatusDone }

// Date is a calendar date with no time or zone, serialised as "2006-01-02".
type Date struct{ time.Time }

// NewDate builds a Date from y/m/d.
func NewDate(t time.Time) Date {
	y, m, d := t.Date()
	return Date{time.Date(y, m, d, 0, 0, 0, 0, time.UTC)}
}

// ParseDate parses a "2006-01-02" string.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return Date{}, fmt.Errorf("invalid date %q: want YYYY-MM-DD", s)
	}
	return Date{t}, nil
}

func (d Date) String() string { return d.Format("2006-01-02") }

// MarshalJSON renders the date as "YYYY-MM-DD".
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON parses a "YYYY-MM-DD" string.
func (d *Date) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	p, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = p
	return nil
}

// Clock is a wall-clock time of day, serialised as "15:04".
type Clock struct {
	Hour, Min int
}

// ParseClock accepts "15:04" or "15:04:05".
func ParseClock(s string) (Clock, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"15:04", "15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return Clock{t.Hour(), t.Minute()}, nil
		}
	}
	return Clock{}, fmt.Errorf("invalid time %q: want HH:MM", s)
}

// ClockFromTime reads the wall clock off a time.Time.
func ClockFromTime(t time.Time) Clock { return Clock{t.Hour(), t.Minute()} }

func (c Clock) String() string { return fmt.Sprintf("%02d:%02d", c.Hour, c.Min) }

// Minutes is minutes since midnight.
func (c Clock) Minutes() int { return c.Hour*60 + c.Min }

// MarshalJSON renders the clock as "HH:MM".
func (c Clock) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

// UnmarshalJSON parses an "HH:MM" string.
func (c *Clock) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	p, err := ParseClock(s)
	if err != nil {
		return err
	}
	*c = p
	return nil
}

// DurationMinutes returns the length of a block running start -> end, treating
// an end that is not after the start as wrapping past midnight.
func DurationMinutes(start, end Clock) int {
	d := end.Minutes() - start.Minutes()
	if d <= 0 {
		d += 24 * 60
	}
	return d
}

// User is an account. Password hashes never leave the store layer.
type User struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Timezone  string    `json:"timezone"`
	CreatedAt time.Time `json:"created_at"`
}

// Category groups entries for analytics and colouring.
type Category struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Archived bool   `json:"archived"`
	Position int    `json:"position"`
}

// Template is a named weekly plan.
type Template struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	IsActive  bool            `json:"is_active"`
	CreatedAt time.Time       `json:"created_at"`
	Blocks    []TemplateBlock `json:"blocks,omitempty"`
}

// TemplateBlock is a recurring slot inside a template.
type TemplateBlock struct {
	ID             int64    `json:"id"`
	TemplateID     int64    `json:"template_id"`
	CategoryID     *int64   `json:"category_id"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	StartTime      Clock    `json:"start_time"`
	EndTime        Clock    `json:"end_time"`
	Days           []int    `json:"days"`
	Tags           []string `json:"tags"`
	IsRequired     bool     `json:"is_required"`
	RemindAtStart  bool     `json:"remind_at_start"`
	RemindIfMissed bool     `json:"remind_if_missed"`
	Position       int      `json:"position"`
	Active         bool     `json:"active"`
}

// Entry is one trackable item on one day.
type Entry struct {
	ID              int64      `json:"id"`
	Day             Date       `json:"day"`
	TemplateBlockID *int64     `json:"template_block_id"`
	CategoryID      *int64     `json:"category_id"`
	CategoryName    string     `json:"category_name,omitempty"`
	CategoryColor   string     `json:"category_color,omitempty"`
	Title           string     `json:"title"`
	Description     string     `json:"description"`
	StartTime       Clock      `json:"start_time"`
	EndTime         Clock      `json:"end_time"`
	PlannedMinutes  int        `json:"planned_minutes"`
	Status          string     `json:"status"`
	CompletedAt     *time.Time `json:"completed_at"`
	ActualMinutes   *int       `json:"actual_minutes"`
	Mood            *int       `json:"mood"`
	Energy          *int       `json:"energy"`
	Note            string     `json:"note"`
	Tags            []string   `json:"tags"`
	IsRequired      bool       `json:"is_required"`
	RemindAtStart   bool       `json:"remind_at_start"`
	RemindIfMissed  bool       `json:"remind_if_missed"`
	Position        int        `json:"position"`
}

// Day bundles a date's metadata with its entries.
type Day struct {
	Day        Date      `json:"day"`
	TemplateID *int64    `json:"template_id"`
	Note       string    `json:"note"`
	Mood       *int      `json:"mood"`
	Energy     *int      `json:"energy"`
	Entries    []Entry   `json:"entries"`
	Stats      DayStats  `json:"stats"`
	Generated  bool      `json:"generated"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// DayStats is the at-a-glance roll-up for a single day.
type DayStats struct {
	Total          int     `json:"total"`
	Required       int     `json:"required"`
	Done           int     `json:"done"`
	Partial        int     `json:"partial"`
	Skipped        int     `json:"skipped"`
	Missed         int     `json:"missed"`
	Pending        int     `json:"pending"`
	PlannedMinutes int     `json:"planned_minutes"`
	ActualMinutes  int     `json:"actual_minutes"`
	CompletionRate float64 `json:"completion_rate"`
}

// Notification is one delivered (or attempted) reminder.
type Notification struct {
	ID     int64     `json:"id"`
	Kind   string    `json:"kind"`
	Title  string    `json:"title"`
	Body   string    `json:"body"`
	OK     bool      `json:"ok"`
	Detail string    `json:"detail"`
	SentAt time.Time `json:"sent_at"`
}
