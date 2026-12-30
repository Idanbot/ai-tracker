"""Empirical 7x24 (weekday x hour) burn intensity profiler powered by Polars."""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import UTC, datetime, timedelta
from typing import Any
from zoneinfo import ZoneInfo

import numpy as np
import polars as pl

WEEKDAY_NAMES = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]


@dataclass
class ProviderBurnProfile:
    provider: str
    timezone: str
    sample_days: int
    total_events: int
    active_hours_observed: int
    # 7 (Mon=0..Sun=6) x 24 normalized intensity matrix (mean over 168 cells == 1.0)
    intensity: np.ndarray
    # 7 x 24 empirical probability of any coding activity in that (weekday, hour)
    active_prob: np.ndarray
    # 7 x 24 normalized weighted-token mass (for UI tooltips / heatmap intensity)
    hourly_share_pct: np.ndarray
    # 7 weekday percentage shares summing to 100
    weekday_shares_pct: list[float]
    peak_hours: list[int]
    quiet_hours: list[int]
    # Empirical positive hourly burn ratios relative to slot mean (for Monte Carlo burst sampling)
    burst_multipliers: np.ndarray = field(default_factory=lambda: np.array([1.0], dtype=np.float64))

    def to_dict(self) -> dict[str, Any]:
        return {
            "provider": self.provider,
            "timezone": self.timezone,
            "sample_days": self.sample_days,
            "total_events": self.total_events,
            "active_hours_observed": self.active_hours_observed,
            "weekdays": WEEKDAY_NAMES,
            "intensity_matrix": [
                [round(float(v), 3) for v in row] for row in self.intensity
            ],
            "active_prob_matrix": [
                [round(float(v), 3) for v in row] for row in self.active_prob
            ],
            "hourly_share_matrix": [
                [round(float(v), 3) for v in row] for row in self.hourly_share_pct
            ],
            "weekday_shares_pct": [round(float(v), 1) for v in self.weekday_shares_pct],
            "peak_hours": self.peak_hours,
            "quiet_hours": self.quiet_hours,
        }


def _fallback_profile(
    provider: str,
    tz_name: str,
    active_start: int = 9,
    active_end: int = 24,
) -> ProviderBurnProfile:
    """Construct a smooth waking-hours prior when no event history exists."""
    intensity = np.full((7, 24), 0.08, dtype=np.float64)
    active_prob = np.full((7, 24), 0.04, dtype=np.float64)
    for h in range(24):
        in_wake = (
            (active_start <= h < active_end)
            if active_start < active_end
            else (h >= active_start or h < active_end)
        )
        if in_wake:
            intensity[:, h] = 1.0
            active_prob[:, h] = 0.35
    total = float(intensity.sum())
    if total > 0:
        intensity = intensity * (168.0 / total)
    share = (intensity / float(intensity.sum())) * 100.0
    peak_hours = [h for h in range(24) if float(intensity[:, h].mean()) >= 1.1][:4]
    quiet_hours = [h for h in range(24) if float(intensity[:, h].mean()) <= 0.25][:6]
    return ProviderBurnProfile(
        provider=provider,
        timezone=tz_name,
        sample_days=0,
        total_events=0,
        active_hours_observed=0,
        intensity=intensity,
        active_prob=active_prob,
        hourly_share_pct=share,
        weekday_shares_pct=[round(100.0 / 7.0, 1)] * 7,
        peak_hours=peak_hours,
        quiet_hours=quiet_hours,
        burst_multipliers=np.array([0.5, 0.8, 1.0, 1.3, 1.8], dtype=np.float64),
    )


def _compute_single_profile(
    df: pl.DataFrame,
    provider: str,
    tz_name: str,
    now_ts: int,
    active_start: int,
    active_end: int,
) -> ProviderBurnProfile:
    if df.is_empty():
        return _fallback_profile(provider, tz_name, active_start, active_end)

    try:
        tz = ZoneInfo(tz_name)
    except Exception:
        tz_name = "UTC"
        tz = ZoneInfo("UTC")

    # Vectorized Polars transformation: weighted token burn + local weekday (0=Mon..6=Sun) & hour
    enriched = (
        df.with_columns(
            (
                pl.col("input_tokens").cast(pl.Float64)
                + 0.1 * pl.col("cached_input_tokens").cast(pl.Float64)
                + 4.0 * pl.col("output_tokens").cast(pl.Float64)
                + 4.0 * pl.col("reasoning_tokens").cast(pl.Float64)
            )
            .clip(lower_bound=1.0)
            .alias("weighted_burn"),
            pl.from_epoch(pl.col("ts"), time_unit="s")
            .dt.replace_time_zone("UTC")
            .dt.convert_time_zone(tz_name)
            .alias("local_dt"),
        )
        .with_columns(
            pl.col("local_dt").dt.date().alias("local_date"),
            (pl.col("local_dt").dt.weekday() - 1).cast(pl.Int32).alias("weekday"),
            pl.col("local_dt").dt.hour().cast(pl.Int32).alias("hour"),
        )
    )

    total_events = enriched.height
    min_ts = int(enriched["ts"].min())  # type: ignore[arg-type]
    start_dt = datetime.fromtimestamp(min_ts, tz=UTC).astimezone(tz)
    end_dt = datetime.fromtimestamp(now_ts, tz=UTC).astimezone(tz)
    start_date = start_dt.date()
    end_date = max(start_date, end_dt.date())
    sample_days = max(1, (end_date - start_date).days + 1)

    # Count how many times each weekday occurred in [start_date, end_date] for proper zero-padding
    weekday_counts = np.zeros(7, dtype=np.float64)
    cur_d = start_date
    while cur_d <= end_date:
        weekday_counts[cur_d.weekday()] += 1.0
        cur_d += timedelta(days=1)
    weekday_counts = np.maximum(weekday_counts, 1.0)

    # Aggregate into unique (local_date, weekday, hour) active hours using Polars
    hourly = enriched.group_by(["local_date", "weekday", "hour"]).agg(
        pl.col("weighted_burn").sum().alias("hour_burn"),
        pl.len().alias("hour_events"),
    )
    active_hours_observed = hourly.height

    # Winsorize extreme single-hour spikes at P98 so one runaway compaction doesn't distort 7x24 shape
    p98 = float(hourly["hour_burn"].quantile(0.98) or 1.0)
    cap_val = max(p98, 1.0)
    hourly = hourly.with_columns(pl.col("hour_burn").clip(upper_bound=cap_val).alias("burn_clipped"))

    # Aggregate into 7x24 cell totals & active-hour counts via Polars
    cell_agg = hourly.group_by(["weekday", "hour"]).agg(
        pl.col("burn_clipped").sum().alias("sum_burn"),
        pl.len().alias("active_count"),
    )

    raw_sum = np.zeros((7, 24), dtype=np.float64)
    raw_active = np.zeros((7, 24), dtype=np.float64)
    for row in cell_agg.iter_rows(named=True):
        wd = int(row["weekday"])
        hr = int(row["hour"])
        if 0 <= wd < 7 and 0 <= hr < 24:
            raw_sum[wd, hr] = float(row["sum_burn"])
            raw_active[wd, hr] = float(row["active_count"])

    # Unconditional mean per (weekday, hour) including zero-activity days
    raw_mean = raw_sum / weekday_counts[:, None]
    raw_prob = np.clip(raw_active / weekday_counts[:, None], 0.0, 1.0)

    # Empirical Bayes shrinkage toward hour-of-day marginal across all weekdays
    # (preserves true sleep hours near 0 while stabilizing sparse weekdays)
    total_days = float(weekday_counts.sum())
    hour_marginal_mean = raw_sum.sum(axis=0) / max(total_days, 1.0)
    hour_marginal_prob = np.clip(raw_active.sum(axis=0) / max(total_days, 1.0), 0.0, 1.0)

    prior_weeks = 2.5
    w_obs = weekday_counts[:, None]
    shrunk_mean = (w_obs * raw_mean + prior_weeks * hour_marginal_mean[None, :]) / (
        w_obs + prior_weeks
    )
    shrunk_prob = (w_obs * raw_prob + prior_weeks * hour_marginal_prob[None, :]) / (
        w_obs + prior_weeks
    )

    # Tiny floor (0.5% of average) so a historically quiet cell still allows rare late-night sessions
    overall_mean = float(shrunk_mean.mean())
    if overall_mean <= 0:
        return _fallback_profile(provider, tz_name, active_start, active_end)

    intensity = shrunk_mean / overall_mean
    # Re-normalize strictly to mean 1.0 (sum == 168.0)
    intensity = np.maximum(intensity, 0.015)
    intensity = intensity * (168.0 / float(intensity.sum()))
    active_prob = np.clip(shrunk_prob, 0.01, 0.98)

    hourly_share_pct = (intensity / float(intensity.sum())) * 100.0
    weekday_totals = intensity.sum(axis=1)
    weekday_shares_pct = [
        float(v / float(weekday_totals.sum()) * 100.0) for v in weekday_totals
    ]

    # Identify top peak hours (hour marginal > 1.25x average) and quiet hours (< 0.25x average)
    hr_profile = intensity.mean(axis=0)
    order_desc = np.argsort(-hr_profile)
    peak_hours = [int(h) for h in order_desc if hr_profile[h] >= 1.2][:4]
    if not peak_hours:
        peak_hours = [int(h) for h in order_desc[:3]]
    quiet_hours = [int(h) for h in range(24) if hr_profile[h] <= 0.25]

    # Collect normalized positive hourly burst multipliers for Monte Carlo empirical bootstrap
    # Each active hour's burn divided by the conditional mean of active hours
    active_burns = hourly["burn_clipped"].to_numpy()
    cond_mean = float(np.mean(active_burns)) if active_burns.size > 0 else 1.0
    if cond_mean > 0 and active_burns.size >= 5:
        bursts = np.clip(active_burns / cond_mean, 0.1, 6.0)
    else:
        bursts = np.array([0.5, 0.8, 1.0, 1.3, 1.8], dtype=np.float64)

    return ProviderBurnProfile(
        provider=provider,
        timezone=tz_name,
        sample_days=sample_days,
        total_events=total_events,
        active_hours_observed=active_hours_observed,
        intensity=intensity,
        active_prob=active_prob,
        hourly_share_pct=hourly_share_pct,
        weekday_shares_pct=weekday_shares_pct,
        peak_hours=peak_hours,
        quiet_hours=quiet_hours,
        burst_multipliers=bursts,
    )


def compute_burn_profiles(
    usage_df: pl.DataFrame,
    tz_name: str,
    now_ts: int,
    active_start: int = 9,
    active_end: int = 24,
    providers: list[str] | None = None,
) -> dict[str, ProviderBurnProfile]:
    """Compute empirical 7x24 burn profiles for 'all' and each individual provider."""
    profiles: dict[str, ProviderBurnProfile] = {}
    profiles["all"] = _compute_single_profile(
        usage_df, "all", tz_name, now_ts, active_start, active_end
    )

    seen_providers: set[str] = set(providers or [])
    if not usage_df.is_empty():
        seen_providers.update(
            str(p) for p in usage_df["provider"].unique().to_list() if p
        )

    for prov in sorted(seen_providers):
        sub = (
            usage_df.filter(pl.col("provider") == prov)
            if not usage_df.is_empty()
            else usage_df
        )
        # If a provider has very sparse events (<24 active hours), blend with 'all' profile
        prof = _compute_single_profile(sub, prov, tz_name, now_ts, active_start, active_end)
        if prof.active_hours_observed < 24 and profiles["all"].active_hours_observed >= 24:
            alpha = min(1.0, prof.active_hours_observed / 24.0)
            blended_int = alpha * prof.intensity + (1.0 - alpha) * profiles["all"].intensity
            blended_int = blended_int * (168.0 / float(blended_int.sum()))
            blended_prob = alpha * prof.active_prob + (1.0 - alpha) * profiles["all"].active_prob
            prof.intensity = blended_int
            prof.active_prob = np.clip(blended_prob, 0.01, 0.98)
            prof.hourly_share_pct = (blended_int / float(blended_int.sum())) * 100.0
            wd_tot = blended_int.sum(axis=1)
            prof.weekday_shares_pct = [float(v / float(wd_tot.sum()) * 100.0) for v in wd_tot]
        profiles[prov] = prof

    return profiles
