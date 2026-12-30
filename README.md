# ai-tracker

[![CI](https://github.com/Idanbot/ai-tracker/actions/workflows/ci.yml/badge.svg)](https://github.com/Idanbot/ai-tracker/actions/workflows/ci.yml)
[![Release](https://github.com/Idanbot/ai-tracker/actions/workflows/release.yml/badge.svg)](https://github.com/Idanbot/ai-tracker/releases)
[![Version](https://img.shields.io/github/v/release/Idanbot/ai-tracker?color=0284c7)](https://github.com/Idanbot/ai-tracker/releases)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![SvelteKit](https://img.shields.io/badge/SvelteKit-3-FF3E00?logo=svelte&logoColor=white)](web/package.json)
[![Lighthouse Desktop](https://img.shields.io/badge/Lighthouse%20Desktop-99--100-16a34a)](.github/workflows/ci.yml)
[![License](https://img.shields.io/github/license/Idanbot/ai-tracker?color=eab308)](LICENSE)

Self-hosted, ToS-safe usage tracker, quota reset planner, probabilistic burn forecaster, subscription ROI & **Total Spent** ledger, real effective `$/1M` cost analyzer, and 1-hour active work estimator for **Codex Plus**, **Google AI Pro (Antigravity)**, **OpenCode Go** (including **Hermes Agent**), and future providers (`claude`).

Runs out of the box on a **single standalone server** (via Docker Compose or a single Go binary) — **no external pollers, remote agents, or provider CLI binaries are required** to get started.

## Features & Architecture

- **`cmd/hub`** (Go 1.27 + pure-Go SQLite): Runs standalone on any server, homelab, or workstation. Handles OTLP/JSON ingestion, safe read-only WAL snapshots of Hermes `state.db`, built-in local host backfill (`internal/ingest/scanner.go`), optional hourly jittered (`1–13m`) waking-hours official CLI/API polling (`agy usage --json`, `codex app-server` JSON-RPC `account/rateLimits/read` + `account/usage/read`, OpenCode Go Usage API via `OPENCODE_GO_API_KEY`), graceful passive mode when optional CLIs aren't installed, auth circuit breaker, per-host CLI version provenance & upgrade hints, empirical window ratio bands (`5h→weekly`, `weekly→monthly`, `5h→monthly`), waking-hours trajectory forecasting, quota period history & plan utilization scoring, special largest-window reset detection (provider goodwill, consumed reset credits, and ≥1h early unscheduled resets), `<5%` weekly/monthly reset planner, billing history API (`/api/v1/billing/plans`), Prometheus-backed timeseries proxy (`/api/v1/timeseries` with SQLite fallback), HTML/emoji Telegram alerts (`🤖 AI-Tracker`) + configurable morning brief, Prometheus `/metrics`, and serves the static SvelteKit UI.
- **`analytics/`** (optional Python Polars + NumPy + SciPy sidecar, `deploy/Dockerfile.analytics`): Reads the hub's SQLite WAL strictly read-only to compute empirical **7×24 (weekday × hour) burn intensity profiles** and vectorized **Monte Carlo P10–P90 probabilistic quota forecasts** with cap-hit probabilities, stored back into `derived_insights`. Bundled in `deploy/docker-compose.yml` (`ANALYTICS_URL=http://analytics:8095`) and gracefully skipped if not running.
- **`cmd/agent`** *(optional)* (Go): Lightweight collector for **additional** remote dev laptops/workstations (with local SQLite offline queue) using the shared `ingest.ScanLocalSources` scanner across `~/.codex/sessions/**/rollout-*.jsonl` (plus `archived_sessions/`), `~/.gemini/antigravity-cli/brain/`, `~/.gemini/antigravity/brain/`, `~/.gemini/tmp/*/chats/session-*.json`, and `~/.local/share/opencode/opencode.db`, plus periodic per-host CLI version reporting. **Not needed** if your tools run on the same server or you push via OTLP/hooks/API/manual calibration.
- **`plugins/opencode`** *(optional)*: Thin passive OpenCode plugin capturing `opencode-allowance` / `retry-after` response headers.
- **`web/`** (SvelteKit 3 + Svelte 5 + Vite 8 + Tailwind CSS 4.3 + LayerChart 2.17):
  - **2026 Light / Dark / Auto theme** (`light-dark()` tokens + `<meta name="color-scheme">` + FOUC-free inline script), customizable animated `<select>` pickers (`appearance: base-select` with graceful native fallback), refined card highlights/edges, and GPU-composited buffering/sync/active-5m/limit-hit animations (`prefers-reduced-motion` aware).
  - **Compact number normalization** (`K`, `M`, `B`, `T`, `P`, `E` with automatic rollover: `1000M → 1.00B`, `1000B → 1.00T`).
  - **Overview & Quotas**: Plan Utilization Score summary card & interactive Quota Period History / Special Resets modal, radial quota rings with kinetic active-5m spinner & pulsing limit-hit alert aura, official vs forward-estimated progress bars, empirical ratio bands, Provider Info modal (per-host CLI versions, provenance, copyable upgrade commands), cascading **Provider → Model → Effort** What-If simulator, range-scoped **LayerChart** visuals, **7×24 Burn Profile & Monte Carlo Risk** card, and decoupled **static panels** (`/api/v1/static-charts` — fixed 7d quota trajectory + forecast cone, 90d hourly/weekday coding rhythm, and 365-day activity heatmap).
  - **ROI, Models & 1h Work**: Billing-backed **Paid** vs **API-Equiv Value** with transparent `Saved %` formula, **Total Spent** KPI + manual subscription history modal (`Present` flag keeps active plans forecasting automatically), **Account-Wide Historic Insights & Tiered Achievement Badges**, search + Provider/Model/Effort filters, sortable columns, and collapsed top-5 default view with **Show more**.
  - **Health, Logs & Settings**: Acknowledge/clear warnings & errors, configurable global & per-provider poll intervals (`5–1440m`), jitter bounds, morning brief schedule & live preview, special reset alerts, and learned window ratio inspection/reset.
- **`deploy/grafana/`**: 4 provisioned Grafana dashboards (`AI Tracker`):
  1. `overview-quotas.json` — Quotas, burn-down timeline, cache hit ratio, reset countdowns, 5h planner, external drift.
  2. `models-cost-work.json` — API value, stacked K/M/B/T tokens, tokens/hr, 1h burn rate, real effective `$/1M`.
  3. `cost-roi-history.json` — Total Spent vs API value, monthly run-rate, paid months, lifetime tokens & streak.
  4. `health-alerts-clients.json` — Auth/circuit/drift/update status, poll age, active sessions & coding hours by client/host.

## Quick Start (Standalone Server — No External Agents or CLI Pollers Required)

You can run `ai-tracker` on a single server without setting up `ai-tracker-agent` or installing provider CLIs:
- **Zero-CLI / passive server mode works out of the box**: if `codex` or `agy` CLIs aren't installed on the server, the hub logs a one-time info notice (no error spam, no auth circuit-breaker trips) and continues serving all push/API/local/manual data:
  - **OpenCode Go**: works purely over HTTPS with just `OPENCODE_GO_API_KEY` (or passive estimation with no key).
  - **Codex / Antigravity / any provider**: push events via native **OTLP** (`/otlp`), **webhooks** (`/api/v1/hooks/antigravity`), local session files, or update quota percentages directly via **Calibrate** in the Web UI.
- **Want built-in server-side CLI polling too?** Simply enable `INSTALL_CODEX=true` / `INSTALL_OPENCODE=true` / `INSTALL_CLAUDE=true` in `.env`, bind-mount host CLIs (`codex`, `agy`), or run `ai-tracker-hub` natively on a host where those CLIs are on `$PATH`.

### Option 1: Docker Compose All-in-One Stack (Recommended for Servers)

Includes **Hub + Polars Analytics Sidecar + Prometheus + Grafana + Caddy**.

1. Copy `.env.example` to `.env` and `config.example.yaml` to `config.yaml`:
   ```bash
   cp .env.example .env
   cp config.example.yaml config.yaml
   ```
   Edit `.env` to set your `TZ`, a random `HUB_INGEST_TOKEN`, and any optional keys (`OPENCODE_GO_API_KEY`, `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID`).
   - For a **pure server without local CLI auth mounts**, leave `CODEX_AUTH_DIR`, `GEMINI_AUTH_DIR`, `OPENCODE_DATA_DIR`, `HERMES_DATA_DIR`, and `CLAUDE_AUTH_DIR` at their default `./empty/*` placeholders (pre-tracked in `deploy/empty/` so Docker never creates root-owned folders) and optionally set `AI_TRACKER_LOCAL_SCAN=false`.
   - For **built-in CLI polling inside Docker**:
     - Set `INSTALL_CODEX=true`, `INSTALL_OPENCODE=true`, or `INSTALL_CLAUDE=true` in `.env` and point the matching `*_AUTH_DIR` to your host auth directory, **or**
     - Create an untracked `deploy/docker-compose.override.yml` to bind-mount host CLI binaries read-only into `/usr/local/bin/`. *(Note: Antigravity `agy` is not distributed via npm, so in Docker it is supplied via bind-mount — or run Option 2 natively on the host.)*

2. Launch the stack:
   ```bash
   docker compose -f deploy/docker-compose.yml --env-file .env up -d --build
   ```
   - Web UI: `http://<your-server>/` (or `https://<your-host>.<tailnet>.ts.net/` when Tailscale HTTPS is enabled in `deploy/caddy/Caddyfile`)
   - Grafana: `/grafana/` (4 provisioned dashboards in the **AI Tracker** folder)
   - Prometheus metrics: `/metrics`

### Option 2: Single Native Binary (No Docker, Prometheus, or Grafana Needed)

Ideal for a minimal VPS, homelab host, or running directly on your main workstation (automatically discovers CLIs on `$PATH` and scans `~/.codex`, `~/.gemini`, and `~/.local/share/opencode` locally without any external agent):

```bash
make build web-build
cp config.example.yaml config.yaml
./bin/ai-tracker-hub --config config.yaml --db ./data/ai-tracker.db --web-dir ./web/build --listen :8080
```

- On a headless server with no local session files, prefix with `AI_TRACKER_LOCAL_SCAN=false`.
- Prebuilt static binaries and web bundles are also published on [GitHub Releases](https://github.com/Idanbot/ai-tracker/releases).

### Option 3: Instant Demo Preview (Zero Config)

Try the full dashboard immediately with seeded multi-provider quotas, ratio bands, special resets, and probabilistic forecasts:

```bash
make build web-build
./bin/ai-tracker-hub --demo-seed --config config.example.yaml --db /tmp/ai-tracker-demo.db --web-dir ./web/build --listen 127.0.0.1:8080
```

## Optional: Remote Dev-Machine Collector (`ai-tracker-agent`)

Only needed if you run `ai-tracker-hub` on a central server and want to forward local session logs and CLI version checks from **separate** laptops/workstations:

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

For the Python analytics sidecar:
```bash
cd analytics && uv run pytest && uv run ruff check .
```

GitHub Actions (`.github/workflows/ci.yml`) runs **gitleaks + PII guard**, **full linting (`gofmt`, `golangci-lint`, `eslint`, `svelte-check`, `yamllint`, `hadolint`, Compose validation)**, **Go vet/test/build**, **Vitest + SvelteKit build**, **mobile & desktop Lighthouse gates** (`Desktop >= 95, Mobile median-of-3 >= 80, A11y/BP/SEO >= 95, CLS <= 0.05`), and **Docker image build validation** on every push and PR to `main`. Tagged releases (`v*.*.*`) publish cross-platform `linux/amd64` and `linux/arm64` binaries plus the static web bundle and `SHA256SUMS.txt` via `.github/workflows/release.yml`.

## Privacy & ToS Safety Guarantee

- **Zero prompt or source-code storage**: OTLP logs, Codex JSONL, Antigravity transcripts, Gemini CLI chat JSON, OpenCode DB, and Hermes `state.db` parsers drop all message bodies, thought prose, and code.
- **Zero scraping or OAuth extraction**: Only official CLI commands (`agy usage --json`, `codex app-server` JSON-RPC `account/rateLimits/read` & `account/usage/read`), official OpenCode Go Usage API (`GET https://opencode.ai/zen/go/v1/usage`), read-only local files/WAL snapshots, passive response headers, and manual calibration are used.
- **Auth circuit breaker**: Immediately pauses polling on auth failures so expired tokens never loop.
- **Zero PII in git**: `.env`, `config.yaml`, `deploy/docker-compose.override.yml`, databases, and build outputs are gitignored; example configs default to `UTC` and placeholder values.

## License

[MIT](LICENSE)
