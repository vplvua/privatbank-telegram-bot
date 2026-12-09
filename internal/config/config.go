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
	// StateFile, when set, stores state in this JSON file (e.g. on a Railway
	// volume). Upstash variables are then optional and, if present, are only
	// used to seed the file on its first run.
	StateFile      string
	KVRestAPIURL   string
	KVRestAPIToken string
	DryRun         bool
}

// HasUpstash reports whether Upstash credentials are configured.
func (c Config) HasUpstash() bool { return c.KVRestAPIURL != "" && c.KVRestAPIToken != "" }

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

	opt := func(name string) string { return strings.TrimSpace(getenv(name)) }

	cfg := Config{
		PrivatBankToken:   req("PRIVATBANK_TOKEN"),
		PrivatBankAccount: req("PRIVATBANK_ACCOUNT"),
		TelegramBotToken:  req("TELEGRAM_BOT_TOKEN"),
		TelegramChatID:    req("TELEGRAM_CHAT_ID"),
		StateFile:         opt("STATE_FILE"),
	}
	if cfg.StateFile == "" {
		cfg.KVRestAPIURL = req("KV_REST_API_URL")
		cfg.KVRestAPIToken = req("KV_REST_API_TOKEN")
	} else {
		cfg.KVRestAPIURL = opt("KV_REST_API_URL")
		cfg.KVRestAPIToken = opt("KV_REST_API_TOKEN")
		if (cfg.KVRestAPIURL == "") != (cfg.KVRestAPIToken == "") {
			return Config{}, fmt.Errorf("set both KV_REST_API_URL and KV_REST_API_TOKEN (to seed STATE_FILE) or neither")
		}
	}
	cfg.KVRestAPIURL = strings.TrimRight(cfg.KVRestAPIURL, "/")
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

	if cfg.KVRestAPIURL != "" && !strings.HasPrefix(cfg.KVRestAPIURL, "https://") && !strings.HasPrefix(cfg.KVRestAPIURL, "http://") {
		return Config{}, fmt.Errorf("KV_REST_API_URL must be an http(s) URL")
	}

	return cfg, nil
}
