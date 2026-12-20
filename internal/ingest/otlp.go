package ingest

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

type otlpMetricsPayload struct {
	ResourceMetrics []struct {
		Resource struct {
			Attributes []otlpAttr `json:"attributes"`
		} `json:"resource"`
		ScopeMetrics []struct {
			Metrics []struct {
				Name string `json:"name"`
				Sum  *struct {
					DataPoints []otlpDataPoint `json:"dataPoints"`
				} `json:"sum"`
				Gauge *struct {
					DataPoints []otlpDataPoint `json:"dataPoints"`
				} `json:"gauge"`
				Histogram *struct {
					DataPoints []struct {
						TimeUnixNano string     `json:"timeUnixNano"`
						Sum          float64    `json:"sum"`
						Count        any        `json:"count"`
						Attributes   []otlpAttr `json:"attributes"`
					} `json:"dataPoints"`
				} `json:"histogram"`
			} `json:"metrics"`
		} `json:"scopeMetrics"`
	} `json:"resourceMetrics"`
}

type otlpDataPoint struct {
	TimeUnixNano string     `json:"timeUnixNano"`
	AsInt        any        `json:"asInt"`
	AsDouble     float64    `json:"asDouble"`
	Attributes   []otlpAttr `json:"attributes"`
}

type otlpAttr struct {
	Key   string `json:"key"`
	Value struct {
		StringValue string  `json:"stringValue"`
		IntValue    any     `json:"intValue"`
		DoubleValue float64 `json:"doubleValue"`
	} `json:"value"`
}

func attrMap(attrs []otlpAttr) map[string]string {
	m := make(map[string]string, len(attrs))
	for _, a := range attrs {
		switch {
		case a.Value.StringValue != "":
			m[a.Key] = a.Value.StringValue
		case a.Value.IntValue != nil:
			m[a.Key] = fmt.Sprintf("%v", a.Value.IntValue)
		case a.Value.DoubleValue != 0:
			m[a.Key] = strconv.FormatFloat(a.Value.DoubleValue, 'f', -1, 64)
		}
	}
	return m
}

func parseNano(raw string, fallback time.Time) time.Time {
	if raw == "" {
		return fallback
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return time.Unix(0, n).UTC()
}

// ParseOTLPMetrics extracts privacy-safe token/duration usage events from OTLP/HTTP JSON metrics.
// Prompt text and source code attributes are deliberately ignored.
func ParseOTLPMetrics(body []byte, now time.Time) (BatchResult, error) {
	var p otlpMetricsPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return BatchResult{}, fmt.Errorf("decode otlp metrics: %w", err)
	}
	type aggKey struct {
		provider, clientApp, host, session, project, model, effort string
		tsSec                                                      int64
	}
	agg := map[aggKey]*store.UsageEvent{}
	get := func(k aggKey) *store.UsageEvent {
		if ev, ok := agg[k]; ok {
			return ev
		}
		ev := &store.UsageEvent{
			Provider:  k.provider,
			ClientApp: k.clientApp,
			HostID:    k.host,
			SessionID: k.session,
			Project:   k.project,
			Model:     normalizeModel(k.model),
			Effort:    normalizeEffort(k.effort),
			TS:        time.Unix(k.tsSec, 0).UTC(),
		}
		ev.EventID = stableID("otlp", k.provider, k.clientApp, k.host, k.session, k.model, k.effort, strconv.FormatInt(k.tsSec, 10))
		agg[k] = ev
		return ev
	}

	for _, rm := range p.ResourceMetrics {
		resAttrs := attrMap(rm.Resource.Attributes)
		service := strings.ToLower(resAttrs["service.name"])
		host := resAttrs["host.name"]
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				name := strings.ToLower(m.Name)
				var points []otlpDataPoint
				if m.Sum != nil {
					points = append(points, m.Sum.DataPoints...)
				}
				if m.Gauge != nil {
					points = append(points, m.Gauge.DataPoints...)
				}
				for _, dp := range points {
					a := attrMap(dp.Attributes)
					prov, client := classifyOTLPService(service, name, a)
					val := int64FromAny(dp.AsInt)
					if val == 0 && dp.AsDouble != 0 {
						val = int64(dp.AsDouble)
					}
					ts := parseNano(dp.TimeUnixNano, now)
					model := firstNonEmpty(a["gen_ai.request.model"], a["model"], a["codex.model"])
					effort := firstNonEmpty(a["reasoning.effort"], a["effort"], a["codex.reasoning_effort"])
					k := aggKey{
						provider:  prov,
						clientApp: client,
						host:      firstNonEmpty(host, a["host.id"], "unknown"),
						session:   firstNonEmpty(a["session.id"], a["conversation.id"]),
						project:   a["project"],
						model:     normalizeModel(model),
						effort:    normalizeEffort(effort),
						tsSec:     ts.Unix(),
					}
					ev := get(k)
					tokType := strings.ToLower(firstNonEmpty(a["token.type"], a["type"], a["gen_ai.token.type"]))
					switch {
					case strings.Contains(name, "token"):
						switch {
						case strings.Contains(tokType, "cache"):
							ev.CachedInputTokens += val
						case strings.Contains(tokType, "reason"):
							ev.ReasoningTokens += val
						case strings.Contains(tokType, "out") || strings.Contains(tokType, "completion"):
							ev.OutputTokens += val
						default:
							ev.InputTokens += val
						}
					case strings.Contains(name, "tool"):
						ev.ToolCalls += val
					case strings.Contains(name, "duration"):
						ev.DurationMS += val
					}
				}
				if m.Histogram != nil && strings.Contains(name, "duration") {
					for _, dp := range m.Histogram.DataPoints {
						a := attrMap(dp.Attributes)
						prov, client := classifyOTLPService(service, name, a)
						ts := parseNano(dp.TimeUnixNano, now)
						k := aggKey{
							provider:  prov,
							clientApp: client,
							host:      firstNonEmpty(host, a["host.id"], "unknown"),
							session:   firstNonEmpty(a["session.id"], a["conversation.id"]),
							project:   a["project"],
							model:     normalizeModel(firstNonEmpty(a["gen_ai.request.model"], a["model"])),
							effort:    normalizeEffort(firstNonEmpty(a["reasoning.effort"], a["effort"])),
							tsSec:     ts.Unix(),
						}
						ev := get(k)
						ev.DurationMS += int64(dp.Sum)
					}
				}
			}
		}
	}

	var res BatchResult
	for _, ev := range agg {
		res.Events = append(res.Events, *ev)
	}
	return res, nil
}

// ParseOTLPLogs extracts metadata-only usage events from OTLP/HTTP JSON logs,
// explicitly discarding prompt/response text bodies.
func ParseOTLPLogs(body []byte, now time.Time) (BatchResult, error) {
	var p struct {
		ResourceLogs []struct {
			Resource struct {
				Attributes []otlpAttr `json:"attributes"`
			} `json:"resource"`
			ScopeLogs []struct {
				LogRecords []struct {
					TimeUnixNano string     `json:"timeUnixNano"`
					Attributes   []otlpAttr `json:"attributes"`
				} `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return BatchResult{}, fmt.Errorf("decode otlp logs: %w", err)
	}

	var res BatchResult
	for _, rl := range p.ResourceLogs {
		ra := attrMap(rl.Resource.Attributes)
		service := strings.ToLower(ra["service.name"])
		for _, sl := range rl.ScopeLogs {
			for _, rec := range sl.LogRecords {
				a := attrMap(rec.Attributes)
				inTok := int64FromAny(a["input_tokens"])
				outTok := int64FromAny(a["output_tokens"])
				cacheTok := int64FromAny(a["cached_input_tokens"])
				reasonTok := int64FromAny(a["reasoning_tokens"])
				dur := int64FromAny(a["duration_ms"])
				if inTok == 0 && outTok == 0 && cacheTok == 0 && reasonTok == 0 && dur == 0 {
					continue
				}
				prov, client := classifyOTLPService(service, a["event.name"], a)
				ts := parseNano(rec.TimeUnixNano, now)
				host := firstNonEmpty(ra["host.name"], a["host.id"], "unknown")
				session := firstNonEmpty(a["session.id"], a["conversation.id"])
				model := normalizeModel(firstNonEmpty(a["model"], a["gen_ai.request.model"]))
				effort := normalizeEffort(firstNonEmpty(a["reasoning_effort"], a["effort"]))
				res.Events = append(res.Events, store.UsageEvent{
					Provider:          prov,
					EventID:           stableID("otlp-log", prov, host, session, rec.TimeUnixNano, model, effort),
					TS:                ts,
					ClientApp:         client,
					HostID:            host,
					SessionID:         session,
					Project:           a["project"],
					Model:             model,
					Effort:            effort,
					InputTokens:       inTok,
					CachedInputTokens: cacheTok,
					OutputTokens:      outTok,
					ReasoningTokens:   reasonTok,
					DurationMS:        dur,
					ToolCalls:         int64FromAny(a["tool_calls"]),
				})
			}
		}
	}
	return res, nil
}

func classifyOTLPService(service, metricName string, attrs map[string]string) (provider, clientApp string) {
	combined := service + " " + metricName + " " + strings.ToLower(attrs["gen_ai.system"])
	switch {
	case strings.Contains(combined, "codex") || strings.Contains(combined, "openai"):
		return "codex", "codex-cli"
	case strings.Contains(combined, "gemini") || strings.Contains(combined, "antigravity"):
		return "antigravity", "gemini-cli"
	case strings.Contains(combined, "opencode"):
		return "opencode", "opencode-tui"
	case strings.Contains(combined, "hermes"):
		return "opencode", "hermes-agent"
	default:
		return firstNonEmpty(strings.ToLower(attrs["provider"]), "codex"), firstNonEmpty(attrs["client_app"], "otlp-client")
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
