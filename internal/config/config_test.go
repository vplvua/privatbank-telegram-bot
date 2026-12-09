package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func full() map[string]string {
	return map[string]string{
		"PRIVATBANK_TOKEN":   "pb",
		"PRIVATBANK_ACCOUNT": "UA00",
		"TELEGRAM_BOT_TOKEN": "tg",
		"TELEGRAM_CHAT_ID":   "1",
		"KV_REST_API_URL":    "https://example.upstash.io/",
		"KV_REST_API_TOKEN":  "kv",
	}
}

func TestLoadOK(t *testing.T) {
	m := full()
	m["DRY_RUN"] = "true"
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DryRun {
		t.Error("DryRun = false, want true")
	}
	if cfg.KVRestAPIURL != "https://example.upstash.io" {
		t.Errorf("trailing slash not trimmed: %q", cfg.KVRestAPIURL)
	}
}

func TestLoadReportsAllMissing(t *testing.T) {
	_, err := Load(env(map[string]string{"PRIVATBANK_TOKEN": "x"}))
	if err == nil {
		t.Fatal("want error")
	}
	for _, name := range []string{"PRIVATBANK_ACCOUNT", "TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID", "KV_REST_API_URL", "KV_REST_API_TOKEN"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not mention %s", err, name)
		}
	}
	if strings.Contains(err.Error(), "PRIVATBANK_TOKEN") {
		t.Errorf("error mentions a variable that is set: %q", err)
	}
}

func TestLoadBadDryRun(t *testing.T) {
	m := full()
	m["DRY_RUN"] = "maybe"
	if _, err := Load(env(m)); err == nil {
		t.Fatal("want error for invalid DRY_RUN")
	}
}

func TestLoadStateFileWithoutUpstash(t *testing.T) {
	m := full()
	delete(m, "KV_REST_API_URL")
	delete(m, "KV_REST_API_TOKEN")
	m["STATE_FILE"] = "/data/state.json"
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StateFile != "/data/state.json" || cfg.HasUpstash() {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadStateFileWithSeed(t *testing.T) {
	m := full()
	m["STATE_FILE"] = "/data/state.json"
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.HasUpstash() {
		t.Error("want Upstash seed configured")
	}
}

func TestLoadStateFileHalfUpstash(t *testing.T) {
	m := full()
	delete(m, "KV_REST_API_TOKEN")
	m["STATE_FILE"] = "/data/state.json"
	if _, err := Load(env(m)); err == nil {
		t.Fatal("want error for half-configured Upstash")
	}
}
