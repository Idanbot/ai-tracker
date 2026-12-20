package ingest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/sqlitecopy"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// ParseOpenCodeDB safely reads opencode.db and extracts message token usage since sinceUnix.
// Supports both v1 (`message`) and v2 (`session_message`) tables defensively.
func ParseOpenCodeDB(dbPath, hostID string, sinceUnix int64) (BatchResult, error) {
	var result BatchResult
	err := sqlitecopy.WithReadOnly(dbPath, func(db *sql.DB) error {
		tables, err := sqliteTables(db)
		if err != nil {
			return err
		}
		if !tables["message"] && !tables["session_message"] {
			result.SchemaDrift = true
			result.DriftDetail = "opencode.db missing expected 'message' and 'session_message' tables"
			return nil
		}

		maxTS := sinceUnix
		if tables["message"] {
			mMax, err := parseOpenCodeMessageTable(db, "message", "opencode-db", hostID, sinceUnix, &result)
			if err != nil {
				return err
			}
			if mMax > maxTS {
				maxTS = mMax
			}
		}
		if tables["session_message"] {
			mMax, err := parseOpenCodeMessageTable(db, "session_message", "opencode-db-v2", hostID, sinceUnix, &result)
			if err != nil {
				return err
			}
			if mMax > maxTS {
				maxTS = mMax
			}
		}
		result.NewCursor = strconv.FormatInt(maxTS, 10)
		return nil
	})
	return result, err
}

func parseOpenCodeMessageTable(db *sql.DB, table, idPrefix, hostID string, sinceUnix int64, result *BatchResult) (int64, error) {
	cols, err := sqliteColumns(db, table)
	if err != nil {
		return sinceUnix, err
	}
	if !cols["data"] || !cols["id"] {
		result.SchemaDrift = true
		result.DriftDetail = fmt.Sprintf("opencode.db '%s' table missing expected 'id'/'data' columns", table)
		return sinceUnix, nil
	}

	query := fmt.Sprintf(`SELECT id, COALESCE(session_id, ''), COALESCE(time_created, 0), data FROM %s WHERE COALESCE(time_created, 0) >= ? ORDER BY time_created ASC`, table)
	if !cols["session_id"] || !cols["time_created"] {
		query = fmt.Sprintf(`SELECT id, '', 0, data FROM %s`, table)
	}
	rows, err := db.Query(query, sinceUnix*1000)
	if err != nil {
		// Fall back when time_created is stored in seconds rather than milliseconds.
		rows, err = db.Query(fmt.Sprintf(`SELECT id, COALESCE(session_id, ''), COALESCE(time_created, 0), data FROM %s ORDER BY time_created ASC`, table))
		if err != nil {
			return sinceUnix, fmt.Errorf("query opencode %s: %w", table, err)
		}
	}
	defer rows.Close()

	maxTS := sinceUnix
	for rows.Next() {
		var id, sessID, rawData string
		var timeCreated int64
		if err := rows.Scan(&id, &sessID, &timeCreated, &rawData); err != nil {
			return maxTS, err
		}
		var payload struct {
			Role       string          `json:"role"`
			ModelID    string          `json:"modelID"`
			Model      json.RawMessage `json:"model"`
			ProviderID string          `json:"providerID"`
			Variant    string          `json:"variant"`
			Time       *struct {
				Created   int64 `json:"created"`
				Completed int64 `json:"completed"`
			} `json:"time"`
			Tokens *struct {
				Input     int64 `json:"input"`
				Output    int64 `json:"output"`
				Reasoning int64 `json:"reasoning"`
				Cache     *struct {
					Read  int64 `json:"read"`
					Write int64 `json:"write"`
				} `json:"cache"`
			} `json:"tokens"`
			Path *struct {
				CWD string `json:"cwd"`
			} `json:"path"`
		}
		if err := json.Unmarshal([]byte(rawData), &payload); err != nil {
			continue
		}
		if payload.Tokens == nil {
			continue
		}
		inTok := payload.Tokens.Input
		outTok := payload.Tokens.Output
		reasonTok := payload.Tokens.Reasoning
		var cacheTok int64
		if payload.Tokens.Cache != nil {
			cacheTok = payload.Tokens.Cache.Read
		}
		if inTok == 0 && outTok == 0 && reasonTok == 0 && cacheTok == 0 {
			continue
		}

		tsSec := normalizeEpochSeconds(timeCreated)
		var durMS int64
		if payload.Time != nil && payload.Time.Created > 0 {
			if tsSec == 0 {
				tsSec = normalizeEpochSeconds(payload.Time.Created)
			}
			if payload.Time.Completed > payload.Time.Created {
				durMS = normalizeDurationMS(payload.Time.Completed - payload.Time.Created)
			}
		}
		if tsSec == 0 {
			tsSec = time.Now().UTC().Unix()
		}
		if tsSec < sinceUnix {
			continue
		}
		if tsSec > maxTS {
			maxTS = tsSec
		}

		modelName, variant := extractOpenCodeModel(payload.ModelID, payload.Model, payload.Variant)
		proj := ""
		if payload.Path != nil && payload.Path.CWD != "" {
			parts := strings.Split(strings.TrimRight(payload.Path.CWD, "/"), "/")
			proj = parts[len(parts)-1]
		}
		result.Events = append(result.Events, store.UsageEvent{
			Provider:          "opencode",
			EventID:           stableID(idPrefix, id),
			TS:                time.Unix(tsSec, 0).UTC(),
			ClientApp:         "opencode-tui",
			HostID:            hostID,
			SessionID:         sessID,
			Project:           proj,
			Model:             normalizeModel(modelName),
			Effort:            normalizeEffort(variant),
			InputTokens:       inTok,
			CachedInputTokens: cacheTok,
			OutputTokens:      outTok,
			ReasoningTokens:   reasonTok,
			DurationMS:        durMS,
		})
	}
	return maxTS, rows.Err()
}

func extractOpenCodeModel(modelID string, rawModel json.RawMessage, variant string) (string, string) {
	if strings.TrimSpace(modelID) != "" {
		return modelID, variant
	}
	trimmed := strings.TrimSpace(string(rawModel))
	if trimmed == "" || trimmed == "null" {
		return "", variant
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if json.Unmarshal(rawModel, &s) == nil {
			return s, variant
		}
	} else if strings.HasPrefix(trimmed, "{") {
		var obj struct {
			ID         string `json:"id"`
			ProviderID string `json:"providerID"`
			Variant    string `json:"variant"`
		}
		if json.Unmarshal(rawModel, &obj) == nil {
			v := variant
			if obj.Variant != "" {
				v = obj.Variant
			}
			return obj.ID, v
		}
	}
	return "", variant
}

func sqliteTables(db *sql.DB) (map[string]bool, error) {
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[strings.ToLower(name)] = true
	}
	return out, rows.Err()
}

func sqliteColumns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		out[strings.ToLower(name)] = true
	}
	return out, rows.Err()
}

func normalizeEpochSeconds(v int64) int64 {
	if v <= 0 {
		return 0
	}
	if v > 1_000_000_000_000 { // milliseconds
		return v / 1000
	}
	return v
}

func normalizeDurationMS(diff int64) int64 {
	if diff <= 0 {
		return 0
	}
	if diff > 10_000_000 { // likely already ms
		return diff
	}
	return diff
}
