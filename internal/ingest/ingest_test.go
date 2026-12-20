package ingest

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestParseOTLPMetricsAndLogsDropPromptText(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	metricsJSON := `{
		"resourceMetrics": [{
			"resource": {"attributes": [
				{"key": "service.name", "value": {"stringValue": "codex"}},
				{"key": "host.name", "value": {"stringValue": "laptop"}}
			]},
			"scopeMetrics": [{
				"metrics": [{
					"name": "codex.turn.token_usage",
					"sum": {"dataPoints": [
						{"timeUnixNano": "1797768000000000000", "asInt": "1500", "attributes": [
							{"key": "session.id", "value": {"stringValue": "s1"}},
							{"key": "model", "value": {"stringValue": "gpt-6.3-astra"}},
							{"key": "reasoning.effort", "value": {"stringValue": "high"}},
							{"key": "token.type", "value": {"stringValue": "input"}}
						]},
						{"timeUnixNano": "1797768000000000000", "asInt": "400", "attributes": [
							{"key": "session.id", "value": {"stringValue": "s1"}},
							{"key": "model", "value": {"stringValue": "gpt-6.3-astra"}},
							{"key": "reasoning.effort", "value": {"stringValue": "high"}},
							{"key": "token.type", "value": {"stringValue": "output"}}
						]}
					]}
				}]
			}]
		}]
	}`
	res, err := ParseOTLPMetrics([]byte(metricsJSON), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("expected 1 aggregated event, got %d", len(res.Events))
	}
	ev := res.Events[0]
	if ev.Provider != "codex" || ev.InputTokens != 1500 || ev.OutputTokens != 400 || ev.Effort != "high" {
		t.Fatalf("unexpected event: %+v", ev)
	}

	logsJSON := `{
		"resourceLogs": [{
			"resource": {"attributes": [{"key": "service.name", "value": {"stringValue": "gemini-cli"}}]},
			"scopeLogs": [{
				"logRecords": [{
					"timeUnixNano": "1797768000000000000",
					"body": {"stringValue": "TOP SECRET PROMPT"},
					"attributes": [
						{"key": "input_tokens", "value": {"intValue": 300}},
						{"key": "output_tokens", "value": {"intValue": 100}},
						{"key": "model", "value": {"stringValue": "gemini-2.5-pro"}}
					]
				}]
			}]
		}]
	}`
	lres, err := ParseOTLPLogs([]byte(logsJSON), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(lres.Events) != 1 || lres.Events[0].Provider != "antigravity" || lres.Events[0].InputTokens != 300 {
		t.Fatalf("unexpected log event: %+v", lres.Events)
	}
}

func TestParseCodexRolloutFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-123.jsonl")
	data := `{"timestamp":"2026-12-20T10:00:00Z","type":"session_meta","payload":{"id":"sess-abc","cwd":"/workspace/demo","model":"gpt-6.3-astra","reasoning_effort":"high"}}
{"timestamp":"2026-12-20T10:01:00Z","type":"event_msg","payload":{"type":"token_count","duration_ms":25000,"info":{"last_token_usage":{"input_tokens":5000,"cached_input_tokens":2000,"output_tokens":800,"reasoning_output_tokens":300}},"rate_limits":{"limit_id":"codex","plan_type":"plus","primary":{"used_percent":24.5,"window_minutes":300,"resets_at":1797775200},"secondary":{"used_percent":40.0,"window_minutes":10080,"resets_at":1798200000}}}}
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ParseCodexRolloutFile(path, "devbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(res.Events))
	}
	if res.Events[0].Project != "demo" || res.Events[0].Effort != "high" || res.Events[0].InputTokens != 3000 || res.Events[0].CachedInputTokens != 2000 || res.Events[0].ReasoningTokens != 300 {
		t.Fatalf("unexpected event (expected cached subtracted from input): %+v", res.Events[0])
	}
	if len(res.Snapshots) != 1 || res.Snapshots[0].BucketGroup != "codex" || !res.Snapshots[0].Has5hWindow || res.Snapshots[0].Used5hPct != 24.5 {
		t.Fatalf("unexpected snapshot: %+v", res.Snapshots)
	}
}

func TestParseAntigravityTranscript(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "brain", "conv-42", ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "transcript.jsonl")
	data := `{"created_at":"2026-12-20T10:00:00Z","role":"user","text":"secret prompt"}
{"created_at":"2026-12-20T10:02:00Z","role":"model","model":"gemini-4-neon","effort":"xhigh","tool_calls":3,"duration_ms":18000,"usage":{"input_tokens":8000,"cached_input_tokens":4000,"output_tokens":1200,"reasoning_tokens":500}}
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ParseAntigravityTranscript(path, "agy-cli", "devbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("expected 1 model event, got %d", len(res.Events))
	}
	ev := res.Events[0]
	if ev.SessionID != "conv-42" || ev.Model != "gemini-4-neon" || ev.Effort != "xhigh" || ev.ToolCalls != 3 {
		t.Fatalf("unexpected agy event: %+v", ev)
	}
}

func TestParseOpenCodeAndHermesDB(t *testing.T) {
	dir := t.TempDir()

	// OpenCode DB fixture
	ocPath := filepath.Join(dir, "opencode.db")
	ocDB, err := sql.Open("sqlite", ocPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ocDB.Exec(`
		CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, data TEXT);
		INSERT INTO message VALUES (
			'msg-1', 'oc-sess-1', 1797768000000,
			'{"role":"assistant","modelID":"kimi-k2.5","variant":"medium","time":{"created":1797768000000,"completed":1797768015000},"tokens":{"input":4000,"output":900,"reasoning":200,"cache":{"read":1000}},"path":{"cwd":"/work/repo"}}'
		);
	`)
	ocDB.Close()
	if err != nil {
		t.Fatal(err)
	}

	ocRes, err := ParseOpenCodeDB(ocPath, "devbox", 1797760000)
	if err != nil {
		t.Fatal(err)
	}
	if ocRes.SchemaDrift || len(ocRes.Events) != 1 || ocRes.Events[0].Model != "kimi-k2.5" || ocRes.Events[0].CachedInputTokens != 1000 {
		t.Fatalf("unexpected opencode result: %+v", ocRes)
	}

	// OpenCode v2 session_message table with object `model`
	oc2Path := filepath.Join(dir, "opencode-v2.db")
	oc2DB, err := sql.Open("sqlite", oc2Path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = oc2DB.Exec(`
		CREATE TABLE session_message (id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, data TEXT);
		INSERT INTO session_message VALUES (
			'sm-1', 'oc2-sess', 1795265734338,
			'{"model":{"id":"deepseek-v4.1-flash-free","providerID":"opencode","variant":"max"},"tokens":{"input":230,"output":666,"reasoning":386,"cache":{"read":132608,"write":0}}}'
		);
	`)
	oc2DB.Close()
	if err != nil {
		t.Fatal(err)
	}
	oc2Res, err := ParseOpenCodeDB(oc2Path, "laptop", 1795260000)
	if err != nil {
		t.Fatal(err)
	}
	if oc2Res.SchemaDrift || len(oc2Res.Events) != 1 || oc2Res.Events[0].Model != "deepseek-v4.1-flash-free" || oc2Res.Events[0].Effort != "max" || oc2Res.Events[0].CachedInputTokens != 132608 {
		t.Fatalf("unexpected opencode v2 result: %+v", oc2Res)
	}

	// Hermes state.db fixture
	hPath := filepath.Join(dir, "state.db")
	hDB, err := sql.Open("sqlite", hPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = hDB.Exec(`
		CREATE TABLE sessions (
			id TEXT PRIMARY KEY, provider TEXT, model TEXT,
			prompt_tokens INTEGER, completion_tokens INTEGER,
			tool_call_count INTEGER, updated_at INTEGER
		);
		INSERT INTO sessions VALUES ('h-1', 'opencode-go', 'deepseek-v3', 10000, 3000, 5, 1797768500);
		INSERT INTO sessions VALUES ('h-2', 'other-provider', 'other-model', 9000, 1000, 1, 1797768500);
	`)
	hDB.Close()
	if err != nil {
		t.Fatal(err)
	}

	hRes, err := ParseHermesDB(hPath, "homelab", []string{"opencode-go"}, 1797760000)
	if err != nil {
		t.Fatal(err)
	}
	if hRes.SchemaDrift || len(hRes.Events) != 1 || hRes.Events[0].ClientApp != "hermes-agent" || hRes.Events[0].Model != "deepseek-v3" {
		t.Fatalf("unexpected hermes result: %+v", hRes)
	}

	// Real Hermes session_model_usage schema with float timestamps & billing_base_url
	hmPath := filepath.Join(dir, "hermes-real.db")
	hmDB, err := sql.Open("sqlite", hmPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = hmDB.Exec(`
		CREATE TABLE session_model_usage (
			session_id TEXT, model TEXT, billing_provider TEXT, billing_base_url TEXT,
			api_call_count INTEGER, input_tokens INTEGER, output_tokens INTEGER,
			cache_read_tokens INTEGER, reasoning_tokens INTEGER, estimated_cost_usd REAL,
			first_seen REAL, last_seen REAL
		);
		INSERT INTO session_model_usage VALUES (
			'20261220_1', 'deepseek-v4.1-flash', 'opencode-go', 'https://opencode.ai/zen/go/v1',
			4, 22796, 522, 21504, 383, 0.015, 1797787867.5, 1797787872.5
		);
		INSERT INTO session_model_usage VALUES (
			'20261220_2', 'gpt-6.2', 'copilot', 'https://api.githubcopilot.com',
			2, 1000, 100, 0, 0, 0.01, 1797787867.5, 1797787870.5
		);
	`)
	hmDB.Close()
	if err != nil {
		t.Fatal(err)
	}
	hmRes, err := ParseHermesDB(hmPath, "homelab", []string{"opencode-go"}, 1797780000)
	if err != nil {
		t.Fatal(err)
	}
	if hmRes.SchemaDrift || len(hmRes.Events) != 1 || hmRes.Events[0].Model != "deepseek-v4.1-flash" || hmRes.Events[0].DurationMS != 5000 || hmRes.Events[0].CachedInputTokens != 21504 {
		t.Fatalf("unexpected real hermes session_model_usage result: %+v", hmRes)
	}
}

func TestParseRealAntigravityAndCodexFormats(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "brain", "conv-real", ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	agyPath := filepath.Join(dir, "transcript.jsonl")
	agyData := `{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-09T17:03:31Z","model":"gemini-4-neon-xhigh","input_tokens":16959,"cache_read_tokens":4000,"output_tokens":330,"thinking":"private reasoning text","tool_calls":[{"id":"1"},{"id":"2"}]}
`
	if err := os.WriteFile(agyPath, []byte(agyData), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ParseAntigravityTranscript(agyPath, "agy-cli", "laptop", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("expected 1 real agy event, got %+v", res.Events)
	}
	ev := res.Events[0]
	if ev.Model != "gemini-4-neon" || ev.Effort != "xhigh" || ev.ToolCalls != 2 || ev.CachedInputTokens != 4000 || ev.InputTokens != 16959 {
		t.Fatalf("unexpected real agy parsed event: %+v", ev)
	}

	// Real Codex turn_context using "effort" instead of "reasoning_effort"
	cxPath := filepath.Join(t.TempDir(), "rollout-real.jsonl")
	cxData := `{"timestamp":"2026-12-20T15:00:00Z","type":"turn_context","payload":{"cwd":"/home/user/repo","model":"gpt-6.3-astra","effort":"max"}}
{"timestamp":"2026-12-20T15:00:09Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":15020,"cached_input_tokens":9856,"output_tokens":175,"reasoning_output_tokens":0}},"rate_limits":{"limit_id":"base_model_inference","primary":{"used_percent":71,"window_minutes":300}}}}
{"timestamp":"2026-12-20T15:00:12Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":20000,"cached_input_tokens":12000,"output_tokens":300,"reasoning_output_tokens":0}},"rate_limits":{"limit_id":"premium","primary":{"used_percent":10,"window_minutes":300}}}}
`
	if err := os.WriteFile(cxPath, []byte(cxData), 0o600); err != nil {
		t.Fatal(err)
	}
	cxRes, err := ParseCodexRolloutFile(cxPath, "laptop", 0)
	if err != nil || len(cxRes.Events) != 2 {
		t.Fatalf("unexpected real codex parse: %+v err=%v", cxRes, err)
	}
	if cxRes.Events[0].Model != "gpt-6.3-astra" || cxRes.Events[0].Effort != "max" || cxRes.Events[0].InputTokens != 5164 || cxRes.Events[0].CachedInputTokens != 9856 {
		t.Fatalf("expected gpt-6.3-astra/max with uncached=5164, got %+v", cxRes.Events[0])
	}
	if cxRes.Events[1].InputTokens != 8000 || cxRes.Events[1].CachedInputTokens != 12000 {
		t.Fatalf("expected delta uncached=8000, got %+v", cxRes.Events[1])
	}
	if len(cxRes.Snapshots) != 0 {
		t.Fatalf("expected secondary limit_id snapshots skipped, got %+v", cxRes.Snapshots)
	}
}
