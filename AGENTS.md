# Repository Guidelines

## Project Structure & Module Organization
A Go module (`github.com/vplvua/privatbank-telegram-bot`) built into one binary that runs a single pass and exits; Railway Cron starts it every 5 minutes.
- `cmd/bot/main.go` — config, wiring, deadline, exit code; `cmd/bot/run.go` — the pass orchestration.
- `internal/privatbank` — bank client; `internal/telegram` — Bot API client and formatting; `internal/storage` — `Store` interface, file (Railway volume) and Upstash REST implementations; `internal/config` — env.
- `Dockerfile` (multi-stage, distroless), `Makefile`, `.env.example`.
- Product and architecture decisions live in `docs/` (`PRD`, `ADR`, API notes).

## Project Invariants
- v1 scope is intentionally narrow: one user, one FOP account, no UI, no bot commands, no analytics, and no multi-account support.
- The bot polls PrivatBank on a fixed 5-minute schedule (Railway Cron `*/5 * * * *`); one run = one pass, then exit.
- Use the PrivatBank interim statements flow as the primary polling mechanism unless the docs are explicitly revised.
- On first run, initialize state from the current snapshot and do not send historical transactions retroactively.
- Deduplicate transactions using the official composite key `REF + REFN`; keep keys for 48 hours.
- Treat only real posted transactions as eligible notifications: `PR_PR == "r" && FL_REAL == "r"`.
- Persist a key only after its notification was delivered (or is permanently undeliverable), so transient failures are retried.
- Persistent state lives behind `storage.Store` and must remain swappable; the current target is a JSON file on a Railway Volume (`STATE_FILE`); Upstash is legacy and used only to seed the file. Keep the JSON format identical to the old `last_processed_txns` Redis value.
- Telegram messages distinguish incoming vs outgoing transactions and include amount, currency, counterparty, purpose, and timestamp; bank text is HTML-escaped.
- Heartbeat/"bot alive" reporting is part of the documented product scope and must be preserved.
- When implementation details are unclear, prefer the files in `docs/` as the source of truth.

## Build, Test, and Development Commands
- `make test` runs `go test ./...`.
- `make lint` runs `go vet ./...` and checks `gofmt`.
- `make run` runs one pass with variables from `.env` (`DRY_RUN=true` for a safe run).
- `make docker-build` builds the production image.

## Coding Style & Naming Conventions
Standard Go style (`gofmt`). Standard library only unless there is a strong, discussed reason. Keep side effects in `cmd/bot`; `internal/*` packages are focused clients. All HTTP calls use `NewRequestWithContext` and clients with timeouts. Logs are structured JSON via `log/slog` to stdout.

## Testing Guidelines
Add tests alongside the code. Prioritize deduplication, the 48h window, cold start, delivery failure handling, formatting/escaping, and storage format compatibility. Use `httptest.Server` for HTTP clients and keep fixtures in `testdata/` without real account data.

## Commit & Pull Request Guidelines
Short imperative subjects in Conventional Commit style: `feat: ...`, `fix: ...`, `chore: ...`, `docs: ...`. PRs include a concise summary, any env or Railway setting changes, and log snippets when behavior is visible.

## Security
Never commit `.env*` files, bot tokens, bank tokens, chat IDs or account identifiers. Errors and logs must not contain secrets.
