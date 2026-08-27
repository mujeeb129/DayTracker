// Package notify delivers reminders over whichever channels are configured.
//
// Every channel is optional; with none set up the app still works, it just goes
// quiet. Channels are tried in order and the first success wins, so ntfy can be
// the primary with a webhook as backup.
package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/darkraken007/daytrack/internal/config"
)

// Priority hints urgency to channels that support it.
type Priority string

// Supported priorities.
const (
	PriorityLow    Priority = "low"
	PriorityNormal Priority = "default"
	PriorityHigh   Priority = "high"
)

// Message is one notification to deliver.
type Message struct {
	Title    string
	Body     string
	Priority Priority
	Tags     []string
	// URL the notification should deep-link back to, when the channel supports it.
	ClickURL string
}

// Channel is a single delivery mechanism.
type Channel interface {
	Name() string
	Send(ctx context.Context, m Message) error
}

// Notifier fans a message out to the configured channels.
type Notifier struct {
	channels []Channel
	client   *http.Client
}

// New builds a Notifier from config. It returns a Notifier with zero channels
// when nothing is configured — Send then reports ErrNoChannels.
func New(cfg *config.Config) *Notifier {
	client := &http.Client{Timeout: 10 * time.Second}
	n := &Notifier{client: client}

	if cfg.NtfyURL != "" {
		n.channels = append(n.channels, &ntfyChannel{
			url: strings.TrimRight(cfg.NtfyURL, "/"), token: cfg.NtfyToken, client: client,
		})
	}
	if cfg.TelegramToken != "" && cfg.TelegramChat != "" {
		n.channels = append(n.channels, &telegramChannel{
			token: cfg.TelegramToken, chatID: cfg.TelegramChat, client: client,
		})
	}
	if cfg.WebhookURL != "" {
		n.channels = append(n.channels, &webhookChannel{url: cfg.WebhookURL, client: client})
	}
	return n
}

// ErrNoChannels is returned when no delivery channel is configured.
var ErrNoChannels = errors.New("no notification channel configured")

// Channels lists the configured channel names.
func (n *Notifier) Channels() []string {
	out := make([]string, 0, len(n.channels))
	for _, c := range n.channels {
		out = append(out, c.Name())
	}
	return out
}

// Enabled reports whether any channel is configured.
func (n *Notifier) Enabled() bool { return len(n.channels) > 0 }

// Send delivers m over the first channel that accepts it. The returned string
// names the channel that succeeded, for the notification log.
func (n *Notifier) Send(ctx context.Context, m Message) (string, error) {
	if len(n.channels) == 0 {
		return "", ErrNoChannels
	}
	if m.Priority == "" {
		m.Priority = PriorityNormal
	}
	var errs []string
	for _, c := range n.channels {
		if err := c.Send(ctx, m); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", c.Name(), err))
			continue
		}
		return c.Name(), nil
	}
	return "", errors.New(strings.Join(errs, "; "))
}

// drain reads and discards a response body so the connection can be reused.
func drain(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	_ = resp.Body.Close()
}
