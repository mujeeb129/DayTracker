// Package scheduler runs the background loop: it materialises each new day from
// the active template, fires start-of-block and missed-block reminders, ages
// pending entries into "missed", and sends the end-of-day summary.
package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/darkraken007/daytrack/internal/config"
	"github.com/darkraken007/daytrack/internal/model"
	"github.com/darkraken007/daytrack/internal/notify"
	"github.com/darkraken007/daytrack/internal/store"
)

// maxWindow caps how far back a single tick will look for due reminders, so a
// restart after a long outage does not replay half a day of notifications.
const maxWindow = 15 * time.Minute

// Scheduler owns the background loop.
type Scheduler struct {
	cfg      *config.Config
	store    *store.Store
	notifier *notify.Notifier
	log      *slog.Logger

	lastTick  time.Time
	lastDay   map[int64]string // userID -> last local date generated
	lastPrune time.Time
}

// New builds a Scheduler.
func New(cfg *config.Config, st *store.Store, n *notify.Notifier, log *slog.Logger) *Scheduler {
	return &Scheduler{
		cfg:      cfg,
		store:    st,
		notifier: n,
		log:      log.With("component", "scheduler"),
		lastDay:  map[int64]string{},
	}
}

// Run blocks until ctx is cancelled, ticking at the configured interval.
func (s *Scheduler) Run(ctx context.Context) {
	s.lastTick = time.Now()
	s.log.Info("scheduler started",
		"tick", s.cfg.SchedulerTick,
		"timezone", s.cfg.TimezoneName,
		"channels", strings.Join(s.notifier.Channels(), ","))

	// Materialise today up front so a fresh container has a populated day.
	s.tick(ctx, time.Now())

	t := time.NewTicker(s.cfg.SchedulerTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			s.log.Info("scheduler stopped")
			return
		case now := <-t.C:
			s.tick(ctx, now)
		}
	}
}

func (s *Scheduler) tick(ctx context.Context, now time.Time) {
	from := s.lastTick
	if now.Sub(from) > maxWindow {
		from = now.Add(-maxWindow)
	}
	s.lastTick = now

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	users, err := s.store.AllUserIDs(ctx)
	if err != nil {
		s.log.Error("list users", "error", err)
		return
	}
	for _, uid := range users {
		s.tickUser(ctx, uid, from, now)
	}

	if now.Sub(s.lastPrune) > 24*time.Hour {
		s.lastPrune = now
		if n, err := s.store.PruneNotifications(ctx, 180); err != nil {
			s.log.Warn("prune notifications", "error", err)
		} else if n > 0 {
			s.log.Info("pruned old notifications", "rows", n)
		}
	}
}

func (s *Scheduler) tickUser(ctx context.Context, userID int64, from, now time.Time) {
	loc := s.cfg.Timezone
	localNow := now.In(loc)
	today := model.NewDate(localNow)

	// Generate today (and tomorrow, once we are past 20:00 local) so the plan is
	// ready before any of its reminders are due.
	if s.lastDay[userID] != today.String() {
		if _, err := s.store.GetDay(ctx, userID, today, true); err != nil {
			s.log.Error("generate day", "user", userID, "day", today, "error", err)
		} else {
			s.lastDay[userID] = today.String()
		}
	}
	if localNow.Hour() >= 20 {
		tomorrow := model.NewDate(localNow.AddDate(0, 0, 1))
		if _, err := s.store.GetDay(ctx, userID, tomorrow, true); err != nil {
			s.log.Warn("pre-generate tomorrow", "user", userID, "error", err)
		}
	}

	if s.notifier.Enabled() {
		s.sendStartReminders(ctx, userID, from, now)
		s.sendMissedReminders(ctx, userID, from, now)
		s.sendDailySummary(ctx, userID, localNow, from, now)
	}

	// Age out anything still pending well past its end time.
	if n, err := s.store.MarkMissed(ctx, userID, now, s.cfg.MissedGrace, s.cfg.TimezoneName); err != nil {
		s.log.Warn("mark missed", "user", userID, "error", err)
	} else if n > 0 {
		s.log.Info("marked entries missed", "user", userID, "count", n)
	}
}

func (s *Scheduler) sendStartReminders(ctx context.Context, userID int64, from, now time.Time) {
	due, err := s.store.EntriesStartingBetween(ctx, userID, from, now, s.cfg.TimezoneName)
	if err != nil {
		s.log.Error("due start reminders", "user", userID, "error", err)
		return
	}
	for _, d := range due {
		title := fmt.Sprintf("▶ %s", d.Title)
		body := fmt.Sprintf("%s–%s", d.Start, d.End)
		if d.Category != "" {
			body += " · " + d.Category
		}
		s.deliver(ctx, userID, &d.ID, d.Day, "start",
			fmt.Sprintf("start:%d", d.ID), title, body, notify.PriorityNormal,
			[]string{"hourglass_flowing_sand"})
	}
}

func (s *Scheduler) sendMissedReminders(ctx context.Context, userID int64, from, now time.Time) {
	due, err := s.store.EntriesEndedBetween(ctx, userID, from, now, s.cfg.TimezoneName)
	if err != nil {
		s.log.Error("due missed reminders", "user", userID, "error", err)
		return
	}
	for _, d := range due {
		title := fmt.Sprintf("⏳ Still open: %s", d.Title)
		body := fmt.Sprintf("Scheduled %s–%s. Mark it done, partial or skipped.", d.Start, d.End)
		s.deliver(ctx, userID, &d.ID, d.Day, "missed",
			fmt.Sprintf("missed:%d", d.ID), title, body, notify.PriorityHigh,
			[]string{"warning"})
	}
}

func (s *Scheduler) sendDailySummary(ctx context.Context, userID int64, localNow, from, now time.Time) {
	if s.cfg.DailySummaryAt == "" {
		return
	}
	at, err := time.Parse("15:04", s.cfg.DailySummaryAt)
	if err != nil {
		return
	}
	target := time.Date(localNow.Year(), localNow.Month(), localNow.Day(),
		at.Hour(), at.Minute(), 0, 0, s.cfg.Timezone)
	if !target.After(from) || target.After(now) {
		return
	}

	today := model.NewDate(localNow)
	day, err := s.store.GetDay(ctx, userID, today, false)
	if err != nil {
		s.log.Error("daily summary", "user", userID, "error", err)
		return
	}
	if day.Stats.Total == 0 {
		return
	}
	st := day.Stats
	title := fmt.Sprintf("📊 Today: %.0f%% complete", st.CompletionRate*100)
	body := fmt.Sprintf("%d done · %d partial · %d skipped · %d missed · %d still open\n%d of %d planned minutes logged",
		st.Done, st.Partial, st.Skipped, st.Missed, st.Pending, st.ActualMinutes, st.PlannedMinutes)

	s.deliver(ctx, userID, nil, today.String(), "summary",
		"summary:"+today.String(), title, body, notify.PriorityLow, []string{"bar_chart"})
}

// deliver claims the dedupe key, sends, then records the outcome. A key that is
// already claimed means the notification went out on an earlier tick.
func (s *Scheduler) deliver(ctx context.Context, userID int64, entryID *int64, day, kind, key, title, body string, prio notify.Priority, tags []string) {
	claimed, err := s.store.ClaimNotification(ctx, userID, entryID, day, kind, key, title, body)
	if err != nil {
		s.log.Error("claim notification", "key", key, "error", err)
		return
	}
	if !claimed {
		return
	}
	channel, sendErr := s.notifier.Send(ctx, notify.Message{
		Title: title, Body: body, Priority: prio, Tags: tags,
	})
	detail := channel
	if sendErr != nil {
		detail = sendErr.Error()
		s.log.Warn("notification failed", "key", key, "error", sendErr)
	}
	if err := s.store.FinishNotification(ctx, userID, key, sendErr == nil, detail); err != nil {
		s.log.Error("record notification", "key", key, "error", err)
	}
}
