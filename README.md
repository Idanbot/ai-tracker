# ai-tracker

[![CI](https://github.com/Idanbot/ai-tracker/actions/workflows/ci.yml/badge.svg)](https://github.com/Idanbot/ai-tracker/actions/workflows/ci.yml)
[![Release](https://github.com/Idanbot/ai-tracker/actions/workflows/release.yml/badge.svg)](https://github.com/Idanbot/ai-tracker/actions/workflows/release.yml)
[![Version](https://img.shields.io/github/v/release/Idanbot/ai-tracker?color=0284c7)](https://github.com/Idanbot/ai-tracker/releases)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![SvelteKit](https://img.shields.io/badge/SvelteKit-3-FF3E00?logo=svelte&logoColor=white)](web/package.json)
[![Lighthouse Desktop](https://img.shields.io/badge/Lighthouse%20Desktop-99--100-16a34a)](.github/workflows/ci.yml)
[![License](https://img.shields.io/github/license/Idanbot/ai-tracker?color=eab308)](LICENSE)

Self-hosted, ToS-safe usage tracker, quota reset planner, subscription ROI & **Total Spent** ledger, real effective `$/1M` cost analyzer, and 1-hour active work estimator for **Codex Plus**, **Google AI Pro (Antigravity)**, **OpenCode Go** (including **Hermes Agent**), and future providers (`claude`).

## Features & Architecture

- **`cmd/hub`** (Go 1.27 + pure-Go SQLite): Runs on your homelab over Tailscale. Handles OTLP/JSON ingestion, safe read-only WAL snapshots of Hermes `state.db`, shared local host backfill (`internal/ingest/scanner.go`), hourly jittered (`1–13m`) waking-hours official CLI/API polling (`agy usage --json`, `codex app-server` JSON-RPC `account/rateLimits/read` + `account/usage/read`, OpenCode Go Usage API via `OPENCODE_GO_API_KEY`), auth circuit breaker, daily CLI version update checks, online weight learner + external drift attribution, `<5%` weekly 5h-reset planner, billing history API (`/api/v1/billing/plans`), Prometheus-backed timeseries proxy (`/api/v1/timeseries` with SQLite fallback), HTML/emoji Telegram alerts (`🤖 AI-Tracker`), Prometheus `/metrics`, and serves the static SvelteKit UI.
- **`cmd/agent`** (Go): Lightweight collector for dev machines (with local SQLite offline queue) using the shared `ingest.ScanLocalSources` scanner across `~/.codex/sessions/**/rollout-*.jsonl` (plus `archived_sessions/`), `~/.gemini/antigravity-cli/brain/`, `~/.gemini/antigravity/brain/`, `~/.gemini/tmp/*/chats/session-*.json`, and `~/.local/share/opencode/opencode.db`.
- **`plugins/opencode`**: Thin passive OpenCode plugin capturing `opencode-allowance` / `retry-after` response headers.
- **`web/`** (SvelteKit 3 + Svelte 5 + Vite 8 + Tailwind CSS 4.3 + LayerChart 2.17):
  - **2026 Light / Dark / Auto theme** (`light-dark()` tokens + `<meta name="color-scheme">` + FOUC-free inline script), customizable animated `<select>` pickers (`appearance: base-select` with graceful native fallback), refined card highlights/edges, and GPU-composited buffering/sync/active-5m/limit-hit animations (`prefers-reduced-motion` aware).
  - **Compact number normalization** (`K`, `M`, `B`, `T`, `P`, `E` with automatic rollover: `1000M → 1.00B`, `1000B → 1.00T`).
  - **Overview & Quotas**: Radial quota rings with kinetic active-5m spinner & pulsing limit-hit alert aura, official vs forward-estimated progress bars, cascading **Provider → Model → Effort** What-If simulator, range-scoped **LayerChart** visuals (stacked token mix, top models, API value vs actual paid, provider token share & cache hit), and decoupled **static panels** (`/api/v1/static-charts` — fixed 7d quota trajectory with `Weekly | 5h` toggle merged across Prometheus + SQLite, 90d hourly/weekday coding rhythm, and 365-day activity heatmap).
  - **ROI, Models & 1h Work**: Billing-backed **Paid** vs **API-Equiv Value** with transparent `Saved %` formula, **Total Spent** KPI + manual subscription history modal (`Present` flag keeps active plans forecasting automatically), **Account-Wide Historic Insights & Tiered Achievement Badges** (`Token Club`, `ROI Titan`, `Streak Master`, `Cache Wizard`, `Endurance Veteran`, `Deep Focus`, `Polyglot Stack`, `Night Owl / Early Bird`), search + Provider/Model/Effort filters, sortable columns, and collapsed top-5 default view with **Show more**.
  - **Settings**: Customizable global poll interval (`5–1440m`), jitter bounds, post-reset delay, CLI version check cadence, and per-provider poll interval overrides (reschedules live on save).
- **`deploy/grafana/`**: 4 provisioned Grafana dashboards (`AI Tracker`):
  1. `overview-quotas.json` — Quotas, burn-down timeline, cache hit ratio, reset countdowns, 5h planner, external drift.
  2. `models-cost-work.json` — API value, stacked K/M/B/T tokens, tokens/hr, 1h burn rate, real effective `$/1M`.
  3. `cost-roi-history.json` — Total Spent vs API value, monthly run-rate, paid months, lifetime tokens & streak.
  4. `health-alerts-clients.json` — Auth/circuit/drift/update status, poll age, active sessions & coding hours by client/host.

## Quick Start (Homelab Server with Tailscale)

1. Copy `.env.example` to `.env` and `config.example.yaml` to `config.yaml`:
   ```bash
   cp .env.example .env
   cp config.example.yaml config.yaml
   ```
   Edit `.env` with your local `TZ`, `TAILSCALE_DOMAIN`, random `HUB_INGEST_TOKEN`, optional `OPENCODE_GO_API_KEY`, `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID`, and real host paths (`CODEX_AUTH_DIR`, `GEMINI_AUTH_DIR`, `OPENCODE_DATA_DIR`, `HERMES_DATA_DIR`, etc.).

2. Optional: create an untracked `deploy/docker-compose.override.yml` to bind-mount host CLI binaries (e.g., `codex` and `agy`) read-only into the `hub` container, instead of setting `INSTALL_*=true` build args.

3. Launch the stack:
   ```bash
   docker compose -f deploy/docker-compose.yml --env-file .env up -d --build
   ```
   - Web UI: `http://<your-host>/` (or `https://<your-host>.<tailnet>.ts.net/` when Tailscale HTTPS is enabled in `deploy/caddy/Caddyfile`)
   - Grafana: `/grafana/` (4 provisioned dashboards in the **AI Tracker** folder)
   - Prometheus metrics: `/metrics`

## Local Dev-Machine Collector (`ai-tracker-agent`)

```bash
go build -o ~/.local/bin/ai-tracker-agent ./cmd/agent
mkdir -p ~/.config/ai-tracker-agent ~/.config/systemd/user
cp deploy/systemd/ai-tracker-agent.service ~/.config/systemd/user/
```

Create `~/.config/ai-tracker-agent/env`:
```env
AI_TRACKER_HUB_URL=https://your-host.tailnet.ts.net
AI_TRACKER_HOST_ID=laptop
HUB_INGEST_TOKEN=your-random-token
```

Enable:
```bash
systemctl --user daemon-reload && systemctl --user enable --now ai-tracker-agent
```

## Optional Client Integrations

### Codex CLI native OTLP (`~/.codex/config.toml`)
```toml
[otel]
endpoint = "https://your-host.tailnet.ts.net/otlp"
protocol = "http/json"
```

### Antigravity Lifecycle Hook (`~/.gemini/config/hooks.json`)
Forward sanitized metadata events (no prompt/code text) to `POST /api/v1/hooks/antigravity` with `Authorization: Bearer $HUB_INGEST_TOKEN`.

### Adding a Future Provider (`claude`)
1. Add `claude` to `ENABLED_PROVIDERS` and set `INSTALL_CLAUDE=true` / `CLAUDE_AUTH_DIR` in `.env`.
2. Toggle `claude` on inside **Settings** in the Web UI.

## Local Development, Linting & CI

```bash
make test        # go vet + Go -race tests + svelte-check + Vitest tests
make lint        # gofmt + golangci-lint + ESLint + svelte-check + yamllint
make build       # Build bin/ai-tracker-hub and bin/ai-tracker-agent
make web-build   # Build static SvelteKit bundle into web/build
make lighthouse  # Run mobile & desktop Lighthouse audit against demo-seeded hub
make gitleaks    # Run gitleaks secret scan across repo history
```

GitHub Actions (`.github/workflows/ci.yml`) runs **gitleaks + PII guard**, **full linting (`gofmt`, `golangci-lint`, `eslint`, `svelte-check`, `yamllint`, `hadolint`, Compose validation)**, **Go vet/test/build**, **Vitest + SvelteKit build**, **mobile & desktop Lighthouse gates** (`Desktop >= 95, Mobile median-of-3 >= 80, A11y/BP/SEO >= 95, CLS <= 0.05`), and **Docker image build validation** on every push and PR to `main`. Tagged releases (`v*.*.*`) publish cross-platform `linux/amd64` and `linux/arm64` binaries plus the static web bundle and `SHA256SUMS.txt` via `.github/workflows/release.yml`.

## Privacy & ToS Safety Guarantee

- **Zero prompt or source-code storage**: OTLP logs, Codex JSONL, Antigravity transcripts, Gemini CLI chat JSON, OpenCode DB, and Hermes `state.db` parsers drop all message bodies, thought prose, and code.
- **Zero scraping or OAuth extraction**: Only official CLI commands (`agy usage --json`, `codex app-server` JSON-RPC `account/rateLimits/read` & `account/usage/read`), official OpenCode Go Usage API (`GET https://opencode.ai/zen/go/v1/usage`), read-only local files/WAL snapshots, passive response headers, and manual calibration are used.
- **Auth circuit breaker**: Immediately pauses polling on auth failures so expired tokens never loop.
- **Zero PII in git**: `.env`, `config.yaml`, `deploy/docker-compose.override.yml`, databases, and build outputs are gitignored; example configs default to `UTC` and placeholder values.

## License

[MIT](LICENSE)
