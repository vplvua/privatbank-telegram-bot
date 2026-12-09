package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Upstash stores State in Upstash Redis through its REST API.
type Upstash struct {
	URL   string // KV_REST_API_URL
	Token string // KV_REST_API_TOKEN
	HTTP  *http.Client
}

// NewUpstash returns a store with a 15s HTTP timeout.
func NewUpstash(url, token string) *Upstash {
	return &Upstash{URL: url, Token: token, HTTP: &http.Client{Timeout: 15 * time.Second}}
}

type upstashResponse struct {
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
}

// Load implements Store.
func (u *Upstash) Load(ctx context.Context) (*State, error) {
	res, err := u.command(ctx, "GET", Key)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || string(res) == "null" {
		return nil, nil
	}
	// The value is a JSON string holding the serialized state.
	var raw string
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil, fmt.Errorf("upstash GET: unexpected result type: %w", err)
	}
	var s State
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, fmt.Errorf("upstash GET: decode state: %w", err)
	}
	return &s, nil
}

// Save implements Store.
func (u *Upstash) Save(ctx context.Context, s State) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	res, err := u.command(ctx, "SET", Key, string(b))
	if err != nil {
		return err
	}
	if string(res) != `"OK"` {
		return fmt.Errorf("upstash SET: unexpected result %s", res)
	}
	return nil
}

// command sends one Redis command as a JSON array to the REST root endpoint.
func (u *Upstash) command(ctx context.Context, args ...string) (json.RawMessage, error) {
	body, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.URL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("upstash %s: build request: %w", args[0], err)
	}
	req.Header.Set("Authorization", "Bearer "+u.Token)
	req.Header.Set("Content-Type", "application/json")

	res, err := u.HTTP.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("upstash %s: %w", args[0], err)
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("upstash %s: read response: %w", args[0], err)
	}
	var data upstashResponse
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("upstash %s: HTTP %d: invalid response", args[0], res.StatusCode)
	}
	if data.Error != "" {
		return nil, fmt.Errorf("upstash %s: HTTP %d: %s", args[0], res.StatusCode, data.Error)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstash %s: HTTP %d", args[0], res.StatusCode)
	}
	return data.Result, nil
}
