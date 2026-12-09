// Package config loads and validates the bot configuration from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds everything one bot pass needs.
type Config struct {
	PrivatBankToken   string
	PrivatBankAccount string
	TelegramBotToken  string
	TelegramChatID    string
	KVRestAPIURL      string
	KVRestAPIToken    string
	DryRun            bool
}

// Load reads the configuration using getenv (os.Getenv when nil).
// It reports all missing variables at once.
func Load(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	var missing []string
	req := func(name string) string {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			missing = append(missing, name)
		}
		return v
	}

	cfg := Config{
		PrivatBankToken:   req("PRIVATBANK_TOKEN"),
		PrivatBankAccount: req("PRIVATBANK_ACCOUNT"),
		TelegramBotToken:  req("TELEGRAM_BOT_TOKEN"),
		TelegramChatID:    req("TELEGRAM_CHAT_ID"),
		KVRestAPIURL:      strings.TrimRight(req("KV_REST_API_URL"), "/"),
		KVRestAPIToken:    req("KV_REST_API_TOKEN"),
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	if raw := strings.TrimSpace(getenv("DRY_RUN")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("invalid DRY_RUN value %q: want true or false", raw)
		}
		cfg.DryRun = v
	}

	if !strings.HasPrefix(cfg.KVRestAPIURL, "https://") && !strings.HasPrefix(cfg.KVRestAPIURL, "http://") {
		return Config{}, fmt.Errorf("KV_REST_API_URL must be an http(s) URL")
	}

	return cfg, nil
}
