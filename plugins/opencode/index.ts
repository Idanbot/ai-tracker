/**
 * Thin passive OpenCode plugin that captures allowance / retry-after response metadata
 * without polling any undocumented endpoint or slowing down requests.
 */

export interface AllowanceMetadata {
  used5hPct?: number;
  usedWeeklyPct?: number;
  usedMonthlyPct?: number;
  reset5hAt?: string;
  resetWeeklyAt?: string;
  resetMonthlyAt?: string;
}

const HUB_URL = (process.env.AI_TRACKER_HUB_URL ?? 'http://127.0.0.1:8080').replace(/\/+$/, '');
const INGEST_TOKEN = process.env.HUB_INGEST_TOKEN ?? '';

export function parseAllowanceHeaders(headers: Headers): AllowanceMetadata | null {
  const out: AllowanceMetadata = {};
  let found = false;

  const rawAllowance = headers.get('opencode-allowance') ?? headers.get('x-opencode-allowance');
  if (rawAllowance) {
    try {
      const parsed = JSON.parse(rawAllowance) as Record<string, unknown>;
      if (typeof parsed.used_5h_pct === 'number') {
        out.used5hPct = parsed.used_5h_pct;
        found = true;
      }
      if (typeof parsed.used_weekly_pct === 'number') {
        out.usedWeeklyPct = parsed.used_weekly_pct;
        found = true;
      }
      if (typeof parsed.used_monthly_pct === 'number') {
        out.usedMonthlyPct = parsed.used_monthly_pct;
        found = true;
      }
    } catch {
      // Ignore malformed header values.
    }
  }

  const retryAfter = headers.get('retry-after');
  if (retryAfter) {
    const secs = Number(retryAfter);
    if (Number.isFinite(secs) && secs > 0) {
      out.used5hPct = 100;
      out.reset5hAt = new Date(Date.now() + secs * 1000).toISOString();
      found = true;
    }
  }

  return found ? out : null;
}

export async function forwardPassiveSnapshot(meta: AllowanceMetadata): Promise<void> {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 2000);
  try {
    const reqHeaders: Record<string, string> = { 'Content-Type': 'application/json' };
    if (INGEST_TOKEN) {
      reqHeaders['Authorization'] = `Bearer ${INGEST_TOKEN}`;
    }
    await fetch(`${HUB_URL}/api/v1/ingest/events`, {
      method: 'POST',
      headers: reqHeaders,
      signal: controller.signal,
      body: JSON.stringify({
        events: [],
        snapshots: [
          {
            ts: new Date().toISOString(),
            provider: 'opencode',
            bucket_group: 'opencode-go',
            plan_type: 'go',
            source: 'passive_header',
            has_5h_window: true,
            used_5h_pct: meta.used5hPct ?? 0,
            reset_5h_at: meta.reset5hAt,
            has_weekly_window: true,
            used_weekly_pct: meta.usedWeeklyPct ?? 0,
            reset_weekly_at: meta.resetWeeklyAt,
            has_monthly_window: typeof meta.usedMonthlyPct === 'number',
            used_monthly_pct: meta.usedMonthlyPct ?? 0,
            reset_monthly_at: meta.resetMonthlyAt
          }
        ]
      })
    });
  } catch {
    // Fail-open: telemetry must never interrupt OpenCode sessions.
  } finally {
    clearTimeout(timer);
  }
}

export default async function aiTrackerPlugin() {
  return {
    'response.headers': async (headers: Headers) => {
      const meta = parseAllowanceHeaders(headers);
      if (meta) {
        void forwardPassiveSnapshot(meta);
      }
    }
  };
}
