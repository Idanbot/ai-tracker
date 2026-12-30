"""End-to-end read-only Polars + NumPy analytics pipeline."""

from __future__ import annotations

import time
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from .burn_profile import compute_burn_profiles
from .db import (
    load_quota_snapshots,
    load_runtime_hints,
    load_special_resets,
    load_usage_events,
    load_window_ratio_samples,
    open_readonly_sqlite,
    upsert_derived_insight,
)
from .probabilistic_forecast import compute_probabilistic_forecasts

INSIGHT_KEY_PROBABILISTIC = "probabilistic_analytics_v1"
ENGINE_NAME = "polars+numpy+scipy"


def run_analytics_pipeline(
    db_path: str | Path,
    *,
    tz_override: str | None = None,
    lookback_days: int = 90,
    simulations: int = 2000,
    now_ts: int | None = None,
    immutable_ro: bool = False,
    write_db: bool = False,
) -> dict[str, Any]:
    """Read SQLite WAL strictly read-only, compute 7x24 burn profiles & Monte Carlo forecasts."""
    t0 = time.perf_counter()
    ts_now = now_ts if now_ts is not None else int(time.time())

    conn = open_readonly_sqlite(db_path, immutable=immutable_ro)
    try:
        hints = load_runtime_hints(conn, fallback_tz=tz_override or "UTC")
        tz_name = tz_override if tz_override else hints.timezone
        usage_df = load_usage_events(conn, now_ts=ts_now, lookback_days=lookback_days)
        snaps_df = load_quota_snapshots(conn, now_ts=ts_now, lookback_days=lookback_days)
        ratios_df = load_window_ratio_samples(conn)
        special_resets_df = load_special_resets(conn, now_ts=ts_now, lookback_days=lookback_days)
    finally:
        conn.close()

    known_providers = sorted(
        set(hints.enabled_providers)
        | (set(snaps_df["provider"].unique().to_list()) if not snaps_df.is_empty() else set())
    )
    profiles = compute_burn_profiles(
        usage_df=usage_df,
        tz_name=tz_name,
        now_ts=ts_now,
        active_start=hints.active_start_hour,
        active_end=hints.active_end_hour,
        providers=known_providers,
    )
    forecasts = compute_probabilistic_forecasts(
        snaps_df=snaps_df,
        ratios_df=ratios_df,
        profiles=profiles,
        display_names=hints.display_names,
        tz_name=tz_name,
        now_ts=ts_now,
        simulations=simulations,
        enabled_providers=hints.enabled_providers or None,
        special_resets_df=special_resets_df,
    )

    duration_ms = round((time.perf_counter() - t0) * 1000.0, 1)
    computed_iso = datetime.fromtimestamp(ts_now, tz=UTC).strftime("%Y-%m-%dT%H:%M:%SZ")

    payload: dict[str, Any] = {
        "schema_version": 1,
        "engine": ENGINE_NAME,
        "computed_at": computed_iso,
        "compute_ms": duration_ms,
        "timezone": tz_name,
        "lookback_days": lookback_days,
        "simulations": simulations,
        "events_analyzed": usage_df.height,
        "snapshots_analyzed": snaps_df.height,
        "burn_profiles": {k: v.to_dict() for k, v in profiles.items()},
        "forecasts": forecasts,
    }

    if write_db:
        upsert_derived_insight(
            db_path=db_path,
            key=INSIGHT_KEY_PROBABILISTIC,
            payload=payload,
            engine=ENGINE_NAME,
            schema_version=1,
            computed_at=ts_now,
        )

    return payload
