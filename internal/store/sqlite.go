package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Store wraps a pure-Go SQLite database for hub state, sessions, quotas, weights, and alerts.
type Store struct {
	mu sync.Mutex
	db *sql.DB
}

// Open creates or opens the SQLite database at path and applies migrations.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	for _, pragma := range []string{
		`PRAGMA journal_mode=WAL;`,
		`PRAGMA busy_timeout=5000;`,
		`PRAGMA foreign_keys=ON;`,
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("exec %s: %w", pragma, err)
		}
	}

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS usage_events (
			provider TEXT NOT NULL,
			event_id TEXT NOT NULL,
			ts INTEGER NOT NULL,
			client_app TEXT NOT NULL DEFAULT '',
			host_id TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			project TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT 'default',
			effort TEXT NOT NULL DEFAULT 'default',
			input_tokens INTEGER NOT NULL DEFAULT 0,
			cached_input_tokens INTEGER NOT NULL DEFAULT 0,
			output_tokens INTEGER NOT NULL DEFAULT 0,
			reasoning_tokens INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			tool_calls INTEGER NOT NULL DEFAULT 0,
			estimated_5h_pct REAL NOT NULL DEFAULT 0,
			estimated_weekly_pct REAL NOT NULL DEFAULT 0,
			api_equiv_usd REAL NOT NULL DEFAULT 0,
			PRIMARY KEY (provider, event_id)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_usage_events_prov_ts ON usage_events(provider, ts);`,
		`CREATE INDEX IF NOT EXISTS idx_usage_events_ts ON usage_events(ts);`,

		`CREATE TABLE IF NOT EXISTS quota_snapshots (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			provider TEXT NOT NULL,
			bucket_group TEXT NOT NULL DEFAULT 'default',
			plan_type TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL,
			has_5h_window INTEGER NOT NULL DEFAULT 0,
			used_5h_pct REAL NOT NULL DEFAULT 0,
			reset_5h_at INTEGER,
			window_5h_mins INTEGER NOT NULL DEFAULT 300,
			has_weekly_window INTEGER NOT NULL DEFAULT 0,
			used_weekly_pct REAL NOT NULL DEFAULT 0,
			reset_weekly_at INTEGER,
			window_weekly_mins INTEGER NOT NULL DEFAULT 10080,
			has_monthly_window INTEGER NOT NULL DEFAULT 0,
			used_monthly_pct REAL NOT NULL DEFAULT 0,
			reset_monthly_at INTEGER,
			reset_credits_count INTEGER NOT NULL DEFAULT 0,
			reset_credits_summary TEXT NOT NULL DEFAULT '',
			raw_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_quota_prov_bucket_ts ON quota_snapshots(provider, bucket_group, ts);`,

		`CREATE TABLE IF NOT EXISTS external_usage_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			provider TEXT NOT NULL,
			bucket_group TEXT NOT NULL DEFAULT 'default',
			window_type TEXT NOT NULL,
			delta_pct REAL NOT NULL,
			note TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_external_prov_ts ON external_usage_events(provider, ts);`,

		`CREATE TABLE IF NOT EXISTS model_weights (
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			effort TEXT NOT NULL,
			pct_5h_per_1m_weighted REAL NOT NULL,
			pct_weekly_per_1m_weighted REAL NOT NULL,
			samples_seen INTEGER NOT NULL DEFAULT 0,
			confidence REAL NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (provider, model, effort)
		);`,

		`CREATE TABLE IF NOT EXISTS provider_window_ratios (
			provider TEXT NOT NULL,
			bucket_group TEXT NOT NULL,
			weekly_pct_per_full_5h REAL NOT NULL,
			samples_seen INTEGER NOT NULL DEFAULT 0,
			confidence REAL NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (provider, bucket_group)
		);`,

		`CREATE TABLE IF NOT EXISTS provider_health (
			provider TEXT PRIMARY KEY,
			auth_ok INTEGER NOT NULL DEFAULT 1,
			circuit_open INTEGER NOT NULL DEFAULT 0,
			last_poll_at INTEGER,
			last_success_at INTEGER,
			last_error TEXT NOT NULL DEFAULT '',
			schema_drift_detected INTEGER NOT NULL DEFAULT 0,
			installed_cli_version TEXT NOT NULL DEFAULT '',
			latest_cli_version TEXT NOT NULL DEFAULT '',
			update_available INTEGER NOT NULL DEFAULT 0,
			last_version_check_at INTEGER
		);`,

		`CREATE TABLE IF NOT EXISTS alerts_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			dedupe_key TEXT NOT NULL UNIQUE,
			ts INTEGER NOT NULL,
			provider TEXT NOT NULL,
			rule TEXT NOT NULL,
			severity TEXT NOT NULL,
			title TEXT NOT NULL,
			body TEXT NOT NULL,
			status TEXT NOT NULL,
			sent_at INTEGER
		);`,
		`CREATE INDEX IF NOT EXISTS idx_alerts_ts ON alerts_log(ts DESC);`,

		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value_json TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS cursors (
			source_name TEXT PRIMARY KEY,
			cursor_value TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS activity_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			level TEXT NOT NULL,
			provider TEXT NOT NULL DEFAULT 'system',
			source TEXT NOT NULL DEFAULT 'system',
			summary TEXT NOT NULL,
			details TEXT NOT NULL DEFAULT '',
			acknowledged_at INTEGER
		);`,
		`CREATE INDEX IF NOT EXISTS idx_activity_logs_ts ON activity_logs(ts DESC, id DESC);`,

		`CREATE TABLE IF NOT EXISTS provider_account_summary (
			provider TEXT PRIMARY KEY,
			lifetime_tokens INTEGER NOT NULL DEFAULT 0,
			peak_daily_tokens INTEGER NOT NULL DEFAULT 0,
			longest_turn_sec INTEGER NOT NULL DEFAULT 0,
			current_streak_days INTEGER NOT NULL DEFAULT 0,
			longest_streak_days INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS provider_daily_totals (
			provider TEXT NOT NULL,
			day TEXT NOT NULL,
			tokens INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (provider, day)
		);`,

		`CREATE TABLE IF NOT EXISTS subscription_plans (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			provider TEXT NOT NULL,
			plan_name TEXT NOT NULL DEFAULT '',
			monthly_price_usd REAL NOT NULL DEFAULT 0,
			start_month TEXT NOT NULL,
			end_month TEXT NOT NULL DEFAULT '',
			is_present INTEGER NOT NULL DEFAULT 0,
			note TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_subscription_plans_provider ON subscription_plans(provider, start_month);`,
	}

	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	// Safe additive column migrations for existing DBs created before reset credits and alert grouping support.
	for _, alter := range []string{
		`ALTER TABLE quota_snapshots ADD COLUMN reset_credits_count INTEGER NOT NULL DEFAULT 0;`,
		`ALTER TABLE quota_snapshots ADD COLUMN reset_credits_summary TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE alerts_log ADD COLUMN bucket_group TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE alerts_log ADD COLUMN hold_until INTEGER;`,
		`ALTER TABLE activity_logs ADD COLUMN acknowledged_at INTEGER;`,
	} {
		_, _ = s.db.Exec(alter)
	}
	return nil
}

// InsertUsageEvent inserts an event idempotently. Returns true if newly inserted.
func (s *Store) InsertUsageEvent(e UsageEvent) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Model == "" {
		e.Model = "default"
	}
	if e.Effort == "" {
		e.Effort = "default"
	}
	res, err := s.db.Exec(`
		INSERT OR IGNORE INTO usage_events (
			provider, event_id, ts, client_app, host_id, session_id, project,
			model, effort, input_tokens, cached_input_tokens, output_tokens,
			reasoning_tokens, duration_ms, tool_calls,
			estimated_5h_pct, estimated_weekly_pct, api_equiv_usd
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Provider, e.EventID, e.TS.UTC().Unix(), e.ClientApp, e.HostID, e.SessionID, e.Project,
		e.Model, e.Effort, e.InputTokens, e.CachedInputTokens, e.OutputTokens,
		e.ReasoningTokens, e.DurationMS, e.ToolCalls,
		e.Estimated5hPct, e.EstimatedWeeklyPct, e.APIEquivUSD,
	)
	if err != nil {
		return false, err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}

// ListUsageEventsSince returns events with ts >= since ordered ascending by ts.
// If provider is non-empty, filters by provider.
func (s *Store) ListUsageEventsSince(provider string, since time.Time) ([]UsageEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		rows *sql.Rows
		err  error
	)
	if provider == "" {
		rows, err = s.db.Query(`
			SELECT provider, event_id, ts, client_app, host_id, session_id, project,
			       model, effort, input_tokens, cached_input_tokens, output_tokens,
			       reasoning_tokens, duration_ms, tool_calls,
			       estimated_5h_pct, estimated_weekly_pct, api_equiv_usd
			FROM usage_events WHERE ts >= ? ORDER BY ts ASC, event_id ASC`, since.UTC().Unix())
	} else {
		rows, err = s.db.Query(`
			SELECT provider, event_id, ts, client_app, host_id, session_id, project,
			       model, effort, input_tokens, cached_input_tokens, output_tokens,
			       reasoning_tokens, duration_ms, tool_calls,
			       estimated_5h_pct, estimated_weekly_pct, api_equiv_usd
			FROM usage_events WHERE provider = ? AND ts >= ? ORDER BY ts ASC, event_id ASC`,
			provider, since.UTC().Unix())
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []UsageEvent
	for rows.Next() {
		var e UsageEvent
		var ts int64
		if err := rows.Scan(
			&e.Provider, &e.EventID, &ts, &e.ClientApp, &e.HostID, &e.SessionID, &e.Project,
			&e.Model, &e.Effort, &e.InputTokens, &e.CachedInputTokens, &e.OutputTokens,
			&e.ReasoningTokens, &e.DurationMS, &e.ToolCalls,
			&e.Estimated5hPct, &e.EstimatedWeeklyPct, &e.APIEquivUSD,
		); err != nil {
			return nil, err
		}
		e.TS = time.Unix(ts, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListUsageEventsBetween returns events for provider in (start, end].
func (s *Store) ListUsageEventsBetween(provider string, start, end time.Time) ([]UsageEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT provider, event_id, ts, client_app, host_id, session_id, project,
		       model, effort, input_tokens, cached_input_tokens, output_tokens,
		       reasoning_tokens, duration_ms, tool_calls,
		       estimated_5h_pct, estimated_weekly_pct, api_equiv_usd
		FROM usage_events WHERE provider = ? AND ts > ? AND ts <= ? ORDER BY ts ASC`,
		provider, start.UTC().Unix(), end.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []UsageEvent
	for rows.Next() {
		var e UsageEvent
		var ts int64
		if err := rows.Scan(
			&e.Provider, &e.EventID, &ts, &e.ClientApp, &e.HostID, &e.SessionID, &e.Project,
			&e.Model, &e.Effort, &e.InputTokens, &e.CachedInputTokens, &e.OutputTokens,
			&e.ReasoningTokens, &e.DurationMS, &e.ToolCalls,
			&e.Estimated5hPct, &e.EstimatedWeeklyPct, &e.APIEquivUSD,
		); err != nil {
			return nil, err
		}
		e.TS = time.Unix(ts, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// CountSessionsSince returns distinct session counts grouped by provider, client_app, host_id.
func (s *Store) CountSessionsSince(since time.Time) ([]SessionCount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT provider, client_app, host_id, COUNT(DISTINCT session_id)
		FROM usage_events
		WHERE ts >= ? AND session_id != ''
		GROUP BY provider, client_app, host_id`, since.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionCount
	for rows.Next() {
		var sc SessionCount
		if err := rows.Scan(&sc.Provider, &sc.ClientApp, &sc.HostID, &sc.Sessions); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// InsertQuotaSnapshot persists a quota snapshot and returns its row ID.
func (s *Store) InsertQuotaSnapshot(q QuotaSnapshot) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if q.BucketGroup == "" {
		q.BucketGroup = "default"
	}
	res, err := s.db.Exec(`
		INSERT INTO quota_snapshots (
			ts, provider, bucket_group, plan_type, source,
			has_5h_window, used_5h_pct, reset_5h_at, window_5h_mins,
			has_weekly_window, used_weekly_pct, reset_weekly_at, window_weekly_mins,
			has_monthly_window, used_monthly_pct, reset_monthly_at,
			reset_credits_count, reset_credits_summary, raw_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		q.TS.UTC().Unix(), q.Provider, q.BucketGroup, q.PlanType, q.Source,
		boolToInt(q.Has5hWindow), q.Used5hPct, timePtrUnix(q.Reset5hAt), q.Window5hMins,
		boolToInt(q.HasWeeklyWindow), q.UsedWeeklyPct, timePtrUnix(q.ResetWeeklyAt), q.WindowWeeklyMins,
		boolToInt(q.HasMonthlyWindow), q.UsedMonthlyPct, timePtrUnix(q.ResetMonthlyAt),
		q.ResetCreditsCount, q.ResetCreditsSummary, q.RawJSON,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// LatestQuotaSnapshot returns the most recent snapshot for (provider, bucketGroup).
func (s *Store) LatestQuotaSnapshot(provider, bucketGroup string) (*QuotaSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRow(`
		SELECT id, ts, provider, bucket_group, plan_type, source,
		       has_5h_window, used_5h_pct, reset_5h_at, window_5h_mins,
		       has_weekly_window, used_weekly_pct, reset_weekly_at, window_weekly_mins,
		       has_monthly_window, used_monthly_pct, reset_monthly_at,
		       reset_credits_count, reset_credits_summary, raw_json
		FROM quota_snapshots
		WHERE provider = ? AND bucket_group = ?
		ORDER BY ts DESC, id DESC LIMIT 1`, provider, bucketGroup)
	return scanQuotaSnapshot(row)
}

// LatestQuotaSnapshots returns the latest snapshot per (provider, bucket_group).
func (s *Store) LatestQuotaSnapshots() ([]QuotaSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT q.id, q.ts, q.provider, q.bucket_group, q.plan_type, q.source,
		       q.has_5h_window, q.used_5h_pct, q.reset_5h_at, q.window_5h_mins,
		       q.has_weekly_window, q.used_weekly_pct, q.reset_weekly_at, q.window_weekly_mins,
		       q.has_monthly_window, q.used_monthly_pct, q.reset_monthly_at,
		       q.reset_credits_count, q.reset_credits_summary, q.raw_json
		FROM quota_snapshots q
		INNER JOIN (
			SELECT provider, bucket_group, MAX(id) AS max_id
			FROM quota_snapshots
			GROUP BY provider, bucket_group
		) latest ON q.id = latest.max_id
		ORDER BY q.provider ASC, q.bucket_group ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QuotaSnapshot
	for rows.Next() {
		q, err := scanQuotaSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *q)
	}
	return out, rows.Err()
}

// InsertExternalUsage records external/untracked quota drift.
func (s *Store) InsertExternalUsage(e ExternalUsageEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.BucketGroup == "" {
		e.BucketGroup = "default"
	}
	_, err := s.db.Exec(`
		INSERT INTO external_usage_events (ts, provider, bucket_group, window_type, delta_pct, note)
		VALUES (?, ?, ?, ?, ?, ?)`,
		e.TS.UTC().Unix(), e.Provider, e.BucketGroup, e.WindowType, e.DeltaPct, e.Note)
	return err
}

// SumExternalUsageSince sums external drift percentages per window since a timestamp.
func (s *Store) SumExternalUsageSince(provider, bucketGroup string, since time.Time) (map[string]float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT window_type, COALESCE(SUM(delta_pct), 0)
		FROM external_usage_events
		WHERE provider = ? AND (? = '' OR bucket_group = ?) AND ts >= ?
		GROUP BY window_type`, provider, bucketGroup, bucketGroup, since.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var wt string
		var sum float64
		if err := rows.Scan(&wt, &sum); err != nil {
			return nil, err
		}
		out[wt] = sum
	}
	return out, rows.Err()
}

// SumAllExternalUsageTotals returns cumulative external usage totals by (provider, bucket_group, window_type).
func (s *Store) SumAllExternalUsageTotals() ([]ExternalUsageEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT provider, bucket_group, window_type, COALESCE(SUM(delta_pct), 0)
		FROM external_usage_events
		GROUP BY provider, bucket_group, window_type`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExternalUsageEvent
	for rows.Next() {
		var e ExternalUsageEvent
		if err := rows.Scan(&e.Provider, &e.BucketGroup, &e.WindowType, &e.DeltaPct); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetModelWeight fetches the learned weight for (provider, model, effort).
func (s *Store) GetModelWeight(provider, model, effort string) (*ModelWeight, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var w ModelWeight
	var updated int64
	err := s.db.QueryRow(`
		SELECT provider, model, effort, pct_5h_per_1m_weighted, pct_weekly_per_1m_weighted,
		       samples_seen, confidence, updated_at
		FROM model_weights WHERE provider = ? AND model = ? AND effort = ?`,
		provider, model, effort).Scan(
		&w.Provider, &w.Model, &w.Effort, &w.Pct5hPer1MWeighted, &w.PctWeeklyPer1MWeight,
		&w.SamplesSeen, &w.Confidence, &updated)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	w.UpdatedAt = time.Unix(updated, 0).UTC()
	return &w, nil
}

// UpsertModelWeight saves a learned weight entry.
func (s *Store) UpsertModelWeight(w ModelWeight) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO model_weights (provider, model, effort, pct_5h_per_1m_weighted, pct_weekly_per_1m_weighted, samples_seen, confidence, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider, model, effort) DO UPDATE SET
			pct_5h_per_1m_weighted=excluded.pct_5h_per_1m_weighted,
			pct_weekly_per_1m_weighted=excluded.pct_weekly_per_1m_weighted,
			samples_seen=excluded.samples_seen,
			confidence=excluded.confidence,
			updated_at=excluded.updated_at`,
		w.Provider, w.Model, w.Effort, w.Pct5hPer1MWeighted, w.PctWeeklyPer1MWeight,
		w.SamplesSeen, w.Confidence, w.UpdatedAt.UTC().Unix())
	return err
}

// ListModelWeights returns all learned model weights.
func (s *Store) ListModelWeights() ([]ModelWeight, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT provider, model, effort, pct_5h_per_1m_weighted, pct_weekly_per_1m_weighted,
		       samples_seen, confidence, updated_at
		FROM model_weights ORDER BY provider, model, effort`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelWeight
	for rows.Next() {
		var w ModelWeight
		var updated int64
		if err := rows.Scan(
			&w.Provider, &w.Model, &w.Effort, &w.Pct5hPer1MWeighted, &w.PctWeeklyPer1MWeight,
			&w.SamplesSeen, &w.Confidence, &updated,
		); err != nil {
			return nil, err
		}
		w.UpdatedAt = time.Unix(updated, 0).UTC()
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetProviderWindowRatio fetches learned weekly_pct_per_full_5h.
func (s *Store) GetProviderWindowRatio(provider, bucketGroup string) (*ProviderWindowRatio, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if bucketGroup == "" {
		bucketGroup = "default"
	}
	var r ProviderWindowRatio
	var updated int64
	err := s.db.QueryRow(`
		SELECT provider, bucket_group, weekly_pct_per_full_5h, samples_seen, confidence, updated_at
		FROM provider_window_ratios WHERE provider = ? AND bucket_group = ?`,
		provider, bucketGroup).Scan(
		&r.Provider, &r.BucketGroup, &r.WeeklyPctPer5h, &r.SamplesSeen, &r.Confidence, &updated)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.UpdatedAt = time.Unix(updated, 0).UTC()
	return &r, nil
}

// UpsertProviderWindowRatio saves learned weekly_pct_per_full_5h.
func (s *Store) UpsertProviderWindowRatio(r ProviderWindowRatio) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.BucketGroup == "" {
		r.BucketGroup = "default"
	}
	_, err := s.db.Exec(`
		INSERT INTO provider_window_ratios (provider, bucket_group, weekly_pct_per_full_5h, samples_seen, confidence, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider, bucket_group) DO UPDATE SET
			weekly_pct_per_full_5h=excluded.weekly_pct_per_full_5h,
			samples_seen=excluded.samples_seen,
			confidence=excluded.confidence,
			updated_at=excluded.updated_at`,
		r.Provider, r.BucketGroup, r.WeeklyPctPer5h, r.SamplesSeen, r.Confidence, r.UpdatedAt.UTC().Unix())
	return err
}

// GetProviderHealth fetches health status for a provider (returns default healthy struct if missing).
func (s *Store) GetProviderHealth(provider string) (ProviderHealth, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var h ProviderHealth
	var authOK, circuitOpen, schemaDrift, updateAvail int
	var lastPoll, lastSuccess, lastVer sql.NullInt64
	err := s.db.QueryRow(`
		SELECT provider, auth_ok, circuit_open, last_poll_at, last_success_at, last_error,
		       schema_drift_detected, installed_cli_version, latest_cli_version, update_available, last_version_check_at
		FROM provider_health WHERE provider = ?`, provider).Scan(
		&h.Provider, &authOK, &circuitOpen, &lastPoll, &lastSuccess, &h.LastError,
		&schemaDrift, &h.InstalledCLIVersion, &h.LatestCLIVersion, &updateAvail, &lastVer)
	if err == sql.ErrNoRows {
		return ProviderHealth{Provider: provider, AuthOK: true}, nil
	}
	if err != nil {
		return ProviderHealth{}, err
	}
	h.AuthOK = authOK == 1
	h.CircuitOpen = circuitOpen == 1
	h.SchemaDriftDetected = schemaDrift == 1
	h.UpdateAvailable = updateAvail == 1
	h.LastPollAt = nullIntToTimePtr(lastPoll)
	h.LastSuccessAt = nullIntToTimePtr(lastSuccess)
	h.LastVersionCheckAt = nullIntToTimePtr(lastVer)
	return h, nil
}

// UpsertProviderHealth stores provider health status.
func (s *Store) UpsertProviderHealth(h ProviderHealth) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO provider_health (
			provider, auth_ok, circuit_open, last_poll_at, last_success_at, last_error,
			schema_drift_detected, installed_cli_version, latest_cli_version, update_available, last_version_check_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider) DO UPDATE SET
			auth_ok=excluded.auth_ok,
			circuit_open=excluded.circuit_open,
			last_poll_at=excluded.last_poll_at,
			last_success_at=excluded.last_success_at,
			last_error=excluded.last_error,
			schema_drift_detected=excluded.schema_drift_detected,
			installed_cli_version=excluded.installed_cli_version,
			latest_cli_version=excluded.latest_cli_version,
			update_available=excluded.update_available,
			last_version_check_at=excluded.last_version_check_at`,
		h.Provider, boolToInt(h.AuthOK), boolToInt(h.CircuitOpen),
		timePtrUnix(h.LastPollAt), timePtrUnix(h.LastSuccessAt), h.LastError,
		boolToInt(h.SchemaDriftDetected), h.InstalledCLIVersion, h.LatestCLIVersion,
		boolToInt(h.UpdateAvailable), timePtrUnix(h.LastVersionCheckAt))
	return err
}

// ListProviderHealth returns all stored provider health rows.
func (s *Store) ListProviderHealth() ([]ProviderHealth, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT provider, auth_ok, circuit_open, last_poll_at, last_success_at, last_error,
		       schema_drift_detected, installed_cli_version, latest_cli_version, update_available, last_version_check_at
		FROM provider_health ORDER BY provider ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderHealth
	for rows.Next() {
		var h ProviderHealth
		var authOK, circuitOpen, schemaDrift, updateAvail int
		var lastPoll, lastSuccess, lastVer sql.NullInt64
		if err := rows.Scan(
			&h.Provider, &authOK, &circuitOpen, &lastPoll, &lastSuccess, &h.LastError,
			&schemaDrift, &h.InstalledCLIVersion, &h.LatestCLIVersion, &updateAvail, &lastVer,
		); err != nil {
			return nil, err
		}
		h.AuthOK = authOK == 1
		h.CircuitOpen = circuitOpen == 1
		h.SchemaDriftDetected = schemaDrift == 1
		h.UpdateAvailable = updateAvail == 1
		h.LastPollAt = nullIntToTimePtr(lastPoll)
		h.LastSuccessAt = nullIntToTimePtr(lastSuccess)
		h.LastVersionCheckAt = nullIntToTimePtr(lastVer)
		out = append(out, h)
	}
	return out, rows.Err()
}

// InsertAlert inserts an alert record idempotently using DedupeKey. Returns (true, id) if newly created.
func (s *Store) InsertAlert(a AlertRecord) (bool, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`
		INSERT OR IGNORE INTO alerts_log (dedupe_key, ts, provider, bucket_group, rule, severity, title, body, status, sent_at, hold_until)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.DedupeKey, a.TS.UTC().Unix(), a.Provider, a.BucketGroup, a.Rule, a.Severity, a.Title, a.Body, a.Status, timePtrUnix(a.SentAt), timePtrUnix(a.HoldUntil))
	if err != nil {
		return false, 0, err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, 0, err
	}
	if rows == 0 {
		return false, 0, nil
	}
	id, err := res.LastInsertId()
	return true, id, err
}

// UpdateAlertStatus updates status and sent_at for an alert record.
func (s *Store) UpdateAlertStatus(id int64, status string, sentAt *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE alerts_log SET status = ?, sent_at = ? WHERE id = ?`, status, timePtrUnix(sentAt), id)
	return err
}

// UpdateAlertHoldUntil updates the hold_until timestamp for a pending alert record.
func (s *Store) UpdateAlertHoldUntil(id int64, holdUntil *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE alerts_log SET hold_until = ? WHERE id = ?`, timePtrUnix(holdUntil), id)
	return err
}

// ListQueuedQuietAlerts returns alerts awaiting flush after quiet hours end.
func (s *Store) ListQueuedQuietAlerts() ([]AlertRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT id, dedupe_key, ts, provider, bucket_group, rule, severity, title, body, status, sent_at, hold_until
		FROM alerts_log WHERE status = 'queued_quiet' ORDER BY ts ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAlerts(rows)
}

// ListPendingAlerts returns alerts matching any of the given statuses ordered chronologically.
func (s *Store) ListPendingAlerts(statuses ...string) ([]AlertRecord, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	placeholders := make([]string, len(statuses))
	args := make([]any, len(statuses))
	for i, st := range statuses {
		placeholders[i] = "?"
		args[i] = st
	}
	query := fmt.Sprintf(`
		SELECT id, dedupe_key, ts, provider, bucket_group, rule, severity, title, body, status, sent_at, hold_until
		FROM alerts_log WHERE status IN (%s) ORDER BY ts ASC, id ASC`, strings.Join(placeholders, ","))
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAlerts(rows)
}

// HasAlertDedupeKey reports whether an alert with the given dedupe key already exists.
func (s *Store) HasAlertDedupeKey(dedupeKey string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM alerts_log WHERE dedupe_key = ? LIMIT 1`, dedupeKey).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// LastAlertTime returns the latest sent/queued timestamp matching (provider, bucketGroup, rule).
// Legacy rows with empty bucket_group match any bucketGroup query.
func (s *Store) LastAlertTime(provider, bucketGroup, rule string) (*time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ts sql.NullInt64
	err := s.db.QueryRow(`
		SELECT MAX(COALESCE(sent_at, ts))
		FROM alerts_log
		WHERE provider = ?
		  AND (bucket_group = ? OR bucket_group = '' OR ? = '')
		  AND rule = ?
		  AND status IN ('sent', 'pending_batch', 'pending_reset_group', 'queued_quiet')`,
		provider, bucketGroup, bucketGroup, rule,
	).Scan(&ts)
	if err != nil {
		return nil, err
	}
	return nullIntToTimePtr(ts), nil
}

// ListRecentAlerts returns the most recent alerts up to limit.
func (s *Store) ListRecentAlerts(limit int) ([]AlertRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`
		SELECT id, dedupe_key, ts, provider, bucket_group, rule, severity, title, body, status, sent_at, hold_until
		FROM alerts_log ORDER BY ts DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAlerts(rows)
}

// SaveSettingJSON stores a JSON-serialized setting value.
func (s *Store) SaveSettingJSON(key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`,
		key, string(data), time.Now().UTC().Unix())
	return err
}

// LoadSettingJSON reads a JSON setting into out. Returns (false, nil) if absent.
func (s *Store) LoadSettingJSON(key string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw string
	err := s.db.QueryRow(`SELECT value_json FROM settings WHERE key = ?`, key).Scan(&raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		return false, err
	}
	return true, nil
}

// GetCursor returns the persisted cursor value for sourceName.
func (s *Store) GetCursor(sourceName string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var val string
	err := s.db.QueryRow(`SELECT cursor_value FROM cursors WHERE source_name = ?`, sourceName).Scan(&val)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return val, err
}

// SetCursor updates the persisted cursor value for sourceName.
func (s *Store) SetCursor(sourceName, val string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO cursors (source_name, cursor_value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(source_name) DO UPDATE SET cursor_value=excluded.cursor_value, updated_at=excluded.updated_at`,
		sourceName, val, time.Now().UTC().Unix())
	return err
}

// InsertActivityLog records a structured log entry and prunes history to the latest 500 rows.
func (s *Store) InsertActivityLog(l ActivityLog) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.TS.IsZero() {
		l.TS = time.Now().UTC()
	}
	if l.Level == "" {
		l.Level = "info"
	}
	if l.Provider == "" {
		l.Provider = "system"
	}
	if l.Source == "" {
		l.Source = "system"
	}
	if _, err := s.db.Exec(`
		INSERT INTO activity_logs (ts, level, provider, source, summary, details, acknowledged_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		l.TS.UTC().Unix(), l.Level, l.Provider, l.Source, l.Summary, l.Details, timePtrUnix(l.AcknowledgedAt)); err != nil {
		return err
	}
	_, err := s.db.Exec(`
		DELETE FROM activity_logs
		WHERE id NOT IN (SELECT id FROM activity_logs ORDER BY ts DESC, id DESC LIMIT 500)`)
	return err
}

// ListActivityLogs returns recent activity logs filtered optionally by level and provider.
func (s *Store) ListActivityLogs(limit int, level, provider string) ([]ActivityLog, error) {
	return s.ListActivityLogsFiltered(limit, level, provider, "")
}

// ListActivityLogsFiltered returns recent activity logs filtered optionally by level ("info"|"warn"|"error"|"issues"),
// provider, and acknowledgement status ("unacknowledged"|"acknowledged").
func (s *Store) ListActivityLogsFiltered(limit int, level, provider, status string) ([]ActivityLog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "all" {
		level = ""
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "all" {
		provider = ""
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "all" {
		status = ""
	}

	var conds []string
	var args []any
	switch level {
	case "":
	case "issues":
		conds = append(conds, "level IN ('warn', 'error')")
	default:
		conds = append(conds, "level = ?")
		args = append(args, level)
	}
	if provider != "" {
		conds = append(conds, "provider = ?")
		args = append(args, provider)
	}
	switch status {
	case "unacknowledged":
		conds = append(conds, "acknowledged_at IS NULL")
	case "acknowledged":
		conds = append(conds, "acknowledged_at IS NOT NULL")
	}

	query := `SELECT id, ts, level, provider, source, summary, details, acknowledged_at FROM activity_logs`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY ts DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActivityLog
	for rows.Next() {
		var l ActivityLog
		var ts int64
		var acked sql.NullInt64
		if err := rows.Scan(&l.ID, &ts, &l.Level, &l.Provider, &l.Source, &l.Summary, &l.Details, &acked); err != nil {
			return nil, err
		}
		l.TS = time.Unix(ts, 0).UTC()
		l.AcknowledgedAt = nullIntToTimePtr(acked)
		out = append(out, l)
	}
	return out, rows.Err()
}

// CountActivityLogsSince returns total, unacknowledged error, and unacknowledged warning counts since the given timestamp.
func (s *Store) CountActivityLogsSince(since time.Time) (total, errs, warns int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN level = 'error' AND acknowledged_at IS NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN level = 'warn' AND acknowledged_at IS NULL THEN 1 ELSE 0 END), 0)
		FROM activity_logs
		WHERE ts >= ?`, since.UTC().Unix()).Scan(&total, &errs, &warns)
	return total, errs, warns, err
}

// CountActivityLogIssues returns unacknowledged error, unacknowledged warning, and total warning/error counts across all activity logs.
func (s *Store) CountActivityLogIssues() (unackedErrs, unackedWarns, totalIssues int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.db.QueryRow(`
		SELECT
			COALESCE(SUM(CASE WHEN level = 'error' AND acknowledged_at IS NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN level = 'warn' AND acknowledged_at IS NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN level IN ('warn', 'error') THEN 1 ELSE 0 END), 0)
		FROM activity_logs`).Scan(&unackedErrs, &unackedWarns, &totalIssues)
	return unackedErrs, unackedWarns, totalIssues, err
}

// AcknowledgeActivityLog marks a single activity log entry as acknowledged without overwriting an existing timestamp.
func (s *Store) AcknowledgeActivityLog(id int64, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	res, err := s.db.Exec(`
		UPDATE activity_logs
		SET acknowledged_at = COALESCE(acknowledged_at, ?)
		WHERE id = ?`, now.UTC().Unix(), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// AcknowledgeActivityLogs marks matching unacknowledged warning/error logs as acknowledged.
func (s *Store) AcknowledgeActivityLogs(level, provider string, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "all" || level == "issues" {
		level = ""
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "all" {
		provider = ""
	}
	res, err := s.db.Exec(`
		UPDATE activity_logs
		SET acknowledged_at = ?
		WHERE acknowledged_at IS NULL
		  AND level IN ('warn', 'error')
		  AND (? = '' OR level = ?)
		  AND (? = '' OR provider = ?)`,
		now.UTC().Unix(), level, level, provider, provider)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteActivityLog permanently deletes a single activity log entry by ID.
func (s *Store) DeleteActivityLog(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM activity_logs WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ClearActivityLogs permanently deletes warning/error activity logs matching optional level and provider filters.
// Informational logs are never deleted.
func (s *Store) ClearActivityLogs(level, provider string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "all" || level == "issues" {
		level = ""
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "all" {
		provider = ""
	}
	res, err := s.db.Exec(`
		DELETE FROM activity_logs
		WHERE level IN ('warn', 'error')
		  AND (? = '' OR level = ?)
		  AND (? = '' OR provider = ?)`,
		level, level, provider, provider)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListConnectedClients summarizes (provider, client_app, host_id) activity since the given timestamp.
func (s *Store) ListConnectedClients(since time.Time, activeWindow time.Duration, now time.Time) ([]ConnectedClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff24h := now.Add(-24 * time.Hour).UTC().Unix()
	rows, err := s.db.Query(`
		SELECT provider, client_app, host_id, MAX(ts),
		       COALESCE(SUM(CASE WHEN ts >= ? THEN 1 ELSE 0 END), 0)
		FROM usage_events
		WHERE ts >= ? AND client_app != ''
		GROUP BY provider, client_app, host_id
		ORDER BY MAX(ts) DESC, provider ASC, client_app ASC`,
		cutoff24h, since.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	activeCutoff := now.Add(-activeWindow)
	var out []ConnectedClient
	for rows.Next() {
		var c ConnectedClient
		var lastTS int64
		if err := rows.Scan(&c.Provider, &c.ClientApp, &c.HostID, &lastTS, &c.Events24h); err != nil {
			return nil, err
		}
		c.LastSeenAt = time.Unix(lastTS, 0).UTC()
		c.Active = !c.LastSeenAt.Before(activeCutoff)
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertProviderAccountSummary persists account-wide lifetime usage stats for a provider.
func (s *Store) UpsertProviderAccountSummary(sum ProviderAccountSummary) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sum.UpdatedAt.IsZero() {
		sum.UpdatedAt = time.Now().UTC()
	}
	_, err := s.db.Exec(`
		INSERT INTO provider_account_summary (
			provider, lifetime_tokens, peak_daily_tokens, longest_turn_sec,
			current_streak_days, longest_streak_days, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider) DO UPDATE SET
			lifetime_tokens=excluded.lifetime_tokens,
			peak_daily_tokens=excluded.peak_daily_tokens,
			longest_turn_sec=excluded.longest_turn_sec,
			current_streak_days=excluded.current_streak_days,
			longest_streak_days=excluded.longest_streak_days,
			updated_at=excluded.updated_at`,
		sum.Provider, sum.LifetimeTokens, sum.PeakDailyTokens, sum.LongestTurnSec,
		sum.CurrentStreakDays, sum.LongestStreakDays, sum.UpdatedAt.UTC().Unix())
	return err
}

// ListProviderAccountSummaries returns all stored account summaries enriched with daily date bounds.
func (s *Store) ListProviderAccountSummaries() ([]ProviderAccountSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT s.provider, s.lifetime_tokens, s.peak_daily_tokens, s.longest_turn_sec,
		       s.current_streak_days, s.longest_streak_days, s.updated_at,
		       COALESCE(d.min_day, ''), COALESCE(d.max_day, ''), COALESCE(d.active_days, 0)
		FROM provider_account_summary s
		LEFT JOIN (
			SELECT provider, MIN(day) AS min_day, MAX(day) AS max_day, COUNT(*) AS active_days
			FROM provider_daily_totals
			WHERE tokens > 0
			GROUP BY provider
		) d ON s.provider = d.provider
		ORDER BY s.provider ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderAccountSummary
	for rows.Next() {
		var sum ProviderAccountSummary
		var updated int64
		if err := rows.Scan(
			&sum.Provider, &sum.LifetimeTokens, &sum.PeakDailyTokens, &sum.LongestTurnSec,
			&sum.CurrentStreakDays, &sum.LongestStreakDays, &updated,
			&sum.EarliestDate, &sum.LatestDate, &sum.ActiveDays,
		); err != nil {
			return nil, err
		}
		sum.UpdatedAt = time.Unix(updated, 0).UTC()
		out = append(out, sum)
	}
	return out, rows.Err()
}

// UpsertProviderDailyTotals saves daily account-wide token buckets in a single transaction.
func (s *Store) UpsertProviderDailyTotals(provider string, rows []ProviderDailyTotal) error {
	if len(rows) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
		INSERT INTO provider_daily_totals (provider, day, tokens) VALUES (?, ?, ?)
		ON CONFLICT(provider, day) DO UPDATE SET tokens=excluded.tokens`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if r.Date == "" {
			continue
		}
		prov := provider
		if prov == "" {
			prov = r.Provider
		}
		if _, err := stmt.Exec(prov, r.Date, r.Tokens); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// ListProviderDailyTotals returns account-wide daily buckets with day >= sinceDate (empty returns all).
func (s *Store) ListProviderDailyTotals(provider, sinceDate string) ([]ProviderDailyTotal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT provider, day, tokens
		FROM provider_daily_totals
		WHERE provider = ? AND (? = '' OR day >= ?)
		ORDER BY day ASC`, provider, sinceDate, sinceDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderDailyTotal
	for rows.Next() {
		var r ProviderDailyTotal
		if err := rows.Scan(&r.Provider, &r.Date, &r.Tokens); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SumLocalTokensSince returns total locally tracked tokens (in + cached + out + reasoning) for provider since t.
func (s *Store) SumLocalTokensSince(provider string, since time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var total int64
	err := s.db.QueryRow(`
		SELECT COALESCE(SUM(input_tokens + cached_input_tokens + output_tokens + reasoning_tokens), 0)
		FROM usage_events
		WHERE provider = ? AND ts >= ?`, provider, since.UTC().Unix()).Scan(&total)
	return total, err
}

// ListSubscriptionPlans returns all saved subscription plan periods ordered chronologically.
func (s *Store) ListSubscriptionPlans() ([]SubscriptionPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT id, provider, plan_name, monthly_price_usd, start_month, end_month, is_present, note, updated_at
		FROM subscription_plans
		ORDER BY provider ASC, start_month ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SubscriptionPlan
	for rows.Next() {
		var p SubscriptionPlan
		var isPresent int
		var updated int64
		if err := rows.Scan(&p.ID, &p.Provider, &p.PlanName, &p.MonthlyPriceUSD, &p.StartMonth, &p.EndMonth, &isPresent, &p.Note, &updated); err != nil {
			return nil, err
		}
		p.IsPresent = isPresent == 1
		p.UpdatedAt = time.Unix(updated, 0).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreateSubscriptionPlan inserts a new subscription period and returns it with its assigned ID.
func (s *Store) CreateSubscriptionPlan(p SubscriptionPlan) (SubscriptionPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	p.UpdatedAt = now
	if p.IsPresent {
		p.EndMonth = ""
	}
	res, err := s.db.Exec(`
		INSERT INTO subscription_plans (provider, plan_name, monthly_price_usd, start_month, end_month, is_present, note, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Provider, p.PlanName, p.MonthlyPriceUSD, p.StartMonth, p.EndMonth, boolToInt(p.IsPresent), p.Note, now.Unix())
	if err != nil {
		return p, err
	}
	p.ID, err = res.LastInsertId()
	return p, err
}

// UpdateSubscriptionPlan modifies an existing subscription period by ID.
func (s *Store) UpdateSubscriptionPlan(p SubscriptionPlan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.IsPresent {
		p.EndMonth = ""
	}
	res, err := s.db.Exec(`
		UPDATE subscription_plans
		SET provider=?, plan_name=?, monthly_price_usd=?, start_month=?, end_month=?, is_present=?, note=?, updated_at=?
		WHERE id=?`,
		p.Provider, p.PlanName, p.MonthlyPriceUSD, p.StartMonth, p.EndMonth, boolToInt(p.IsPresent), p.Note, time.Now().UTC().Unix(), p.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteSubscriptionPlan removes a subscription period by ID.
func (s *Store) DeleteSubscriptionPlan(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM subscription_plans WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ListQuotaSnapshotsSince returns official/calibrated quota snapshots ordered ascending by ts.
func (s *Store) ListQuotaSnapshotsSince(since time.Time) ([]QuotaSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT id, ts, provider, bucket_group, plan_type, source,
		       has_5h_window, used_5h_pct, reset_5h_at, window_5h_mins,
		       has_weekly_window, used_weekly_pct, reset_weekly_at, window_weekly_mins,
		       has_monthly_window, used_monthly_pct, reset_monthly_at,
		       reset_credits_count, reset_credits_summary, raw_json
		FROM quota_snapshots
		WHERE ts >= ? AND source != 'local_jsonl'
		ORDER BY ts ASC, id ASC`, since.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QuotaSnapshot
	for rows.Next() {
		q, err := scanQuotaSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *q)
	}
	return out, rows.Err()
}

// ListDailyTokenSeriesSince aggregates daily token counts and API value by (UTC date, provider).
func (s *Store) ListDailyTokenSeriesSince(since time.Time) ([]DailyTokenPoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT strftime('%Y-%m-%d', ts, 'unixepoch') AS day,
		       provider,
		       COALESCE(SUM(input_tokens), 0),
		       COALESCE(SUM(cached_input_tokens), 0),
		       COALESCE(SUM(output_tokens), 0),
		       COALESCE(SUM(reasoning_tokens), 0),
		       COALESCE(SUM(input_tokens + cached_input_tokens + output_tokens + reasoning_tokens), 0),
		       COALESCE(SUM(api_equiv_usd), 0)
		FROM usage_events
		WHERE ts >= ?
		GROUP BY day, provider
		ORDER BY day ASC, provider ASC`, since.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DailyTokenPoint
	for rows.Next() {
		var p DailyTokenPoint
		if err := rows.Scan(&p.Date, &p.Provider, &p.Input, &p.Cached, &p.Output, &p.Reasoning, &p.Total, &p.APIUSD); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// HasOfficialQuotaSnapshot reports whether provider has at least one non-local_jsonl quota snapshot.
func (s *Store) HasOfficialQuotaSnapshot(provider string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var exists int
	err := s.db.QueryRow(`
		SELECT EXISTS(SELECT 1 FROM quota_snapshots WHERE provider = ? AND source != 'local_jsonl')`,
		provider).Scan(&exists)
	return exists == 1, err
}

// FilterAuthoritativeSnapshots omits local_jsonl snapshots for any provider that already has
// at least one authoritative (official_poll / manual_calibration / etc.) snapshot.
func FilterAuthoritativeSnapshots(snaps []QuotaSnapshot) []QuotaSnapshot {
	hasAuth := make(map[string]bool, len(snaps))
	for _, sn := range snaps {
		if sn.Source != "local_jsonl" {
			hasAuth[sn.Provider] = true
		}
	}
	out := make([]QuotaSnapshot, 0, len(snaps))
	for _, sn := range snaps {
		if sn.Source == "local_jsonl" && hasAuth[sn.Provider] {
			continue
		}
		out = append(out, sn)
	}
	return out
}

// RecentProviderActivity summarizes usage events with ts >= since grouped by provider.
func (s *Store) RecentProviderActivity(since time.Time) (map[string]ProviderRecentActivity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT provider, ts, model,
		       (input_tokens + cached_input_tokens + output_tokens + reasoning_tokens)
		FROM usage_events
		WHERE ts >= ?
		ORDER BY ts ASC`, since.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ProviderRecentActivity{}
	for rows.Next() {
		var prov, model string
		var ts int64
		var toks int64
		if err := rows.Scan(&prov, &ts, &model, &toks); err != nil {
			return nil, err
		}
		a := out[prov]
		a.EventsCount++
		a.TokensCount += toks
		evTime := time.Unix(ts, 0).UTC()
		if evTime.After(a.LastEventAt) || evTime.Equal(a.LastEventAt) {
			a.LastEventAt = evTime
			if model != "" && model != "default" {
				a.ActiveModel = model
			}
		}
		out[prov] = a
	}
	return out, rows.Err()
}

// ListHourlyAndWeekdayCadence aggregates token volume by local hour-of-day (0..23) and weekday (0=Sun..6=Sat).
func (s *Store) ListHourlyAndWeekdayCadence(since time.Time, loc *time.Location) ([]HourlyCadencePoint, []WeekdayCadencePoint, error) {
	if loc == nil {
		loc = time.UTC
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT ts, (input_tokens + cached_input_tokens + output_tokens + reasoning_tokens)
		FROM usage_events
		WHERE ts >= ?`, since.UTC().Unix())
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	hourly := make([]HourlyCadencePoint, 24)
	for i := range hourly {
		hourly[i].Hour = i
	}
	weekday := make([]WeekdayCadencePoint, 7)
	for i := range weekday {
		weekday[i].Weekday = i
	}
	daySeen := make([]map[string]bool, 7)
	for i := range daySeen {
		daySeen[i] = map[string]bool{}
	}

	for rows.Next() {
		var ts, toks int64
		if err := rows.Scan(&ts, &toks); err != nil {
			return nil, nil, err
		}
		lt := time.Unix(ts, 0).In(loc)
		h := lt.Hour()
		wd := int(lt.Weekday())
		hourly[h].Tokens += toks
		hourly[h].Events++
		weekday[wd].Tokens += toks
		daySeen[wd][lt.Format("2006-01-02")] = true
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for i := range weekday {
		weekday[i].ActiveDays = len(daySeen[i])
	}
	return hourly, weekday, nil
}

// EarliestEventByProvider returns the timestamp of the earliest usage event per provider.
func (s *Store) EarliestEventByProvider() (map[string]time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT provider, MIN(ts) FROM usage_events GROUP BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var prov string
		var minTS sql.NullInt64
		if err := rows.Scan(&prov, &minTS); err != nil {
			return nil, err
		}
		if minTS.Valid {
			out[prov] = time.Unix(minTS.Int64, 0).UTC()
		}
	}
	return out, rows.Err()
}

// TotalSessionsCount returns the all-time count of distinct non-empty session IDs.
func (s *Store) TotalSessionsCount() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(DISTINCT provider || ':' || session_id) FROM usage_events WHERE session_id != ''`).Scan(&n)
	return n, err
}

// TotalEventsAndTokensByProvider returns all-time local aggregates per provider.
func (s *Store) TotalEventsAndTokensByProvider() (map[string]ProviderAllTimeTotals, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT provider,
		       COALESCE(SUM(input_tokens + cached_input_tokens + output_tokens + reasoning_tokens), 0),
		       COUNT(*),
		       COALESCE(SUM(input_tokens), 0),
		       COALESCE(SUM(cached_input_tokens), 0),
		       COALESCE(SUM(api_equiv_usd), 0)
		FROM usage_events
		GROUP BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ProviderAllTimeTotals{}
	for rows.Next() {
		var p ProviderAllTimeTotals
		if err := rows.Scan(&p.Provider, &p.TotalTokens, &p.TotalEvents, &p.InputTokens, &p.CachedToks, &p.APIUSD); err != nil {
			return nil, err
		}
		out[p.Provider] = p
	}
	return out, rows.Err()
}

// ComputeDateStreaks returns (current, longest) consecutive UTC day streaks given YYYY-MM-DD dates.
// Current streak counts consecutive active days ending on today or yesterday (UTC).
func ComputeDateStreaks(dates []string, today string) (current, longest int) {
	if len(dates) == 0 {
		return 0, 0
	}
	daySet := make(map[string]bool, len(dates))
	var parsed []time.Time
	for _, ds := range dates {
		if ds == "" || daySet[ds] {
			continue
		}
		t, err := time.Parse("2006-01-02", ds)
		if err != nil {
			continue
		}
		daySet[ds] = true
		parsed = append(parsed, t.UTC())
	}
	if len(parsed) == 0 {
		return 0, 0
	}
	// Sort ascending
	for i := 1; i < len(parsed); i++ {
		for j := i; j > 0 && parsed[j].Before(parsed[j-1]); j-- {
			parsed[j], parsed[j-1] = parsed[j-1], parsed[j]
		}
	}
	run := 1
	longest = 1
	for i := 1; i < len(parsed); i++ {
		diff := int(parsed[i].Sub(parsed[i-1]).Hours() / 24.0)
		if diff == 1 {
			run++
			if run > longest {
				longest = run
			}
		} else if diff > 1 {
			run = 1
		}
	}

	todayTime, err := time.Parse("2006-01-02", today)
	if err != nil {
		todayTime = time.Now().UTC().Truncate(24 * time.Hour)
	}
	anchor := todayTime
	if !daySet[anchor.Format("2006-01-02")] {
		yest := anchor.AddDate(0, 0, -1)
		if !daySet[yest.Format("2006-01-02")] {
			return 0, longest
		}
		anchor = yest
	}
	for daySet[anchor.Format("2006-01-02")] {
		current++
		anchor = anchor.AddDate(0, 0, -1)
	}
	return current, longest
}

// ListLocalHistoricStats returns all-time local usage aggregates per provider, including streaks and client apps.
func (s *Store) ListLocalHistoricStats(now time.Time) (map[string]ProviderLocalHistoricStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := map[string]ProviderLocalHistoricStats{}

	rows, err := s.db.Query(`
		SELECT provider,
		       strftime('%Y-%m-%d', ts, 'unixepoch') AS day,
		       COALESCE(SUM(input_tokens + cached_input_tokens + output_tokens + reasoning_tokens), 0)
		FROM usage_events
		GROUP BY provider, day
		ORDER BY provider ASC, day ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	datesByProv := map[string][]string{}
	for rows.Next() {
		var prov, day string
		var toks int64
		if err := rows.Scan(&prov, &day, &toks); err != nil {
			return nil, err
		}
		if toks <= 0 || day == "" {
			continue
		}
		st := out[prov]
		if st.DailyTotals == nil {
			st.Provider = prov
			st.DailyTotals = map[string]int64{}
		}
		st.DailyTotals[day] += toks
		st.LifetimeTokens += toks
		if st.EarliestDate == "" || day < st.EarliestDate {
			st.EarliestDate = day
		}
		if st.LatestDate == "" || day > st.LatestDate {
			st.LatestDate = day
		}
		if toks >= st.PeakDailyTokens {
			st.PeakDailyTokens = toks
			st.PeakDate = day
		}
		st.ActiveDays++
		datesByProv[prov] = append(datesByProv[prov], day)
		out[prov] = st
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	todayStr := now.UTC().Format("2006-01-02")
	for prov, st := range out {
		cur, best := ComputeDateStreaks(datesByProv[prov], todayStr)
		st.CurrentStreakDays = cur
		st.LongestStreakDays = best
		out[prov] = st
	}

	metaRows, err := s.db.Query(`
		SELECT provider,
		       COUNT(*),
		       COUNT(DISTINCT CASE WHEN session_id != '' THEN session_id END),
		       COALESCE(SUM(input_tokens), 0),
		       COALESCE(SUM(cached_input_tokens), 0)
		FROM usage_events
		GROUP BY provider`)
	if err != nil {
		return nil, err
	}
	defer metaRows.Close()
	for metaRows.Next() {
		var prov string
		var evCnt, sessCnt int
		var inTok, cacheTok int64
		if err := metaRows.Scan(&prov, &evCnt, &sessCnt, &inTok, &cacheTok); err != nil {
			return nil, err
		}
		st := out[prov]
		st.Provider = prov
		st.EventsCount = evCnt
		st.SessionsCount = sessCnt
		st.InputTokens = inTok
		st.CachedTokens = cacheTok
		out[prov] = st
	}
	if err := metaRows.Err(); err != nil {
		return nil, err
	}

	clRows, err := s.db.Query(`
		SELECT provider, client_app
		FROM usage_events
		WHERE client_app != ''
		GROUP BY provider, client_app
		ORDER BY provider ASC, client_app ASC`)
	if err != nil {
		return nil, err
	}
	defer clRows.Close()
	for clRows.Next() {
		var prov, cl string
		if err := clRows.Scan(&prov, &cl); err != nil {
			return nil, err
		}
		st := out[prov]
		st.Clients = append(st.Clients, cl)
		out[prov] = st
	}
	return out, clRows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanQuotaSnapshot(row rowScanner) (*QuotaSnapshot, error) {
	var q QuotaSnapshot
	var ts int64
	var has5h, hasW, hasM int
	var r5, rw, rm sql.NullInt64
	err := row.Scan(
		&q.ID, &ts, &q.Provider, &q.BucketGroup, &q.PlanType, &q.Source,
		&has5h, &q.Used5hPct, &r5, &q.Window5hMins,
		&hasW, &q.UsedWeeklyPct, &rw, &q.WindowWeeklyMins,
		&hasM, &q.UsedMonthlyPct, &rm,
		&q.ResetCreditsCount, &q.ResetCreditsSummary, &q.RawJSON,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	q.TS = time.Unix(ts, 0).UTC()
	q.Has5hWindow = has5h == 1
	q.HasWeeklyWindow = hasW == 1
	q.HasMonthlyWindow = hasM == 1
	q.Reset5hAt = nullIntToTimePtr(r5)
	q.ResetWeeklyAt = nullIntToTimePtr(rw)
	q.ResetMonthlyAt = nullIntToTimePtr(rm)
	return &q, nil
}

func scanAlerts(rows *sql.Rows) ([]AlertRecord, error) {
	var out []AlertRecord
	for rows.Next() {
		var a AlertRecord
		var ts int64
		var sentAt, holdUntil sql.NullInt64
		if err := rows.Scan(&a.ID, &a.DedupeKey, &ts, &a.Provider, &a.BucketGroup, &a.Rule, &a.Severity, &a.Title, &a.Body, &a.Status, &sentAt, &holdUntil); err != nil {
			return nil, err
		}
		a.TS = time.Unix(ts, 0).UTC()
		a.SentAt = nullIntToTimePtr(sentAt)
		a.HoldUntil = nullIntToTimePtr(holdUntil)
		out = append(out, a)
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func timePtrUnix(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Unix()
}

func nullIntToTimePtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}
