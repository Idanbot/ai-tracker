"""Read-only SQLite WAL data loader into Polars DataFrames + atomic derived_insights writer."""

from __future__ import annotations

import json
import sqlite3
import time
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path
from typing import Any
from urllib.parse import quote

import polars as pl


@dataclass(frozen=True)
class RuntimeHints:
    timezone: str
    target_remaining_pct: float
    active_start_hour: int
    active_end_hour: int
    display_names: dict[str, str]
    enabled_providers: set[str]


USAGE_SCHEMA: dict[str, Any] = {
    "provider": pl.Utf8,
    "ts": pl.Int64,
    "model": pl.Utf8,
    "effort": pl.Utf8,
    "input_tokens": pl.Int64,
    "cached_input_tokens": pl.Int64,
    "output_tokens": pl.Int64,
    "reasoning_tokens": pl.Int64,
    "estimated_5h_pct": pl.Float64,
    "estimated_weekly_pct": pl.Float64,
    "api_equiv_usd": pl.Float64,
}

SNAPSHOT_SCHEMA: dict[str, Any] = {
    "id": pl.Int64,
    "ts": pl.Int64,
    "provider": pl.Utf8,
    "bucket_group": pl.Utf8,
    "plan_type": pl.Utf8,
    "source": pl.Utf8,
    "has_5h_window": pl.Int64,
    "used_5h_pct": pl.Float64,
    "reset_5h_at": pl.Int64,
    "window_5h_mins": pl.Int64,
    "has_weekly_window": pl.Int64,
    "used_weekly_pct": pl.Float64,
    "reset_weekly_at": pl.Int64,
    "window_weekly_mins": pl.Int64,
    "has_monthly_window": pl.Int64,
    "used_monthly_pct": pl.Float64,
    "reset_monthly_at": pl.Int64,
}

RATIO_SAMPLE_SCHEMA: dict[str, Any] = {
    "ts": pl.Int64,
    "provider": pl.Utf8,
    "bucket_group": pl.Utf8,
    "pair_type": pl.Utf8,
    "ratio_per_100": pl.Float64,
    "step_precision": pl.Float64,
    "source": pl.Utf8,
}

SPECIAL_RESET_SCHEMA: dict[str, Any] = {
    "ts": pl.Int64,
    "provider": pl.Utf8,
    "bucket_group": pl.Utf8,
    "window_type": pl.Utf8,
    "reset_kind": pl.Utf8,
    "freed_pct": pl.Float64,
    "early_by_hours": pl.Float64,
}


def _to_epoch_seconds(val: Any) -> int | None:
    if val is None:
        return None
    if isinstance(val, int | float):
        iv = int(val)
        return iv if iv > 0 else None
    if isinstance(val, str):
        s = val.strip()
        if not s:
            return None
        if s.isdigit():
            return int(s)
        try:
            dt = datetime.fromisoformat(s.replace("Z", "+00:00"))
            if dt.tzinfo is None:
                dt = dt.replace(tzinfo=UTC)
            return int(dt.timestamp())
        except ValueError:
            return None
    return None


def open_readonly_sqlite(db_path: str | Path, immutable: bool = False) -> sqlite3.Connection:
    """Open SQLite WAL database in strictly read-only mode."""
    p = Path(db_path).resolve()
    encoded = quote(str(p), safe="/:")
    uri = f"file:{encoded}?mode=ro"
    if immutable:
        uri += "&immutable=1"
    conn = sqlite3.connect(uri, uri=True, timeout=5.0)
    conn.row_factory = sqlite3.Row
    conn.execute("PRAGMA query_only = ON;")
    conn.execute("PRAGMA busy_timeout = 5000;")
    return conn


def _table_exists(conn: sqlite3.Connection, table: str) -> bool:
    row = conn.execute(
        "SELECT 1 FROM sqlite_master WHERE type='table' AND name = ?", (table,)
    ).fetchone()
    return row is not None


def load_runtime_hints(conn: sqlite3.Connection, fallback_tz: str = "UTC") -> RuntimeHints:
    """Read timezone, target remaining %, and provider display names from settings table."""
    tz = fallback_tz or "UTC"
    target_rem = 5.0
    start_hr = 9
    end_hr = 24
    display_names: dict[str, str] = {
        "codex": "Codex",
        "antigravity": "Antigravity",
        "opencode": "OpenCode Go",
        "claude": "Claude Code",
    }
    enabled: set[str] = set()

    if _table_exists(conn, "settings"):
        row = conn.execute(
            "SELECT value_json FROM settings WHERE key = 'runtime_config'"
        ).fetchone()
        if row and row["value_json"]:
            try:
                cfg = json.loads(row["value_json"])
                if isinstance(cfg, dict):
                    if isinstance(cfg.get("timezone"), str) and cfg["timezone"].strip():
                        tz = cfg["timezone"].strip()
                    if isinstance(cfg.get("target_remaining_pct"), int | float):
                        target_rem = float(cfg["target_remaining_pct"])
                    ah = cfg.get("active_hours")
                    if isinstance(ah, dict):
                        start_hr = int(ah.get("start_hour", start_hr))
                        end_hr = int(ah.get("end_hour", end_hr))
                    provs = cfg.get("providers")
                    if isinstance(provs, dict):
                        for name, pc in provs.items():
                            if not isinstance(pc, dict):
                                continue
                            dn = pc.get("display_name")
                            if isinstance(dn, str) and dn.strip():
                                display_names[name] = dn.strip()
                            if pc.get("enabled", True):
                                enabled.add(name)
            except (json.JSONDecodeError, TypeError, ValueError):
                pass

    return RuntimeHints(
        timezone=tz,
        target_remaining_pct=target_rem,
        active_start_hour=start_hr,
        active_end_hour=end_hr,
        display_names=display_names,
        enabled_providers=enabled,
    )


def load_usage_events(
    conn: sqlite3.Connection, now_ts: int, lookback_days: int = 90
) -> pl.DataFrame:
    """Load usage_events for the trailing lookback_days window into a Polars DataFrame."""
    if not _table_exists(conn, "usage_events"):
        return pl.DataFrame(schema=USAGE_SCHEMA)
    since_ts = now_ts - max(1, lookback_days) * 86400
    cur = conn.execute(
        """
        SELECT provider, ts, model, effort,
               input_tokens, cached_input_tokens, output_tokens, reasoning_tokens,
               estimated_5h_pct, estimated_weekly_pct, api_equiv_usd
        FROM usage_events
        WHERE ts >= ?
        ORDER BY ts ASC
        """,
        (since_ts,),
    )
    rows = []
    for r in cur:
        ts_val = _to_epoch_seconds(r["ts"])
        if ts_val is None:
            continue
        rows.append(
            {
                "provider": str(r["provider"] or ""),
                "ts": ts_val,
                "model": str(r["model"] or "default"),
                "effort": str(r["effort"] or "default"),
                "input_tokens": int(r["input_tokens"] or 0),
                "cached_input_tokens": int(r["cached_input_tokens"] or 0),
                "output_tokens": int(r["output_tokens"] or 0),
                "reasoning_tokens": int(r["reasoning_tokens"] or 0),
                "estimated_5h_pct": float(r["estimated_5h_pct"] or 0.0),
                "estimated_weekly_pct": float(r["estimated_weekly_pct"] or 0.0),
                "api_equiv_usd": float(r["api_equiv_usd"] or 0.0),
            }
        )
    if not rows:
        return pl.DataFrame(schema=USAGE_SCHEMA)
    return pl.DataFrame(rows, schema=USAGE_SCHEMA)


def load_quota_snapshots(
    conn: sqlite3.Connection, now_ts: int, lookback_days: int = 90
) -> pl.DataFrame:
    """Load quota_snapshots for the trailing lookback_days window into a Polars DataFrame."""
    if not _table_exists(conn, "quota_snapshots"):
        return pl.DataFrame(schema=SNAPSHOT_SCHEMA)
    since_ts = now_ts - max(1, lookback_days) * 86400
    cur = conn.execute(
        """
        SELECT id, ts, provider, bucket_group, plan_type, source,
               has_5h_window, used_5h_pct, reset_5h_at, window_5h_mins,
               has_weekly_window, used_weekly_pct, reset_weekly_at, window_weekly_mins,
               has_monthly_window, used_monthly_pct, reset_monthly_at
        FROM quota_snapshots
        WHERE ts >= ?
        ORDER BY ts ASC, id ASC
        """,
        (since_ts,),
    )
    rows = []
    for r in cur:
        ts_val = _to_epoch_seconds(r["ts"])
        if ts_val is None:
            continue
        rows.append(
            {
                "id": int(r["id"]),
                "ts": ts_val,
                "provider": str(r["provider"] or ""),
                "bucket_group": str(r["bucket_group"] or "default"),
                "plan_type": str(r["plan_type"] or ""),
                "source": str(r["source"] or ""),
                "has_5h_window": int(r["has_5h_window"] or 0),
                "used_5h_pct": float(r["used_5h_pct"] or 0.0),
                "reset_5h_at": _to_epoch_seconds(r["reset_5h_at"]),
                "window_5h_mins": int(r["window_5h_mins"] or 300),
                "has_weekly_window": int(r["has_weekly_window"] or 0),
                "used_weekly_pct": float(r["used_weekly_pct"] or 0.0),
                "reset_weekly_at": _to_epoch_seconds(r["reset_weekly_at"]),
                "window_weekly_mins": int(r["window_weekly_mins"] or 10080),
                "has_monthly_window": int(r["has_monthly_window"] or 0),
                "used_monthly_pct": float(r["used_monthly_pct"] or 0.0),
                "reset_monthly_at": _to_epoch_seconds(r["reset_monthly_at"]),
            }
        )
    if not rows:
        return pl.DataFrame(schema=SNAPSHOT_SCHEMA)
    return pl.DataFrame(rows, schema=SNAPSHOT_SCHEMA)


def load_window_ratio_samples(conn: sqlite3.Connection) -> pl.DataFrame:
    """Load window_ratio_samples into a Polars DataFrame."""
    if not _table_exists(conn, "window_ratio_samples"):
        return pl.DataFrame(schema=RATIO_SAMPLE_SCHEMA)
    cur = conn.execute(
        """
        SELECT ts, provider, bucket_group, pair_type, ratio_per_100, step_precision, source
        FROM window_ratio_samples
        ORDER BY ts DESC
        """
    )
    rows = []
    for r in cur:
        ts_val = _to_epoch_seconds(r["ts"])
        if ts_val is None:
            continue
        rows.append(
            {
                "ts": ts_val,
                "provider": str(r["provider"] or ""),
                "bucket_group": str(r["bucket_group"] or "default"),
                "pair_type": str(r["pair_type"] or ""),
                "ratio_per_100": float(r["ratio_per_100"] or 0.0),
                "step_precision": float(r["step_precision"] or 1.0),
                "source": str(r["source"] or ""),
            }
        )
    if not rows:
        return pl.DataFrame(schema=RATIO_SAMPLE_SCHEMA)
    return pl.DataFrame(rows, schema=RATIO_SAMPLE_SCHEMA)


def load_special_resets(
    conn: sqlite3.Connection, now_ts: int, lookback_days: int = 90
) -> pl.DataFrame:
    """Load quota_special_resets (goodwill, user_credit, early_unscheduled) into Polars."""
    if not _table_exists(conn, "quota_special_resets"):
        return pl.DataFrame(schema=SPECIAL_RESET_SCHEMA)
    since_ts = now_ts - max(1, lookback_days) * 86400
    cur = conn.execute(
        """
        SELECT ts, provider, bucket_group, window_type, reset_kind, freed_pct, early_by_hours
        FROM quota_special_resets
        WHERE ts >= ?
        ORDER BY ts ASC
        """,
        (since_ts,),
    )
    rows = []
    for r in cur:
        ts_val = _to_epoch_seconds(r["ts"])
        if ts_val is None:
            continue
        rows.append(
            {
                "ts": ts_val,
                "provider": str(r["provider"] or ""),
                "bucket_group": str(r["bucket_group"] or "default"),
                "window_type": str(r["window_type"] or ""),
                "reset_kind": str(r["reset_kind"] or ""),
                "freed_pct": float(r["freed_pct"] or 0.0),
                "early_by_hours": float(r["early_by_hours"] or 0.0),
            }
        )
    if not rows:
        return pl.DataFrame(schema=SPECIAL_RESET_SCHEMA)
    return pl.DataFrame(rows, schema=SPECIAL_RESET_SCHEMA)


def upsert_derived_insight(
    db_path: str | Path,
    key: str,
    payload: dict[str, Any],
    *,
    engine: str = "polars+numpy",
    schema_version: int = 1,
    computed_at: int | None = None,
) -> None:
    """Atomically upsert a precomputed JSON payload into derived_insights with WAL retry."""
    now_ts = computed_at if computed_at is not None else int(time.time())
    raw_json = json.dumps(payload, separators=(",", ":"))
    last_err: Exception | None = None
    for attempt in range(5):
        conn: sqlite3.Connection | None = None
        try:
            conn = sqlite3.connect(str(db_path), timeout=5.0)
            conn.execute("PRAGMA journal_mode=WAL;")
            conn.execute("PRAGMA busy_timeout=5000;")
            conn.execute(
                """
                CREATE TABLE IF NOT EXISTS derived_insights (
                    key TEXT PRIMARY KEY,
                    schema_version INTEGER NOT NULL DEFAULT 1,
                    computed_at INTEGER NOT NULL,
                    engine TEXT NOT NULL DEFAULT 'polars+numpy',
                    payload_json TEXT NOT NULL
                )
                """
            )
            conn.execute(
                """
                INSERT INTO derived_insights (key, schema_version, computed_at, engine, payload_json)
                VALUES (?, ?, ?, ?, ?)
                ON CONFLICT(key) DO UPDATE SET
                    schema_version = excluded.schema_version,
                    computed_at = excluded.computed_at,
                    engine = excluded.engine,
                    payload_json = excluded.payload_json
                """,
                (key, schema_version, now_ts, engine, raw_json),
            )
            conn.commit()
            return
        except sqlite3.OperationalError as exc:
            last_err = exc
            time.sleep(0.15 * (attempt + 1))
        finally:
            if conn is not None:
                conn.close()
    if last_err is not None:
        raise last_err
