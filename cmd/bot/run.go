package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/vplvua/privatbank-telegram-bot/internal/privatbank"
	"github.com/vplvua/privatbank-telegram-bot/internal/storage"
	"github.com/vplvua/privatbank-telegram-bot/internal/telegram"
)

const (
	// keyTTL keeps processed keys long enough to survive the bank's
	// operating day switch, when interim may still return yesterday's rows.
	keyTTL = 48 * time.Hour
	// heartbeatEvery is the minimum gap between "bot alive" messages.
	heartbeatEvery = 24 * time.Hour
)

// bank is the subset of the PrivatBank client used by a pass.
type bank interface {
	Ready(ctx context.Context) (ok bool, reason string, err error)
	Interim(ctx context.Context) ([]privatbank.Transaction, error)
}

type deps struct {
	Bank   bank
	Store  storage.Store
	Sender telegram.Sender
	Now    func() time.Time
	Log    *slog.Logger
}

// errDelivery marks a pass that finished and saved state but could not
// deliver every message. It makes the process exit non-zero.
var errDelivery = errors.New("some telegram messages were not delivered")

// run performs one poll → dedupe → notify → persist pass.
func run(ctx context.Context, d deps) error {
	log := d.Log
	now := d.Now().UTC()

	ok, reason, err := d.Bank.Ready(ctx)
	if err != nil {
		return err
	}
	if !ok {
		log.Info("privatbank not ready, skipping pass", "reason", reason)
		return nil
	}

	txns, err := d.Bank.Interim(ctx)
	if err != nil {
		return err
	}
	log.Info("fetched confirmed transactions", "count", len(txns))

	state, err := d.Store.Load(ctx)
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}

	if state == nil {
		entries := make([]storage.KeyEntry, 0, len(txns))
		for _, t := range txns {
			entries = append(entries, storage.KeyEntry{Key: privatbank.TxnKey(t), AddedAt: now})
		}
		if err := d.Store.Save(ctx, storage.State{ProcessedKeys: entries, CheckedAt: now}); err != nil {
			return fmt.Errorf("save state: %w", err)
		}
		log.Info("cold start: saved current keys without sending", "keys", len(entries))
		return nil
	}

	cutoff := now.Add(-keyTTL)
	known := make(map[string]bool, len(state.ProcessedKeys))
	keys := make([]storage.KeyEntry, 0, len(state.ProcessedKeys)+len(txns))
	for _, e := range state.ProcessedKeys {
		if e.AddedAt.After(cutoff) && !known[e.Key] {
			known[e.Key] = true
			keys = append(keys, e)
		}
	}

	var fresh []privatbank.Transaction
	for _, t := range txns {
		k := privatbank.TxnKey(t)
		if !known[k] {
			known[k] = true // guards against the same key twice in one response
			fresh = append(fresh, t)
		}
	}
	log.Info("deduplicated", "new", len(fresh), "known_keys", len(keys), "expired_keys", len(state.ProcessedKeys)-len(keys))

	// Only keys of delivered (or permanently undeliverable) transactions are
	// stored, so a transient Telegram failure is retried on the next pass.
	sent, dropped := 0, 0
	telegramDown := false
	for _, t := range fresh {
		key := privatbank.TxnKey(t)
		delivered, err := deliver(ctx, d.Sender, log, t)
		if err != nil && !telegram.IsPermanent(err) {
			log.Error("telegram unavailable, will retry on next pass", "key", key, "error", err)
			telegramDown = true
			break
		}
		if delivered {
			sent++
		} else {
			dropped++
			log.Error("transaction could not be delivered even as plain text, marking as processed", "key", key, "error", err)
		}
		keys = append(keys, storage.KeyEntry{Key: key, AddedAt: now})
	}

	next := storage.State{
		ProcessedKeys:          keys,
		CheckedAt:              now,
		LastHeartbeatAt:        state.LastHeartbeatAt,
		NotifiedSinceHeartbeat: state.NotifiedSinceHeartbeat + sent,
	}

	heartbeatFailed := false
	if !telegramDown && (state.LastHeartbeatAt == nil || now.Sub(*state.LastHeartbeatAt) >= heartbeatEvery) {
		msg := telegram.Message{Text: telegram.FormatHeartbeat(now, next.NotifiedSinceHeartbeat), HTML: true}
		if err := d.Sender.Send(ctx, msg); err != nil {
			heartbeatFailed = true
			log.Error("heartbeat not sent, will retry on next pass", "error", err)
		} else {
			hb := now
			next.LastHeartbeatAt = &hb
			next.NotifiedSinceHeartbeat = 0
			log.Info("heartbeat sent")
		}
	}

	if err := d.Store.Save(ctx, next); err != nil {
		return fmt.Errorf("save state: %w", err)
	}

	pending := len(fresh) - sent - dropped
	log.Info("pass done", "new", len(fresh), "sent", sent, "dropped", dropped, "pending", pending)
	if pending > 0 || dropped > 0 || heartbeatFailed {
		return errDelivery
	}
	return nil
}

// deliver sends a transaction notification. On a permanent error with HTML
// (e.g. an entity Telegram cannot parse) it retries once as plain text.
// delivered=false with a permanent error means retrying cannot help.
func deliver(ctx context.Context, s telegram.Sender, log *slog.Logger, t privatbank.Transaction) (delivered bool, err error) {
	text := telegram.FormatTransaction(t)
	err = s.Send(ctx, telegram.Message{Text: text, HTML: true})
	if err == nil {
		return true, nil
	}
	if !telegram.IsPermanent(err) {
		return false, err
	}
	log.Warn("telegram rejected HTML message, retrying as plain text", "key", privatbank.TxnKey(t), "error", err)
	if err = s.Send(ctx, telegram.Message{Text: telegram.StripHTML(text)}); err == nil {
		return true, nil
	}
	return false, err
}
