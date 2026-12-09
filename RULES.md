# Repository Rules

This file is a compact, portable rule set for AI coding assistants working in this repository. Treat it as an operational summary, not as a replacement for the source-of-truth documents in `docs/`.

## Product Scope

- v1 is intentionally narrow: one user, one FOP account, no UI, no analytics, no bot commands, and no multi-account support.
- The product goal is reliable Telegram notifications for new PrivatBank transactions within 5 minutes.
- The bot must not send duplicate notifications and must not miss transactions during normal operation.

## Architecture Rules

- The app is a Go binary run as a Railway Cron Service (`*/5 * * * *`, UTC); each run does one pass and exits.
- The entrypoint is `cmd/bot/main.go`; the pass orchestration is `cmd/bot/run.go`.
- Keep integration packages in `internal/`:
  - `internal/privatbank` for PrivatBank API access
  - `internal/telegram` for Telegram delivery and message formatting
  - `internal/storage` for persistence (`Store` interface)
  - `internal/config` for environment configuration
- Keep side effects in `cmd/bot`; `internal/*` packages should stay as focused clients/helpers.
- Standard library only unless there is a strong, discussed reason.

## Transaction Processing Rules

- Poll PrivatBank on a fixed 5-minute schedule.
- Prefer the interim statements flow as the primary transaction source unless project docs are updated.
- On first run, initialize state from the current snapshot and do not notify historical transactions.
- Deduplicate transactions using the official composite key `REF + REFN`; keep keys for 48 hours.
- Store a key only after its notification was delivered, so transient Telegram failures are retried.
- Only notify for real posted transactions: `PR_PR == "r" && FL_REAL == "r"`.
- Telegram messages should distinguish incoming vs outgoing transactions and include amount, currency, description/purpose, and transaction timestamp. HTML-escape bank-provided text.
- Preserve heartbeat/"bot alive" behavior if it already exists or is introduced from the documented scope.

## Storage Rules

- Persistent state for v1 is abstracted behind `storage.Store`.
- The current storage target is a JSON file on a Railway Volume (`STATE_FILE`); Upstash Redis is legacy. Do not couple business logic directly to a specific backend.
- When changing storage internals, preserve the external storage contract and migration simplicity. The `last_processed_txns` JSON format is shared with the previous TS version.

## Security Rules

- Never commit `.env.local`, tokens, chat IDs, IBANs, or full account identifiers.
- Do not print secrets into logs, errors, screenshots, test fixtures, or docs.
- When adding logs, prefer operational metadata over raw API payloads.

## Documentation Rules

- Use `docs/` as the source of truth for product and architecture decisions:
  - `docs/PRD-privatbank-telegram-bot.md`
  - `docs/ADR-privatbank-telegram-bot.md`
  - `docs/privatbank-api-reference.md`
- If implementation diverges from documented behavior, update docs or explicitly call out the mismatch.
- Do not invent Railway behavior from memory; check the official docs.

## Coding Rules

- Standard Go style: `gofmt`, `go vet` clean.
- HTTP calls use contexts and clients with timeouts; logs are JSON via `log/slog`.
- Avoid unnecessary abstractions; this project is intentionally small.

## Verification Rules

- Minimum verification for meaningful changes is `make lint test`.
- Run `make docker-build` when the Dockerfile or build changes.
- Prioritize tests for deduplication, formatting, delivery failures and storage format.

## Change Discipline

- Preserve the polling, deduplication, and first-run invariants unless the product docs are intentionally changed.
- Prefer small, local changes over broad refactors.
- When in doubt, optimize for reliability and debuggability over cleverness.
