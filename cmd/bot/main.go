// Command bot runs one PrivatBank → Telegram notification pass and exits.
// It is meant to be started by a scheduler (Railway Cron, */5 * * * *).
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/vplvua/privatbank-telegram-bot/internal/config"
	"github.com/vplvua/privatbank-telegram-bot/internal/privatbank"
	"github.com/vplvua/privatbank-telegram-bot/internal/storage"
	"github.com/vplvua/privatbank-telegram-bot/internal/telegram"
)

// passTimeout bounds the whole pass, including all HTTP calls.
const passTimeout = 2 * time.Minute

func main() {
	os.Exit(realMain())
}

func realMain() int {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load(nil)
	if err != nil {
		log.Error("invalid configuration", "error", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, passTimeout)
	defer cancel()

	d := deps{
		Bank:   privatbank.New(cfg.PrivatBankToken, cfg.PrivatBankAccount),
		Store:  newStore(cfg, log),
		Sender: telegram.New(cfg.TelegramBotToken, cfg.TelegramChatID),
		Now:    time.Now,
		Log:    log,
	}
	if cfg.DryRun {
		log = log.With("dry_run", true)
		d.Log = log
		d.Store = storage.DryRunStore{Store: d.Store, Log: log}
		d.Sender = telegram.DryRunSender{Log: log}
	}

	start := time.Now()
	if err := run(ctx, d); err != nil {
		log.Error("pass failed", "error", err, "duration_ms", time.Since(start).Milliseconds())
		return 1
	}
	log.Info("pass finished", "duration_ms", time.Since(start).Milliseconds())
	return 0
}

// newStore picks the state backend: a file when STATE_FILE is set (seeded
// once from Upstash if its credentials are also present), else Upstash.
func newStore(cfg config.Config, log *slog.Logger) storage.Store {
	if cfg.StateFile == "" {
		log.Info("state backend", "type", "upstash")
		return storage.NewUpstash(cfg.KVRestAPIURL, cfg.KVRestAPIToken)
	}
	file := storage.NewFile(cfg.StateFile)
	if !cfg.HasUpstash() {
		log.Info("state backend", "type", "file", "path", cfg.StateFile)
		return file
	}
	log.Info("state backend", "type", "file", "path", cfg.StateFile, "seed", "upstash")
	return storage.Seeded{Primary: file, Seed: storage.NewUpstash(cfg.KVRestAPIURL, cfg.KVRestAPIToken), Log: log}
}
