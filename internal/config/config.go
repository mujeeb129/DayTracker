// Package config loads runtime configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is everything the server needs to boot.
type Config struct {
	// HTTP
	Addr string // e.g. "0.0.0.0:8080" or "100.x.y.z:8080" to bind the tailnet only
	// Postgres connection string.
	DatabaseURL string

	// Auth
	JWTSecret     []byte
	TokenTTL      time.Duration
	AdminUser     string
	AdminPassword string // only used to seed / reset the single account at boot
	CookieSecure  bool

	// Behaviour
	Timezone         *time.Location
	TimezoneName     string
	StreakThreshold  float64       // completion rate a day needs to keep a streak
	MissedGrace      time.Duration // how long after end_time a pending entry becomes "missed"
	SchedulerEnabled bool
	SchedulerTick    time.Duration
	DailySummaryAt   string // "HH:MM" local, empty disables

	// Notifications
	NtfyURL       string // e.g. https://ntfy.sh/my-secret-topic or http://ntfy:80/daytrack
	NtfyToken     string
	TelegramToken string
	TelegramChat  string
	WebhookURL    string
}

// Load reads configuration from the environment, applying defaults.
func Load() (*Config, error) {
	c := &Config{
		Addr:             env("DAYTRACK_ADDR", "0.0.0.0:8080"),
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		AdminUser:        env("DAYTRACK_ADMIN_USER", "admin"),
		AdminPassword:    os.Getenv("DAYTRACK_ADMIN_PASSWORD"),
		TimezoneName:     env("DAYTRACK_TZ", "UTC"),
		NtfyURL:          os.Getenv("DAYTRACK_NTFY_URL"),
		NtfyToken:        os.Getenv("DAYTRACK_NTFY_TOKEN"),
		TelegramToken:    os.Getenv("DAYTRACK_TELEGRAM_TOKEN"),
		TelegramChat:     os.Getenv("DAYTRACK_TELEGRAM_CHAT_ID"),
		WebhookURL:       os.Getenv("DAYTRACK_WEBHOOK_URL"),
		DailySummaryAt:   env("DAYTRACK_DAILY_SUMMARY_AT", "21:30"),
		SchedulerEnabled: envBool("DAYTRACK_SCHEDULER", true),
		CookieSecure:     envBool("DAYTRACK_COOKIE_SECURE", false),
	}

	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}

	secret := os.Getenv("DAYTRACK_JWT_SECRET")
	if len(strings.TrimSpace(secret)) < 32 {
		return nil, fmt.Errorf("DAYTRACK_JWT_SECRET must be at least 32 characters (generate one with: openssl rand -hex 32)")
	}
	c.JWTSecret = []byte(secret)

	loc, err := time.LoadLocation(c.TimezoneName)
	if err != nil {
		return nil, fmt.Errorf("DAYTRACK_TZ %q: %w", c.TimezoneName, err)
	}
	c.Timezone = loc

	c.TokenTTL = envDuration("DAYTRACK_TOKEN_TTL", 30*24*time.Hour)
	c.SchedulerTick = envDuration("DAYTRACK_SCHEDULER_TICK", time.Minute)
	c.MissedGrace = envDuration("DAYTRACK_MISSED_GRACE", 60*time.Minute)
	c.StreakThreshold = envFloat("DAYTRACK_STREAK_THRESHOLD", 0.8)

	if c.DailySummaryAt != "" {
		if _, err := time.Parse("15:04", c.DailySummaryAt); err != nil {
			return nil, fmt.Errorf("DAYTRACK_DAILY_SUMMARY_AT %q: want HH:MM", c.DailySummaryAt)
		}
	}
	return c, nil
}

// NotifyConfigured reports whether at least one notification channel is set up.
func (c *Config) NotifyConfigured() bool {
	return c.NtfyURL != "" || (c.TelegramToken != "" && c.TelegramChat != "") || c.WebhookURL != ""
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func envFloat(key string, def float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 || f > 1 {
		return def
	}
	return f
}

func envDuration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return def
	}
	return d
}
