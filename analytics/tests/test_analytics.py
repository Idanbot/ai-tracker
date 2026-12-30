"""Tests for ai-tracker Polars 7x24 burn profile and Monte Carlo probabilistic forecasts."""

from __future__ import annotations

import json
import sqlite3
from datetime import UTC, datetime, timedelta
from pathlib import Path

from ai_tracker_analytics.pipeline import INSIGHT_KEY_PROBABILISTIC, run_analytics_pipeline


def _seed_test_db(db_path: Path, now_dt: datetime) -> None:
    conn = sqlite3.connect(str(db_path))
    conn.executescript(
        """
        PRAGMA journal_mode=WAL;
        CREATE TABLE settings (
            key TEXT PRIMARY KEY, value_json TEXT NOT NULL, updated_at INTEGER NOT NULL
        );
        CREATE TABLE usage_events (
            provider TEXT NOT NULL, event_id TEXT NOT NULL, ts INTEGER NOT NULL,
            model TEXT NOT NULL DEFAULT 'default', effort TEXT NOT NULL DEFAULT 'default',
            input_tokens INTEGER NOT NULL DEFAULT 0, cached_input_tokens INTEGER NOT NULL DEFAULT 0,
            output_tokens INTEGER NOT NULL DEFAULT 0, reasoning_tokens INTEGER NOT NULL DEFAULT 0,
            estimated_5h_pct REAL NOT NULL DEFAULT 0, estimated_weekly_pct REAL NOT NULL DEFAULT 0,
            api_equiv_usd REAL NOT NULL DEFAULT 0,
            PRIMARY KEY (provider, event_id)
        );
        CREATE TABLE quota_snapshots (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            ts INTEGER NOT NULL, provider TEXT NOT NULL, bucket_group TEXT NOT NULL,
            plan_type TEXT NOT NULL DEFAULT '', source TEXT NOT NULL,
            has_5h_window INTEGER NOT NULL DEFAULT 0, used_5h_pct REAL NOT NULL DEFAULT 0,
            reset_5h_at INTEGER, window_5h_mins INTEGER NOT NULL DEFAULT 300,
            has_weekly_window INTEGER NOT NULL DEFAULT 0, used_weekly_pct REAL NOT NULL DEFAULT 0,
            reset_weekly_at INTEGER, window_weekly_mins INTEGER NOT NULL DEFAULT 10080,
            has_monthly_window INTEGER NOT NULL DEFAULT 0, used_monthly_pct REAL NOT NULL DEFAULT 0,
            reset_monthly_at INTEGER
        );
        CREATE TABLE window_ratio_samples (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            ts INTEGER NOT NULL, provider TEXT NOT NULL, bucket_group TEXT NOT NULL,
            pair_type TEXT NOT NULL, ratio_per_100 REAL NOT NULL,
            step_precision REAL NOT NULL DEFAULT 1.0, source TEXT NOT NULL DEFAULT 'intra_poll'
        );
        """
    )

    cfg = {
        "timezone": "UTC",
        "target_remaining_pct": 5,
        "active_hours": {"start_hour": 9, "end_hour": 24},
        "providers": {
            "codex": {"enabled": True, "display_name": "Codex"},
            "opencode": {"enabled": True, "display_name": "OpenCode Go"},
        },
    }
    conn.execute(
        "INSERT INTO settings VALUES ('runtime_config', ?, ?)",
        (json.dumps(cfg), int(now_dt.timestamp())),
    )

    # Seed 21 days of usage concentrated heavily in 10:00..17:00 UTC, near-zero at 02:00..05:00 UTC
    ev_id = 0
    for day_offset in range(21, 0, -1):
        day_base = (now_dt - timedelta(days=day_offset)).replace(
            hour=0, minute=0, second=0, microsecond=0
        )
        for hr in (10, 11, 13, 14, 15, 16):
            ev_id += 1
            ts = int((day_base + timedelta(hours=hr, minutes=15)).timestamp())
            conn.execute(
                """
                INSERT INTO usage_events (
                    provider, event_id, ts, model, effort,
                    input_tokens, cached_input_tokens, output_tokens, reasoning_tokens
                )
                VALUES (?, ?, ?, 'gpt-5.4', 'high', ?, ?, ?, ?)
                """,
                ("codex", f"e-{ev_id}", ts, 50000, 100000, 8000, 4000),
            )

    # Codex weekly snapshots: ~16%/day over 4 days (74% with 3d left -> high cap risk)
    reset_codex = int((now_dt + timedelta(days=3)).timestamp())
    reset_5h = int((now_dt + timedelta(hours=3)).timestamp())
    for step, (hrs_ago, w_pct, h5_pct) in enumerate(
        [(96, 8.0, 20.0), (72, 24.0, 40.0), (48, 42.0, 60.0), (24, 58.0, 35.0), (1, 74.0, 45.0)]
    ):
        ts = int((now_dt - timedelta(hours=hrs_ago)).timestamp())
        conn.execute(
            """
            INSERT INTO quota_snapshots
            (ts, provider, bucket_group, source, has_5h_window, used_5h_pct, reset_5h_at,
             has_weekly_window, used_weekly_pct, reset_weekly_at)
            VALUES (?, 'codex', 'codex', 'official_poll', 1, ?, ?, 1, ?, ?)
            """,
            (ts, h5_pct, reset_5h if step == 4 else ts + 14400, w_pct, reset_codex),
        )

    # OpenCode weekly + monthly snapshots: low burn (12% weekly with 2d left -> underuse)
    reset_oc_w = int((now_dt + timedelta(days=2)).timestamp())
    reset_oc_m = int((now_dt + timedelta(days=18)).timestamp())
    for hrs_ago, w_pct, m_pct in [(72, 2.0, 15.0), (48, 6.0, 18.0), (24, 9.0, 20.0), (1, 12.0, 22.0)]:
        ts = int((now_dt - timedelta(hours=hrs_ago)).timestamp())
        conn.execute(
            """
            INSERT INTO quota_snapshots
            (ts, provider, bucket_group, source, has_5h_window, used_5h_pct, reset_5h_at,
             has_weekly_window, used_weekly_pct, reset_weekly_at,
             has_monthly_window, used_monthly_pct, reset_monthly_at)
            VALUES (?, 'opencode', 'opencode-go', 'official_poll', 1, 0.0, NULL, 1, ?, ?, 1, ?, ?)
            """,
            (ts, w_pct, reset_oc_w, m_pct, reset_oc_m),
        )

    # Seed ratio samples for codex
    for i, ratio in enumerate((12.0, 14.5, 16.0, 13.5, 15.0)):
        conn.execute(
            """
            INSERT INTO window_ratio_samples (ts, provider, bucket_group, pair_type, ratio_per_100)
            VALUES (?, 'codex', 'codex', '5h_to_weekly', ?)
            """,
            (int((now_dt - timedelta(days=i + 1)).timestamp()), ratio),
        )

    conn.commit()
    conn.close()


def test_burn_profile_and_probabilistic_forecasts(tmp_path: Path) -> None:
    db_path = tmp_path / "tracker.db"
    now_dt = datetime(2026, 12, 29, 12, 0, 0, tzinfo=UTC)
    _seed_test_db(db_path, now_dt)

    payload = run_analytics_pipeline(
        db_path=db_path,
        simulations=1000,
        now_ts=int(now_dt.timestamp()),
        write_db=True,
    )

    assert payload["events_analyzed"] == 21 * 6
    assert payload["snapshots_analyzed"] == 9
    assert "codex" in payload["burn_profiles"]

    # 1. Empirical 7x24 burn profile concentrates heavily on hours 10..16 vs sleep hours 02..05
    codex_prof = payload["burn_profiles"]["codex"]
    mat = codex_prof["intensity_matrix"]
    assert len(mat) == 7 and all(len(r) == 24 for r in mat)
    daytime_avg = sum(row[14] for row in mat) / 7.0
    sleep_avg = sum(row[3] for row in mat) / 7.0
    assert daytime_avg > sleep_avg * 5.0
    assert any(h in (10, 11, 13, 14, 15, 16) for h in codex_prof["peak_hours"])
    assert 3 in codex_prof["quiet_hours"]

    # 2. Probabilistic forecasts satisfy P10 <= P25 <= P50 <= P75 <= P90 monotonicity
    fcs = {(f["provider"], f["bucket_group"], f["window"]): f for f in payload["forecasts"]}
    codex_w = fcs[("codex", "codex", "weekly")]
    oc_w = fcs[("opencode", "opencode-go", "weekly")]

    for pt in codex_w["points"]:
        assert pt["p10"] <= pt["p25"] <= pt["p50"] <= pt["p75"] <= pt["p90"]
    assert codex_w["hit_100_probability"] > 60.0
    assert codex_w["risk_level"] in ("high_risk", "moderate_risk")
    assert codex_w["five_h_blocks_to_deplete"] is not None
    assert codex_w["five_h_blocks_to_deplete"]["mid"] > 0

    # Low-burn OpenCode weekly should have low cap probability and underuse_likely
    assert oc_w["hit_100_probability"] < 15.0
    assert oc_w["risk_level"] == "underuse_likely"
    assert ("opencode", "opencode-go", "monthly") in fcs

    # 3. Verify derived_insights persisted atomically in SQLite
    conn = sqlite3.connect(str(db_path))
    row = conn.execute(
        "SELECT engine, payload_json FROM derived_insights WHERE key = ?",
        (INSIGHT_KEY_PROBABILISTIC,),
    ).fetchone()
    conn.close()
    assert row is not None
    assert "polars" in row[0]
    stored = json.loads(row[1])
    assert len(stored["forecasts"]) == len(payload["forecasts"])


def test_sidecar_http_endpoints_and_capped_bucket(tmp_path: Path) -> None:
    import threading
    from http.server import ThreadingHTTPServer
    from urllib.request import Request, urlopen

    from ai_tracker_analytics.cli import AnalyticsServiceState, _make_handler

    db_path = tmp_path / "capped.db"
    now_dt = datetime(2026, 12, 29, 12, 0, 0, tzinfo=UTC)
    _seed_test_db(db_path, now_dt)

    # Push codex weekly to 100% (already capped)
    conn = sqlite3.connect(str(db_path))
    conn.execute(
        """
        INSERT INTO quota_snapshots
        (ts, provider, bucket_group, source, has_5h_window, used_5h_pct, reset_5h_at,
         has_weekly_window, used_weekly_pct, reset_weekly_at)
        VALUES (?, 'codex', 'codex', 'official_poll', 1, 100.0, ?, 1, 100.0, ?)
        """,
        (
            int(now_dt.timestamp()),
            int((now_dt + timedelta(hours=2)).timestamp()),
            int((now_dt + timedelta(days=2)).timestamp()),
        ),
    )
    conn.commit()
    conn.close()

    state = AnalyticsServiceState(
        db_path=db_path,
        tz_override="UTC",
        lookback_days=30,
        simulations=500,
        write_db=True,
    )
    server = ThreadingHTTPServer(("127.0.0.1", 0), _make_handler(state))
    port = server.server_address[1]
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        with urlopen(f"http://127.0.0.1:{port}/healthz", timeout=5) as resp:
            health = json.loads(resp.read().decode("utf-8"))
            assert health["status"] == "ok" and health["db_exists"] is True

        req = Request(f"http://127.0.0.1:{port}/refresh", method="POST")
        with urlopen(req, timeout=15) as resp:
            refreshed = json.loads(resp.read().decode("utf-8"))
            fcs = {
                (f["provider"], f["bucket_group"], f["window"]): f
                for f in refreshed["forecasts"]
            }
            assert fcs[("codex", "codex", "weekly")]["hit_100_probability"] == 100.0
            assert fcs[("codex", "codex", "weekly")]["risk_level"] == "limit_hit"

        with urlopen(f"http://127.0.0.1:{port}/insights", timeout=5) as resp:
            cached = json.loads(resp.read().decode("utf-8"))
            assert cached["computed_at"] == refreshed["computed_at"]
    finally:
        server.shutdown()
        server.server_close()


def test_probabilistic_forecast_handles_goodwill_reset(tmp_path: Path) -> None:
    db_path = tmp_path / "goodwill.db"
    now_dt = datetime(2026, 12, 29, 12, 0, 0, tzinfo=UTC)
    _seed_test_db(db_path, now_dt)

    # Simulate a sudden provider goodwill reset 2 hours ago (74% -> 1%) while 3 days remain!
    reset_ts = int((now_dt - timedelta(hours=2)).timestamp())
    new_reset_at = int((now_dt + timedelta(days=5)).timestamp())
    conn = sqlite3.connect(str(db_path))
    conn.executescript(
        """
        CREATE TABLE quota_special_resets (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            ts INTEGER NOT NULL, provider TEXT NOT NULL, bucket_group TEXT NOT NULL,
            window_type TEXT NOT NULL, reset_kind TEXT NOT NULL,
            freed_pct REAL NOT NULL, early_by_hours REAL NOT NULL
        );
        """
    )
    conn.execute(
        """
        INSERT INTO quota_snapshots
        (ts, provider, bucket_group, source, has_5h_window, used_5h_pct, reset_5h_at,
         has_weekly_window, used_weekly_pct, reset_weekly_at)
        VALUES (?, 'codex', 'codex', 'official_poll', 1, 2.0, ?, 1, 2.0, ?)
        """,
        (reset_ts + 1800, int((now_dt + timedelta(hours=4)).timestamp()), new_reset_at),
    )
    conn.execute(
        """
        INSERT INTO quota_special_resets
        (ts, provider, bucket_group, window_type, reset_kind, freed_pct, early_by_hours)
        VALUES (?, 'codex', 'codex', 'weekly', 'goodwill', 72.0, 74.0)
        """,
        (reset_ts,),
    )
    conn.commit()
    conn.close()

    payload = run_analytics_pipeline(
        db_path=db_path, simulations=600, now_ts=int(now_dt.timestamp()), write_db=False
    )
    fcs = {(f["provider"], f["bucket_group"], f["window"]): f for f in payload["forecasts"]}
    codex_w = fcs[("codex", "codex", "weekly")]
    diag = codex_w["diagnostics"]
    assert diag["special_resets_in_cycle"] == 1
    assert diag["bonus_freed_in_cycle_pct"] == 72.0
    # Rate stays anchored to real historical burn instead of collapsing to ~0 after goodwill wipe
    assert diag["calibrated_rate_per_intensity_hr"] > 0.3
    assert codex_w["p50_end_pct"] > 30.0


