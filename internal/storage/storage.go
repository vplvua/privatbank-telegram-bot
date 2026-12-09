// Package storage persists the bot state between passes.
//
// The state format is shared with the previous TypeScript version
// (@upstash/redis set/get of a JSON object), so both versions can read
// what the other wrote.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Key is the Redis key holding the state.
const Key = "last_processed_txns"

// jsTimeLayout matches JavaScript Date.prototype.toISOString().
const jsTimeLayout = "2006-01-02T15:04:05.000Z"

// KeyEntry is one processed transaction key (REF+REFN) and when it was stored.
type KeyEntry struct {
	Key     string
	AddedAt time.Time
}

// State is everything persisted between passes.
type State struct {
	ProcessedKeys   []KeyEntry
	CheckedAt       time.Time
	LastHeartbeatAt *time.Time
	// NotifiedSinceHeartbeat counts transaction notifications sent since the
	// last heartbeat. Added in the Go version; the TS version ignores it.
	NotifiedSinceHeartbeat int
}

// Store loads and saves State.
type Store interface {
	// Load returns nil, nil when no state exists yet (cold start).
	Load(ctx context.Context) (*State, error)
	Save(ctx context.Context, s State) error
}

// ErrLegacyFormat is returned for the pre-48h-window format
// (processedKeys as string[]), which the Go version does not migrate.
var ErrLegacyFormat = errors.New("state uses legacy processedKeys string[] format")

type wireEntry struct {
	Key     string `json:"key"`
	AddedAt string `json:"addedAt"`
}

type wireState struct {
	ProcessedKeys          []json.RawMessage `json:"processedKeys"`
	CheckedAt              string            `json:"checkedAt"`
	LastHeartbeatAt        string            `json:"lastHeartbeatAt,omitempty"`
	NotifiedSinceHeartbeat int               `json:"notifiedSinceHeartbeat,omitempty"`
}

func formatTime(t time.Time) string { return t.UTC().Format(jsTimeLayout) }

func parseTime(field, s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("state field %s: invalid time %q", field, s)
	}
	return t, nil
}

// MarshalJSON writes the TS-compatible format.
func (s State) MarshalJSON() ([]byte, error) {
	w := wireState{
		ProcessedKeys:          make([]json.RawMessage, 0, len(s.ProcessedKeys)),
		CheckedAt:              formatTime(s.CheckedAt),
		NotifiedSinceHeartbeat: s.NotifiedSinceHeartbeat,
	}
	for _, e := range s.ProcessedKeys {
		b, err := json.Marshal(wireEntry{Key: e.Key, AddedAt: formatTime(e.AddedAt)})
		if err != nil {
			return nil, err
		}
		w.ProcessedKeys = append(w.ProcessedKeys, b)
	}
	if s.LastHeartbeatAt != nil {
		w.LastHeartbeatAt = formatTime(*s.LastHeartbeatAt)
	}
	return json.Marshal(w)
}

// UnmarshalJSON reads the TS-compatible format.
func (s *State) UnmarshalJSON(b []byte) error {
	var w wireState
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	out := State{NotifiedSinceHeartbeat: w.NotifiedSinceHeartbeat}

	var err error
	if out.CheckedAt, err = parseTime("checkedAt", w.CheckedAt); err != nil {
		return err
	}
	if w.LastHeartbeatAt != "" {
		t, err := parseTime("lastHeartbeatAt", w.LastHeartbeatAt)
		if err != nil {
			return err
		}
		out.LastHeartbeatAt = &t
	}
	for _, raw := range w.ProcessedKeys {
		var legacy string
		if json.Unmarshal(raw, &legacy) == nil {
			return ErrLegacyFormat
		}
		var e wireEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			return fmt.Errorf("state field processedKeys: %w", err)
		}
		t, err := parseTime("processedKeys.addedAt", e.AddedAt)
		if err != nil {
			return err
		}
		out.ProcessedKeys = append(out.ProcessedKeys, KeyEntry{Key: e.Key, AddedAt: t})
	}
	*s = out
	return nil
}

// DryRunStore reads from the wrapped store but never writes.
type DryRunStore struct {
	Store
	Log *slog.Logger
}

// Save logs a summary instead of writing.
func (d DryRunStore) Save(_ context.Context, s State) error {
	d.Log.Info("dry run: state not saved",
		"processed_keys", len(s.ProcessedKeys),
		"checked_at", formatTime(s.CheckedAt),
		"notified_since_heartbeat", s.NotifiedSinceHeartbeat)
	return nil
}
