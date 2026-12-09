# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What This Is

A single-user Telegram bot that polls PrivatBank's business API every 5 minutes for new FOP (sole proprietor) account transactions and sends formatted notifications. It is a Go binary in a distroless Docker image, run as a **Railway Cron Service** (`*/5 * * * *`, UTC): each run does one pass and exits. State is a JSON file on a Railway Volume (`STATE_FILE`); Upstash Redis is kept only as a legacy backend and a one-time seed for the migration.

## Commands

- `make test` — `go test ./...`
- `make lint` — `go vet ./...` + `gofmt -l` check
- `make run` — one pass with env from `.env` (`make run ENV_FILE=.env.local`); set `DRY_RUN=true` to avoid sending and writing
- `make docker-build` / `make docker-run`
- Minimum verification before a PR: `make lint test`

## Architecture

```
Railway Cron (*/5, UTC) → container starts → one pass → exit code
  cmd/bot/main.go          config, wiring, 2-min pass deadline, exit code (0 ok/skip, 1 error, 2 bad config)
  cmd/bot/run.go           orchestration: ready? → interim → dedupe → notify → heartbeat → persist
  internal/config          env loading/validation
  internal/privatbank      PrivatBank API client (settings + interim with followId pagination)
  internal/telegram        Bot API client, message formatting, HTML escaping, DryRunSender
  internal/storage         Store interface, File (volume) + Upstash REST implementations, Seeded, DryRunStore
```

**Data flow:** check `/api/statements/settings` (`status=SUCCESS`, `phase=WRK`, `work_balance!=Y`, else skip with exit 0) → fetch the interim statement (whole current operating day, all pages) → keep `PR_PR=="r" && FL_REAL=="r"` → dedupe by `REF+REFN` against stored keys (kept 48h) → send new ones → heartbeat if ≥24h since the last one → save state.

**Storage model:** one JSON document `{ processedKeys: [{key, addedAt}], checkedAt, lastHeartbeatAt?, notifiedSinceHeartbeat? }` with JS `toISOString()` timestamps — the same format as the Redis key `last_processed_txns` of the old TS version. Backend selection (`cmd/bot/main.go` `newStore`):
- `STATE_FILE` set → file store (atomic temp+fsync+rename). `Load` fails if the directory is missing (volume not mounted) or not writable, so the bot never silently cold-starts or re-sends.
- `STATE_FILE` + `KV_REST_API_*` → file store seeded once from Upstash while the file does not exist yet (migration without cold start).
- only `KV_REST_API_*` → Upstash (legacy).

## Key Design Decisions

- **No sliding time window:** interim returns the whole current operating day; duplicates are prevented by the 48h key window, which survives the operating-day switch.
- **Only delivered keys are stored.** A transient Telegram failure (network, 5xx, 429) stops sending for this pass, saves what was delivered and exits non-zero; the rest is retried next pass. A permanent 4xx is retried once as plain text, then the key is marked processed (logged) to avoid an endless loop.
- **Cold start** (no state): store current keys, send nothing.
- **Heartbeat** is rolling (≥24h since the last one), not clock-based; it reports notifications sent since the previous heartbeat.
- **Standard library only.** No third-party Go modules without a strong reason.
- Bank-provided text is HTML-escaped (`&`, `<`, `>`) before sending with `parse_mode=HTML`.
- Secrets never appear in logs or errors (`*url.Error` is unwrapped because Telegram URLs contain the token).
- Railway settings live in the dashboard, not in `railway.json` (Railway Config as Code is deprecated for new services). See README.
- Docs: `docs/privatbank-api-reference.md`, `docs/PRD-*.md`, `docs/ADR-*.md` (ADR-008 covers the Go/Railway move).

## Environment Variables

```
PRIVATBANK_TOKEN, PRIVATBANK_ACCOUNT — bank API credentials
TELEGRAM_BOT_TOKEN, TELEGRAM_CHAT_ID — delivery target
STATE_FILE                           — state file path, e.g. /data/state.json on the Railway volume
KV_REST_API_URL, KV_REST_API_TOKEN   — Upstash Redis REST (legacy backend / one-time seed; optional with STATE_FILE)
DRY_RUN                              — optional; true = log messages, never write state
```

Local secrets go in `.env` / `.env.local` (never committed); `.env.example` lists the names.

## Coding Conventions

- `gofmt`, `go vet` clean; small packages under `internal/`, orchestration only in `cmd/bot`
- Tests next to code (`*_test.go`), HTTP clients tested with `httptest.Server`, fixtures in `testdata/`
- Commit style: `feat: ...`, `fix: ...`, `chore: ...`, `docs: ...` (short imperative subject)
