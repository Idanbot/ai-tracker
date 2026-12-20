package ingest

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/sqlitecopy"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// ParseHermesDB safely reads Hermes Agent's state.db (direct RO for >64 MiB DBs, snapshot copy for smaller DBs)
// and extracts token usage rows attributed to OpenCode Go (filtered by providerFilter if non-empty).
// Prefers the detailed `session_model_usage` table, falling back to `sessions`.
func ParseHermesDB(dbPath, hostID string, providerFilter []string, sinceUnix int64) (BatchResult, error) {
	var result BatchResult
	err := sqlitecopy.WithReadOnly(dbPath, func(db *sql.DB) error {
		tables, err := sqliteTables(db)
		if err != nil {
			return err
		}
		if tables["session_model_usage"] {
			return parseHermesModelUsage(db, hostID, providerFilter, sinceUnix, &result)
		}
		if !tables["sessions"] {
			result.SchemaDrift = true
			result.DriftDetail = "hermes state.db missing expected 'session_model_usage' and 'sessions' tables"
			return nil
		}
		return parseHermesSessionsTable(db, hostID, providerFilter, sinceUnix, &result)
	})
	return result, err
}

func parseHermesModelUsage(db *sql.DB, hostID string, providerFilter []string, sinceUnix int64, result *BatchResult) error {
	cols, err := sqliteColumns(db, "session_model_usage")
	if err != nil {
		return err
	}
	if !cols["session_id"] || !cols["input_tokens"] || !cols["output_tokens"] {
		result.SchemaDrift = true
		result.DriftDetail = "hermes state.db 'session_model_usage' table missing expected token columns"
		return nil
	}
	provExpr := `''`
	if p := pickCol(cols, "billing_provider", "provider", "model_provider"); p != "" {
		provExpr = fmt.Sprintf(`COALESCE(%s, '')`, p)
	}
	baseExpr := `''`
	if cols["billing_base_url"] {
		baseExpr = `COALESCE(billing_base_url, '')`
	}
	modelExpr := `'default'`
	if p := pickCol(cols, "model", "model_id"); p != "" {
		modelExpr = fmt.Sprintf(`COALESCE(%s, 'default')`, p)
	}
	cacheExpr := `0`
	if p := pickCol(cols, "cache_read_tokens", "cached_input_tokens"); p != "" {
		cacheExpr = fmt.Sprintf(`COALESCE(%s, 0)`, p)
	}
	reasonExpr := `0`
	if cols["reasoning_tokens"] {
		reasonExpr = `COALESCE(reasoning_tokens, 0)`
	}
	callsExpr := `0`
	if cols["api_call_count"] {
		callsExpr = `COALESCE(api_call_count, 0)`
	}
	firstExpr := `0`
	if cols["first_seen"] {
		firstExpr = `COALESCE(first_seen, 0)`
	}
	lastExpr := `0`
	if cols["last_seen"] {
		lastExpr = `COALESCE(last_seen, 0)`
	}
	costExpr := `0`
	if cols["estimated_cost_usd"] {
		costExpr = `COALESCE(estimated_cost_usd, 0)`
	}

	query := fmt.Sprintf(`
		SELECT CAST(session_id AS TEXT), %s, %s, %s,
		       COALESCE(input_tokens, 0), %s, COALESCE(output_tokens, 0), %s,
		       %s, %s, %s, %s
		FROM session_model_usage`,
		provExpr, baseExpr, modelExpr, cacheExpr, reasonExpr, callsExpr, firstExpr, lastExpr, costExpr)
	rows, err := db.Query(query)
	if err != nil {
		return fmt.Errorf("query hermes session_model_usage: %w", err)
	}
	defer rows.Close()

	maxTS := sinceUnix
	for rows.Next() {
		var sid, provName, baseURL, model string
		var inTok, cacheTok, outTok, reasonTok, apiCalls int64
		var rawFirst, rawLast any
		var estCost float64
		if err := rows.Scan(&sid, &provName, &baseURL, &model, &inTok, &cacheTok, &outTok, &reasonTok, &apiCalls, &rawFirst, &rawLast, &estCost); err != nil {
			return err
		}
		if inTok == 0 && outTok == 0 && cacheTok == 0 && reasonTok == 0 {
			continue
		}
		if len(providerFilter) > 0 && !matchesProviderFilter(provName+" "+baseURL, providerFilter) {
			continue
		}
		firstSec := parseAnyEpochFloat(rawFirst)
		lastSec := parseAnyEpochFloat(rawLast)
		if lastSec <= 0 {
			lastSec = firstSec
		}
		tsSec := int64(lastSec)
		if tsSec == 0 {
			tsSec = time.Now().UTC().Unix()
		}
		if tsSec < sinceUnix {
			continue
		}
		if tsSec > maxTS {
			maxTS = tsSec
		}
		var durMS int64
		if lastSec > firstSec && firstSec > 0 {
			durMS = int64((lastSec - firstSec) * 1000.0)
		}
		modelClean, effort := splitModelEffort(model)
		result.Events = append(result.Events, store.UsageEvent{
			Provider:          "opencode",
			EventID:           stableID("hermes-smu", sid, model, strconv.FormatInt(inTok, 10), strconv.FormatInt(outTok, 10), strconv.FormatInt(cacheTok, 10)),
			TS:                time.Unix(tsSec, 0).UTC(),
			ClientApp:         "hermes-agent",
			HostID:            firstNonEmpty(hostID, "homelab"),
			SessionID:         sid,
			Project:           "hermes",
			Model:             normalizeModel(modelClean),
			Effort:            normalizeEffort(effort),
			InputTokens:       inTok,
			CachedInputTokens: cacheTok,
			OutputTokens:      outTok,
			ReasoningTokens:   reasonTok,
			DurationMS:        durMS,
			ToolCalls:         apiCalls,
			APIEquivUSD:       estCost,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	result.NewCursor = strconv.FormatInt(maxTS, 10)
	return nil
}

func parseHermesSessionsTable(db *sql.DB, hostID string, providerFilter []string, sinceUnix int64, result *BatchResult) error {
	cols, err := sqliteColumns(db, "sessions")
	if err != nil {
		return err
	}
	idCol := pickCol(cols, "id", "session_id")
	modelCol := pickCol(cols, "model", "model_id")
	inCol := pickCol(cols, "input_tokens", "prompt_tokens")
	outCol := pickCol(cols, "output_tokens", "completion_tokens")
	if idCol == "" || inCol == "" || outCol == "" {
		result.SchemaDrift = true
		result.DriftDetail = "hermes state.db 'sessions' table missing expected token columns"
		return nil
	}

	provExpr := `''`
	if p := pickCol(cols, "billing_provider", "provider", "model_provider"); p != "" {
		provExpr = fmt.Sprintf(`COALESCE(%s, '')`, p)
	}
	cacheExpr := `0`
	if c := pickCol(cols, "cached_input_tokens", "cache_read_tokens"); c != "" {
		cacheExpr = fmt.Sprintf(`COALESCE(%s, 0)`, c)
	}
	reasonExpr := `0`
	if r := pickCol(cols, "reasoning_tokens"); r != "" {
		reasonExpr = fmt.Sprintf(`COALESCE(%s, 0)`, r)
	}
	toolExpr := `0`
	if tc := pickCol(cols, "tool_calls", "tool_call_count"); tc != "" {
		toolExpr = fmt.Sprintf(`COALESCE(%s, 0)`, tc)
	}
	tsExpr := `0`
	if tsCol := pickCol(cols, "last_activity_at", "updated_at", "ended_at", "started_at", "created_at"); tsCol != "" {
		tsExpr = fmt.Sprintf(`COALESCE(%s, 0)`, tsCol)
	}
	modelExpr := `'default'`
	if modelCol != "" {
		modelExpr = fmt.Sprintf(`COALESCE(%s, 'default')`, modelCol)
	}
	effortExpr := `'default'`
	if eCol := pickCol(cols, "effort", "reasoning_effort"); eCol != "" {
		effortExpr = fmt.Sprintf(`COALESCE(%s, 'default')`, eCol)
	}

	query := fmt.Sprintf(`
		SELECT CAST(%s AS TEXT), %s, %s, %s,
		       COALESCE(%s, 0), %s, COALESCE(%s, 0), %s, %s, %s
		FROM sessions`,
		idCol, provExpr, modelExpr, effortExpr,
		inCol, cacheExpr, outCol, reasonExpr, toolExpr, tsExpr)
	rows, err := db.Query(query)
	if err != nil {
		return fmt.Errorf("query hermes sessions: %w", err)
	}
	defer rows.Close()

	maxTS := sinceUnix
	for rows.Next() {
		var sid, provName, model, effort string
		var inTok, cacheTok, outTok, reasonTok, toolCalls int64
		var rawTS any
		if err := rows.Scan(&sid, &provName, &model, &effort, &inTok, &cacheTok, &outTok, &reasonTok, &toolCalls, &rawTS); err != nil {
			return err
		}
		if inTok == 0 && outTok == 0 && reasonTok == 0 {
			continue
		}
		if len(providerFilter) > 0 && provName != "" && !matchesProviderFilter(provName, providerFilter) {
			continue
		}
		tsSec := int64(parseAnyEpochFloat(rawTS))
		if tsSec == 0 {
			tsSec = time.Now().UTC().Unix()
		}
		if tsSec < sinceUnix {
			continue
		}
		if tsSec > maxTS {
			maxTS = tsSec
		}
		result.Events = append(result.Events, store.UsageEvent{
			Provider:          "opencode",
			EventID:           stableID("hermes-session", sid, strconv.FormatInt(inTok, 10), strconv.FormatInt(outTok, 10)),
			TS:                time.Unix(tsSec, 0).UTC(),
			ClientApp:         "hermes-agent",
			HostID:            firstNonEmpty(hostID, "homelab"),
			SessionID:         sid,
			Project:           "hermes",
			Model:             normalizeModel(model),
			Effort:            normalizeEffort(effort),
			InputTokens:       inTok,
			CachedInputTokens: cacheTok,
			OutputTokens:      outTok,
			ReasoningTokens:   reasonTok,
			ToolCalls:         toolCalls,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	result.NewCursor = strconv.FormatInt(maxTS, 10)
	return nil
}

func pickCol(cols map[string]bool, candidates ...string) string {
	for _, c := range candidates {
		if cols[c] {
			return c
		}
	}
	return ""
}

func matchesProviderFilter(prov string, filter []string) bool {
	pl := strings.ToLower(prov)
	for _, f := range filter {
		if strings.Contains(pl, strings.ToLower(strings.TrimSpace(f))) {
			return true
		}
	}
	return false
}

func parseAnyEpochFloat(v any) float64 {
	switch x := v.(type) {
	case int64:
		if x > 1_000_000_000_000 {
			return float64(x) / 1000.0
		}
		return float64(x)
	case float64:
		if x > 1_000_000_000_000 {
			return x / 1000.0
		}
		return x
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			if f > 1_000_000_000_000 {
				return f / 1000.0
			}
			return f
		}
		t := parseTimestamp(x, time.Time{})
		if !t.IsZero() {
			return float64(t.Unix())
		}
	}
	return 0
}
