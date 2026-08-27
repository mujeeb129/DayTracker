package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ---------------------------------------------------------------- ntfy

type ntfyChannel struct {
	url    string // full topic URL, e.g. http://ntfy.turtlehs1:80/daytrack
	token  string
	client *http.Client
}

func (c *ntfyChannel) Name() string { return "ntfy" }

func (c *ntfyChannel) Send(ctx context.Context, m Message) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, strings.NewReader(m.Body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", sanitizeHeader(m.Title))
	req.Header.Set("Priority", string(m.Priority))
	if len(m.Tags) > 0 {
		req.Header.Set("Tags", sanitizeHeader(strings.Join(m.Tags, ",")))
	}
	if m.ClickURL != "" {
		req.Header.Set("Click", m.ClickURL)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode >= 300 {
		return httpError(resp)
	}
	return nil
}

// ------------------------------------------------------------ Telegram

type telegramChannel struct {
	token  string
	chatID string
	client *http.Client
}

func (c *telegramChannel) Name() string { return "telegram" }

func (c *telegramChannel) Send(ctx context.Context, m Message) error {
	text := m.Title
	if m.Body != "" {
		text += "\n" + m.Body
	}
	payload, err := json.Marshal(map[string]any{
		"chat_id":                  c.chatID,
		"text":                     text,
		"disable_web_page_preview": true,
	})
	if err != nil {
		return err
	}
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", c.token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode >= 300 {
		return httpError(resp)
	}
	return nil
}

// ------------------------------------------------------------- webhook

type webhookChannel struct {
	url    string
	client *http.Client
}

func (c *webhookChannel) Name() string { return "webhook" }

func (c *webhookChannel) Send(ctx context.Context, m Message) error {
	payload, err := json.Marshal(map[string]any{
		"title":     m.Title,
		"body":      m.Body,
		"priority":  string(m.Priority),
		"tags":      m.Tags,
		"click_url": m.ClickURL,
		"sent_at":   time.Now().UTC().Format(time.RFC3339),
		"source":    "daytrack",
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode >= 300 {
		return httpError(resp)
	}
	return nil
}

// ------------------------------------------------------------- helpers

func httpError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	return fmt.Errorf("http %d: %s", resp.StatusCode, msg)
}

// sanitizeHeader strips characters that are illegal in HTTP header values so a
// title with a newline in it cannot inject headers.
func sanitizeHeader(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r < 0x20 {
			return ' '
		}
		return r
	}, s)
	if len(s) > 200 {
		s = s[:200]
	}
	return strings.TrimSpace(s)
}
