// Package telegram sends bot messages via the Telegram Bot API and formats
// notification texts.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"
)

// DefaultBaseURL is the Telegram Bot API endpoint.
const DefaultBaseURL = "https://api.telegram.org"

// Message is one outgoing message. HTML selects parse_mode=HTML.
type Message struct {
	Text string
	HTML bool
}

// Sender delivers messages. Implemented by Client and DryRunSender.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// APIError is a non-OK answer from the Bot API.
type APIError struct {
	Status      int
	Description string
	RetryAfter  int
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("telegram API error: HTTP %d: %s", e.Status, e.Description)
	if e.RetryAfter > 0 {
		s += fmt.Sprintf(" (retry after %ds)", e.RetryAfter)
	}
	return s
}

// Permanent reports whether retrying the same request cannot help:
// any 4xx except 429 Too Many Requests.
func (e *APIError) Permanent() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusTooManyRequests
}

// IsPermanent reports whether err is a permanent Telegram API error.
// Network errors, timeouts, 5xx and 429 are transient.
func IsPermanent(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Permanent()
}

// Client sends messages to a single chat.
type Client struct {
	BaseURL string
	Token   string
	ChatID  string
	HTTP    *http.Client
}

// New returns a client with a 30s HTTP timeout.
func New(token, chatID string) *Client {
	return &Client{
		BaseURL: DefaultBaseURL,
		Token:   token,
		ChatID:  chatID,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

type sendMessageRequest struct {
	ChatID    string `json:"chat_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode,omitempty"`
}

type apiResponse struct {
	OK          bool   `json:"ok"`
	Description string `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// Send posts the message with sendMessage. Errors never contain the bot token.
func (c *Client) Send(ctx context.Context, m Message) error {
	body := sendMessageRequest{ChatID: c.ChatID, Text: m.Text}
	if m.HTML {
		body.ParseMode = "HTML"
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}

	endpoint := c.BaseURL + "/bot" + c.Token + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("telegram: build request failed")
	}
	req.Header.Set("Content-Type", "application/json")

	res, err := c.HTTP.Do(req)
	if err != nil {
		// *url.Error embeds the URL, which contains the bot token.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("telegram: request failed: %w", err)
	}
	defer res.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var data apiResponse
	_ = json.Unmarshal(raw, &data)
	if res.StatusCode == http.StatusOK && data.OK {
		return nil
	}
	status := res.StatusCode
	if status == http.StatusOK {
		status = http.StatusInternalServerError // ok=false with 200 should not happen; treat as transient
	}
	return &APIError{Status: status, Description: data.Description, RetryAfter: data.Parameters.RetryAfter}
}

// DryRunSender logs messages instead of sending them.
type DryRunSender struct {
	Log *slog.Logger
}

// Send logs the message text.
func (d DryRunSender) Send(_ context.Context, m Message) error {
	d.Log.Info("dry run: telegram message not sent", "html", m.HTML, "text", m.Text)
	return nil
}
