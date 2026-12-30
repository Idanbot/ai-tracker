"""Vectorized Monte Carlo probabilistic quota trajectory forecaster (Polars + NumPy + SciPy)."""

from __future__ import annotations

import hashlib
import math
from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Any
from zoneinfo import ZoneInfo

import numpy as np
import polars as pl
from scipy import stats

from .burn_profile import ProviderBurnProfile


@dataclass(frozen=True)
class WindowSpec:
    name: str  # "5h" | "weekly" | "monthly"
    has_col: str
    used_col: str
    reset_col: str
    default_duration_sec: int
    step_minutes: int
    half_life_days: float
    prior_rate_per_int_hr: float


WINDOW_SPECS: tuple[WindowSpec, ...] = (
    WindowSpec("5h", "has_5h_window", "used_5h_pct", "reset_5h_at", 5 * 3600, 15, 2.0, 6.5),
    WindowSpec(
        "weekly", "has_weekly_window", "used_weekly_pct", "reset_weekly_at", 7 * 86400, 60, 10.0, 0.65
    ),
    WindowSpec(
        "monthly",
        "has_monthly_window",
        "used_monthly_pct",
        "reset_monthly_at",
        30 * 86400,
        180,
        21.0,
        0.18,
    ),
)


def _select_authoritative_buckets(snaps_df: pl.DataFrame) -> list[tuple[str, str]]:
    """Mirror Go hub filtering: omit shadow local_jsonl buckets when official_poll exists."""
    if snaps_df.is_empty():
        return []
    official_provs = set(
        snaps_df.filter(pl.col("source").is_in(["official_poll", "manual_calibrated"]))["provider"]
        .unique()
        .to_list()
    )
    filtered = snaps_df.filter(
        ~(
            (pl.col("source") == "local_jsonl")
            & (pl.col("provider").is_in(list(official_provs)))
        )
    )
    if filtered.is_empty():
        return []
    pairs = (
        filtered.select(["provider", "bucket_group"])
        .unique()
        .sort(["provider", "bucket_group"])
        .iter_rows()
    )
    return [(str(p), str(b)) for p, b in pairs]


def _intensity_integral(
    start_ts: int, end_ts: int, profile: ProviderBurnProfile, tz: ZoneInfo
) -> float:
    """Integrate the learned 7x24 burn intensity between start_ts and end_ts (in intensity-hours)."""
    if end_ts <= start_ts:
        return 0.0
    total_sec = end_ts - start_ts
    # Choose step <= 1h for exactness, <= 3h for very long spans
    step_sec = 900 if total_sec <= 6 * 3600 else (3600 if total_sec <= 14 * 86400 else 3 * 3600)
    t = start_ts
    acc = 0.0
    while t < end_ts:
        nxt = min(end_ts, t + step_sec)
        mid = (t + nxt) // 2
        dt = datetime.fromtimestamp(mid, tz=UTC).astimezone(tz)
        hrs = (nxt - t) / 3600.0
        acc += float(profile.intensity[dt.weekday(), dt.hour]) * hrs
        t = nxt
    return acc


def _calibrate_bucket_rate(
    bucket_snaps: pl.DataFrame,
    spec: WindowSpec,
    profile: ProviderBurnProfile,
    tz: ZoneInfo,
    now_ts: int,
    current_pct: float,
    cycle_start_ts: int,
) -> tuple[float, float, int]:
    """
    Estimate calibrated pct burn per unit intensity-hour and regime log-volatility sigma
    using exponentially recency-weighted snapshot deltas + current-cycle pace.
    Returns (rate_per_int_hr, regime_sigma, deltas_used).
    """
    sub = bucket_snaps.filter(pl.col(spec.has_col) == 1).sort(["ts", "id"])
    rows = list(
        sub.select(["ts", spec.used_col, spec.reset_col]).iter_rows()
    )

    rates: list[float] = []
    weights: list[float] = []
    for i in range(1, len(rows)):
        t0, u0, r0 = int(rows[i - 1][0]), float(rows[i - 1][1]), rows[i - 1][2]
        t1, u1, r1 = int(rows[i][0]), float(rows[i][1]), rows[i][2]
        dt_sec = t1 - t0
        if dt_sec < 300 or dt_sec > 7 * 86400:
            continue
        # Skip window resets or cap saturation intervals (when already pinned at 100%)
        if u0 >= 99.0 or u1 + 1.5 < u0:
            continue
        if r0 is not None and r1 is not None and abs(int(r1) - int(r0)) > 1800:
            continue
        delta_pct = max(0.0, u1 - u0)
        int_hrs = _intensity_integral(t0, t1, profile, tz)
        if int_hrs < 0.08:
            continue
        rate = delta_pct / int_hrs
        # Guard against impossible measurement noise
        max_sane = 45.0 if spec.name == "5h" else (8.0 if spec.name == "weekly" else 2.5)
        if rate > max_sane:
            continue
        age_days = max(0.0, (now_ts - t1) / 86400.0)
        recency_w = math.exp(-math.log(2.0) * age_days / spec.half_life_days)
        # Weight longer intervals slightly higher (more signal, less rounding jitter)
        dur_w = min(3.0, math.sqrt(int_hrs))
        rates.append(rate)
        weights.append(recency_w * dur_w)

    # Also compute current-cycle average rate as a strong anchor when cycle has meaningful progress.
    # If a sudden goodwill or user-credit reset happened recently inside this cycle, require enough
    # post-reset intensity-hours so a fresh reset to 0% doesn't pull the rate artificially down.
    elapsed_int_hrs = _intensity_integral(cycle_start_ts, now_ts, profile, tz)
    cycle_rate: float | None = None
    min_cycle_hrs = 0.4 if spec.name == "5h" else 4.0
    if elapsed_int_hrs >= min_cycle_hrs and current_pct > 0:
        cycle_rate = current_pct / elapsed_int_hrs

    deltas_used = len(rates)
    if deltas_used >= 2:
        r_arr = np.asarray(rates, dtype=np.float64)
        w_arr = np.asarray(weights, dtype=np.float64)
        w_sum = float(w_arr.sum())
        hist_rate = float(np.sum(r_arr * w_arr) / w_sum) if w_sum > 0 else spec.prior_rate_per_int_hr
        if cycle_rate is not None:
            # Blend recent-cycle reality (up to 35% as post-reset span grows) with history
            cycle_w = min(0.35, 0.35 * min(1.0, elapsed_int_hrs / max(min_cycle_hrs * 3.0, 1.0)))
            blended_rate = (1.0 - cycle_w) * hist_rate + cycle_w * cycle_rate
        else:
            blended_rate = hist_rate

        # Estimate empirical regime volatility from positive interval rates using SciPy/NumPy
        pos = r_arr[r_arr > 1e-4]
        if pos.size >= 4:
            # Robust IQR-based log-sigma avoids outlier inflation
            q25, q75 = np.percentile(pos, [25, 75])
            if q25 > 0 and q75 > q25:
                iqr_sigma = float(np.log(q75 / q25) / (2.0 * stats.norm.ppf(0.75)))
                # Regime sigma is damped relative to hourly noise (multi-hour aggregation smooths bursts)
                regime_sigma = float(np.clip(iqr_sigma * 0.45, 0.18, 0.65))
            else:
                regime_sigma = 0.32
        else:
            regime_sigma = 0.35
    elif cycle_rate is not None:
        blended_rate = cycle_rate
        regime_sigma = 0.40
    else:
        blended_rate = spec.prior_rate_per_int_hr if current_pct > 0 else 0.0
        regime_sigma = 0.42

    return max(0.0, blended_rate), regime_sigma, deltas_used


def _ratio_band_for_bucket(
    ratios_df: pl.DataFrame, provider: str, bucket_group: str, pair_type: str
) -> dict[str, float] | None:
    if ratios_df.is_empty():
        return None
    sub = ratios_df.filter(
        (pl.col("provider") == provider)
        & (pl.col("bucket_group") == bucket_group)
        & (pl.col("pair_type") == pair_type)
        & (pl.col("ratio_per_100") > 0)
    )
    if sub.is_empty():
        return None
    vals = sub["ratio_per_100"].to_numpy()
    if vals.size == 1:
        v = float(vals[0])
        return {"low": round(v * 0.85, 2), "mid": round(v, 2), "high": round(v * 1.15, 2)}
    q20, q50, q80 = np.percentile(vals, [20, 50, 80])
    return {
        "low": round(float(q20), 2),
        "mid": round(float(q50), 2),
        "high": round(float(q80), 2),
    }


def _deterministic_seed(provider: str, bucket_group: str, window: str, now_ts: int) -> int:
    # Stable within each 15-minute bucket so repeated UI polls don't jitter numbers
    slot = now_ts // 900
    digest = hashlib.sha256(f"{provider}|{bucket_group}|{window}|{slot}".encode()).digest()
    return int.from_bytes(digest[:8], "little") % (2**32 - 1)


def _iso_utc(ts: int) -> str:
    return datetime.fromtimestamp(ts, tz=UTC).strftime("%Y-%m-%dT%H:%M:%SZ")


def simulate_bucket_window(
    *,
    provider: str,
    display_name: str,
    bucket_group: str,
    spec: WindowSpec,
    bucket_snaps: pl.DataFrame,
    profile: ProviderBurnProfile,
    ratios_df: pl.DataFrame,
    special_resets_df: pl.DataFrame | None = None,
    tz_name: str,
    now_ts: int,
    simulations: int = 2000,
) -> dict[str, Any] | None:
    """Run vectorized Monte Carlo trajectory simulation for one (provider, bucket, window)."""
    sub = bucket_snaps.filter(pl.col(spec.has_col) == 1).sort(["ts", "id"])
    if sub.is_empty():
        return None

    latest = sub.tail(1).to_dicts()[0]
    current_pct = float(np.clip(float(latest[spec.used_col]), 0.0, 100.0))
    reset_at = latest[spec.reset_col]
    snap_ts = int(latest["ts"])

    if reset_at is None or int(reset_at) <= 86400:
        # Idle 5h window with no active reset timer: nothing to forecast beyond flat 0
        if spec.name == "5h" and current_pct < 0.5:
            return None
        reset_ts = now_ts + spec.default_duration_sec
    else:
        reset_ts = int(reset_at)
        if reset_ts <= now_ts:
            # Reset already elapsed since last poll; project from 0 over next fresh cycle
            current_pct = 0.0
            while reset_ts <= now_ts:
                reset_ts += spec.default_duration_sec

    try:
        tz = ZoneInfo(tz_name)
    except Exception:
        tz_name = "UTC"
        tz = ZoneInfo("UTC")

    cycle_start_ts = reset_ts - spec.default_duration_sec
    special_resets_in_cycle = 0
    bonus_freed_in_cycle = 0.0
    if special_resets_df is not None and not special_resets_df.is_empty():
        sr_sub = special_resets_df.filter(
            (pl.col("provider") == provider)
            & (pl.col("bucket_group") == bucket_group)
            & (pl.col("window_type") == spec.name)
            & (pl.col("ts") > cycle_start_ts)
            & (pl.col("ts") <= now_ts)
        )
        if not sr_sub.is_empty():
            special_resets_in_cycle = sr_sub.height
            bonus_freed_in_cycle = float(sr_sub["freed_pct"].sum() or 0.0)
            latest_sr_ts = int(sr_sub["ts"].max())  # type: ignore[arg-type]
            if latest_sr_ts > cycle_start_ts:
                cycle_start_ts = latest_sr_ts

    remaining_sec = max(60, reset_ts - now_ts)
    step_sec = spec.step_minutes * 60
    num_steps = max(1, math.ceil(remaining_sec / step_sec))
    if num_steps > 260:
        step_sec = math.ceil(remaining_sec / 260)
        num_steps = math.ceil(remaining_sec / step_sec)

    # Build step timeline: t_0 = now_ts ... t_K = reset_ts
    ts_grid = [min(reset_ts, now_ts + k * step_sec) for k in range(num_steps + 1)]
    if ts_grid[-1] < reset_ts:
        ts_grid.append(reset_ts)
        num_steps += 1

    # Compute local (weekday, hour) intensity and active probability for each step
    step_dt_hrs = np.empty(num_steps, dtype=np.float64)
    step_intensity = np.empty(num_steps, dtype=np.float64)
    step_active_p = np.empty(num_steps, dtype=np.float64)
    for k in range(num_steps):
        t0, t1 = ts_grid[k], ts_grid[k + 1]
        hrs = max(1e-6, (t1 - t0) / 3600.0)
        mid_dt = datetime.fromtimestamp((t0 + t1) // 2, tz=UTC).astimezone(tz)
        wd, hr = mid_dt.weekday(), mid_dt.hour
        step_dt_hrs[k] = hrs
        step_intensity[k] = float(profile.intensity[wd, hr]) * hrs
        # Scale hourly active probability smoothly to step length: 1 - (1 - p)^hrs
        p_hr = float(profile.active_prob[wd, hr])
        step_active_p[k] = float(np.clip(1.0 - (1.0 - p_hr) ** max(0.25, hrs), 0.02, 0.99))

    remaining_int_hrs = float(step_intensity.sum())
    cal_rate, regime_sigma, deltas_used = _calibrate_bucket_rate(
        bucket_snaps=bucket_snaps,
        spec=spec,
        profile=profile,
        tz=tz,
        now_ts=now_ts,
        current_pct=current_pct,
        cycle_start_ts=cycle_start_ts,
    )

    n_sim = max(200, min(10000, int(simulations)))
    rng = np.random.default_rng(_deterministic_seed(provider, bucket_group, spec.name, now_ts))

    if current_pct >= 99.5 or cal_rate <= 1e-6:
        # Flat deterministic trajectory (either already capped or completely idle)
        cum = np.full((n_sim, num_steps + 1), current_pct, dtype=np.float64)
    else:
        # 1. Trajectory-level regime multiplier (captures sprint weeks vs calm weeks, E[regime] == 1)
        regime_mu = -0.5 * (regime_sigma**2)
        regime = rng.lognormal(mean=regime_mu, sigma=regime_sigma, size=(n_sim, 1))

        # 2. Per-step stochastic activity (Bernoulli) x empirical burst multiplier
        # Normalized so E[active * burst] == 1.0 at every step, preserving calibrated mean burn!
        active_mask = (rng.random((n_sim, num_steps)) < step_active_p[None, :]).astype(np.float64)
        burst_idx = rng.integers(0, profile.burst_multipliers.size, size=(n_sim, num_steps))
        bursts = profile.burst_multipliers[burst_idx]
        mean_burst = max(1e-6, float(np.mean(profile.burst_multipliers)))
        # Conditional scale so E[active_mask * (bursts / (p * mean_burst))] == 1.0
        step_stochastic = active_mask * (bursts / (step_active_p[None, :] * mean_burst))

        # Expected deterministic burn at each step
        step_expected = cal_rate * step_intensity[None, :]
        # Blend 25% smooth baseline + 75% bursty empirical draw to prevent unrealistic zero-variance
        step_burns = step_expected * regime * (0.25 + 0.75 * step_stochastic)
        cum_steps = np.minimum(100.0, current_pct + np.cumsum(step_burns, axis=1))
        start_col = np.full((n_sim, 1), current_pct, dtype=np.float64)
        cum = np.concatenate([start_col, cum_steps], axis=1)

    # Quantile envelopes across trajectories at each timestamp
    qs = np.percentile(cum, [10, 25, 50, 75, 90], axis=0)  # shape (5, num_steps+1)

    # Downsample trajectory points evenly to <= 36 points while always keeping first & last
    max_pts = 36
    if len(ts_grid) <= max_pts:
        indices = list(range(len(ts_grid)))
    else:
        raw_idx = np.linspace(0, len(ts_grid) - 1, max_pts)
        indices = sorted({int(round(i)) for i in raw_idx})
        if indices[0] != 0:
            indices.insert(0, 0)
        if indices[-1] != len(ts_grid) - 1:
            indices.append(len(ts_grid) - 1)

    points = [
        {
            "ts": _iso_utc(ts_grid[idx]),
            "p10": round(float(qs[0, idx]), 1),
            "p25": round(float(qs[1, idx]), 1),
            "p50": round(float(qs[2, idx]), 1),
            "p75": round(float(qs[3, idx]), 1),
            "p90": round(float(qs[4, idx]), 1),
        }
        for idx in indices
    ]

    end_vals = cum[:, -1]
    hit_mask = np.any(cum >= 99.5, axis=1)
    hit_100_prob = float(np.mean(hit_mask) * 100.0)
    expected_unused = float(np.mean(np.maximum(0.0, 100.0 - end_vals)))

    # Extract hit timestamps for P90 (fast/sprint burn), P50 (median), and P10 (conservative burn)
    def quantile_hit_info(curve: np.ndarray) -> tuple[str | None, float | None]:
        if current_pct >= 99.5:
            return _iso_utc(now_ts), 0.0
        hits = np.flatnonzero(curve >= 99.5)
        if hits.size == 0:
            return None, None
        idx = int(hits[0])
        hit_ts = ts_grid[idx]
        hrs = max(0.0, (hit_ts - now_ts) / 3600.0)
        return _iso_utc(hit_ts), round(hrs, 1)

    p90_hit_at, p90_hit_hrs = quantile_hit_info(qs[4])  # earliest likely cap (sprint)
    p50_hit_at, p50_hit_hrs = quantile_hit_info(qs[2])  # median cap
    p10_hit_at, p10_hit_hrs = quantile_hit_info(qs[0])  # conservative cap

    p10_end = float(qs[0, -1])
    p25_end = float(qs[1, -1])
    p50_end = float(qs[2, -1])
    p75_end = float(qs[3, -1])
    p90_end = float(qs[4, -1])

    if current_pct >= 99.5:
        risk_level = "limit_hit"
    elif cal_rate <= 1e-6 and current_pct < 0.5:
        risk_level = "idle"
    elif hit_100_prob >= 65.0:
        risk_level = "high_risk"
    elif hit_100_prob >= 30.0:
        risk_level = "moderate_risk"
    elif spec.name != "5h" and p50_end < 70.0 and hit_100_prob < 20.0:
        risk_level = "underuse_likely"
    else:
        risk_level = "on_track"

    # Optional: translate remaining weekly/monthly % into 5h-blocks-to-deplete band
    blocks_5h: dict[str, float] | None = None
    if spec.name in ("weekly", "monthly"):
        pair = "5h_to_weekly" if spec.name == "weekly" else "5h_to_monthly"
        rband = _ratio_band_for_bucket(ratios_df, provider, bucket_group, pair)
        if rband and rband["mid"] > 0:
            rem_pct = max(0.0, 100.0 - current_pct)
            blocks_5h = {
                "low": round(rem_pct / max(0.1, rband["high"]), 2),
                "mid": round(rem_pct / max(0.1, rband["mid"]), 2),
                "high": round(rem_pct / max(0.1, rband["low"]), 2),
            }

    return {
        "provider": provider,
        "display_name": display_name,
        "bucket_group": bucket_group,
        "window": spec.name,
        "current_pct": round(current_pct, 1),
        "snapshot_at": _iso_utc(snap_ts),
        "reset_at": _iso_utc(reset_ts),
        "hours_remaining": round(remaining_sec / 3600.0, 1),
        "hit_100_probability": round(hit_100_prob, 1),
        "p10_end_pct": round(p10_end, 1),
        "p25_end_pct": round(p25_end, 1),
        "p50_end_pct": round(p50_end, 1),
        "p75_end_pct": round(p75_end, 1),
        "p90_end_pct": round(p90_end, 1),
        "expected_unused_pct": round(expected_unused, 1),
        "p90_hit_at": p90_hit_at,
        "p90_hit_hours": p90_hit_hrs,
        "p50_hit_at": p50_hit_at,
        "p50_hit_hours": p50_hit_hrs,
        "p10_hit_at": p10_hit_at,
        "p10_hit_hours": p10_hit_hrs,
        "risk_level": risk_level,
        "five_h_blocks_to_deplete": blocks_5h,
        "points": points,
        "diagnostics": {
            "simulations": n_sim,
            "calibrated_rate_per_intensity_hr": round(cal_rate, 3),
            "regime_sigma": round(regime_sigma, 3),
            "snapshot_deltas_used": deltas_used,
            "event_days_used": profile.sample_days,
            "remaining_intensity_hours": round(remaining_int_hrs, 1),
            "special_resets_in_cycle": special_resets_in_cycle,
            "bonus_freed_in_cycle_pct": round(bonus_freed_in_cycle, 1),
        },
    }


def compute_probabilistic_forecasts(
    snaps_df: pl.DataFrame,
    ratios_df: pl.DataFrame,
    profiles: dict[str, ProviderBurnProfile],
    display_names: dict[str, str],
    tz_name: str,
    now_ts: int,
    simulations: int = 2000,
    enabled_providers: set[str] | None = None,
    special_resets_df: pl.DataFrame | None = None,
) -> list[dict[str, Any]]:
    """Run Monte Carlo simulations across all authoritative (provider, bucket, window) tuples."""
    buckets = _select_authoritative_buckets(snaps_df)
    results: list[dict[str, Any]] = []
    for prov, bucket in buckets:
        if enabled_providers and prov not in enabled_providers:
            continue
        b_snaps = snaps_df.filter(
            (pl.col("provider") == prov) & (pl.col("bucket_group") == bucket)
        )
        profile = profiles.get(prov) or profiles["all"]
        disp = display_names.get(prov, prov.title())
        for spec in WINDOW_SPECS:
            fc = simulate_bucket_window(
                provider=prov,
                display_name=disp,
                bucket_group=bucket,
                spec=spec,
                bucket_snaps=b_snaps,
                profile=profile,
                ratios_df=ratios_df,
                special_resets_df=special_resets_df,
                tz_name=tz_name,
                now_ts=now_ts,
                simulations=simulations,
            )
            if fc is not None:
                results.append(fc)
    return results
