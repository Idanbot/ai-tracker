# ai-tracker

[![CI](https://github.com/Idanbot/ai-tracker/actions/workflows/ci.yml/badge.svg)](https://github.com/Idanbot/ai-tracker/actions/workflows/ci.yml)
[![Release](https://github.com/Idanbot/ai-tracker/actions/workflows/release.yml/badge.svg)](https://github.com/Idanbot/ai-tracker/actions/workflows/release.yml)
[![Version](https://img.shields.io/badge/version-v0.1.0-0284c7)](https://github.com/Idanbot/ai-tracker/releases)
[![Go](https://img.shields.io/badge/go-1.25-00ADD8?logo=go&logoColor=white)](go.mod)
[![SvelteKit](https://img.shields.io/badge/SvelteKit-2-FF3E00?logo=svelte&logoColor=white)](web/package.json)
[![Lighthouse Desktop](https://img.shields.io/badge/Lighthouse%20Desktop-100-16a34a)](.github/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-eab308)](LICENSE)

Self-hosted, ToS-safe usage tracker, quota reset planner, real effective `$/1M` cost analyzer, and 1-hour active work estimator for **Codex Plus**, **Google AI Pro (Antigravity)**, **OpenCode Go** (including **Hermes Agent**), and future providers (`claude`).

## Features & Architecture

- **`cmd/hub`** (Go + pure-Go SQLite): Runs on your homelab over Tailscale. Handles OTLP/JSON ingestion, safe read-only WAL snapshots of Hermes `state.db`, local host backfill (`~/.codex`, `~/.gemini`, `~/.local/share/opencode`), hourly jittered (`1–13m`) waking-hours official CLI/API polling (`agy usage --json`, `codex app-server` JSON-RPC `account/rateLimits/read` + `account/usage/read`, OpenCode Go official Usage API via `OPENCODE_GO_API_KEY`), auth circuit breaker, daily CLI version update checks, online weight learner + external drift attribution (separates work PC / web / phone / cloud usage), `<5%` weekly 5h-reset planner, outbound-only Telegram alerts, Prometheus `/metrics`, and serves the embedded SvelteKit UI.
- **`cmd/agent`** (Go): Lightweight collector for dev machines (with local SQLite offline queue) watching `~/.codex/sessions/**/rollout-*.jsonl` (plus `archived_sessions/`), `~/.gemini/antigravity-cli/brain/`, `~/.gemini/antigravity/brain/`, `~/.gemini/tmp/*/chats/session-*.json`, and `~/.local/share/opencode/opencode.db`.
- **`plugins/opencode`**: Thin passive OpenCode plugin capturing `opencode-allowance` / `retry-after` response headers.
- **`web/`** (SvelteKit 2 + Svelte 5 + Tailwind CSS v4 + shadcn-svelte): Live quota cockpit with connection indicators, `7d / 14d / 30d / 90d / All` range selector, split per-model **Effort** selectors in both the What-If Simulator and Model Breakdown, account-wide historic coverage (Codex `account/usage/read`), `raw` vs `quota-adjusted $/1M` cost toggle, 1-hour work rates, calibration modal, runtime settings, and structured Logs & Errors modal.
- **`deploy/`**: Docker Compose stack (`caddy`, `hub`, `prometheus`, `grafana` with provisioned dashboards).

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
   - Grafana: `/grafana/`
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

## Local Development, CI & Verification

```bash
make test        # go vet + Go -race tests + svelte-check + Vitest tests
make build       # Build bin/ai-tracker-hub and bin/ai-tracker-agent
make web-build   # Build static SvelteKit bundle into web/build
make lighthouse  # Run mobile & desktop Lighthouse audit against demo-seeded hub
make gitleaks    # Run gitleaks secret scan across repo history
```

GitHub Actions (`.github/workflows/ci.yml`) runs **gitleaks + PII guard**, **Go vet/test/build**, **svelte-check + Vitest + SvelteKit build**, **mobile & desktop Lighthouse gates** (`Desktop >= 95, Mobile median-of-3 >= 80, A11y/BP/SEO >= 95, CLS <= 0.05`), and **Docker Compose / Dockerfile build validation** on every push and PR to `main`. Tagged releases (`v*.*.*`) publish cross-platform `linux/amd64` and `linux/arm64` binaries plus the static web bundle and `SHA256SUMS.txt` via `.github/workflows/release.yml`.

## Privacy & ToS Safety Guarantee

- **Zero prompt or source-code storage**: OTLP logs, Codex JSONL, Antigravity transcripts, Gemini CLI chat JSON, OpenCode DB, and Hermes `state.db` parsers drop all message bodies, thought prose, and code.
- **Zero scraping or OAuth extraction**: Only official CLI commands (`agy usage --json`, `codex app-server` JSON-RPC `account/rateLimits/read` & `account/usage/read`), official OpenCode Go Usage API (`GET https://opencode.ai/zen/go/v1/usage`), read-only local files/WAL snapshots, passive response headers, and manual calibration are used.
- **Auth circuit breaker**: Immediately pauses polling on auth failures so expired tokens never loop.
- **Zero PII in git**: `.env`, `config.yaml`, `deploy/docker-compose.override.yml`, databases, and build outputs are gitignored; example configs default to `UTC` and placeholder values.

## License

[MIT](LICENSE)
