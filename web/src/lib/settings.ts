import type { RuntimeSettings } from './types';

function isFiniteNumber(v: unknown): v is number {
	return typeof v === 'number' && Number.isFinite(v);
}

export function normalizeSettings(rs: RuntimeSettings): RuntimeSettings {
	const copy: RuntimeSettings = JSON.parse(JSON.stringify(rs)) as RuntimeSettings;
	if (!copy.quiet_hours) {
		copy.quiet_hours = { start_hour: 0, end_hour: copy.active_hours?.start_hour ?? 9 };
	}
	for (const key of Object.keys(copy.providers)) {
		if (copy.providers[key].poll_interval_minutes === undefined) {
			copy.providers[key].poll_interval_minutes = 0;
		}
		if (copy.providers[key].five_hour_share_pct === undefined) {
			copy.providers[key].five_hour_share_pct = 0;
		}
		if (copy.providers[key].weekly_share_pct === undefined) {
			copy.providers[key].weekly_share_pct = 0;
		}
	}
	if (copy.alerts.morning_brief && !Array.isArray(copy.alerts.morning_brief.providers)) {
		copy.alerts.morning_brief.providers = [];
	}
	if (copy.alerts.enable_special_reset_alerts === undefined) {
		copy.alerts.enable_special_reset_alerts = true;
	}
	if (copy.alerts.morning_brief) {
		copy.alerts.enable_daily_morning_brief = copy.alerts.morning_brief.enabled;
	}
	return copy;
}

export function serializeSettings(rs: RuntimeSettings | null): string {
	if (!rs) return '';
	return JSON.stringify(rs);
}

/**
 * Validates settings before saving so transient mid-keystroke edits (like clearing a number input)
 * do not trigger failed PUT requests or clobber user input.
 */
export function validateSettingsForSave(rs: RuntimeSettings): string | null {
	if (!rs.timezone || rs.timezone.trim() === '') {
		return 'Timezone is required (e.g. UTC or America/New_York).';
	}
	if (
		!isFiniteNumber(rs.active_hours?.start_hour) ||
		!isFiniteNumber(rs.active_hours?.end_hour) ||
		rs.active_hours.start_hour < 0 ||
		rs.active_hours.start_hour > 23 ||
		rs.active_hours.end_hour < 1 ||
		rs.active_hours.end_hour > 24
	) {
		return 'Active hours must have start 0–23 and end 1–24.';
	}
	if (
		!isFiniteNumber(rs.quiet_hours?.start_hour) ||
		!isFiniteNumber(rs.quiet_hours?.end_hour) ||
		rs.quiet_hours.start_hour < 0 ||
		rs.quiet_hours.start_hour > 23 ||
		rs.quiet_hours.end_hour < 0 ||
		rs.quiet_hours.end_hour > 24
	) {
		return 'Quiet hours must have start 0–23 and end 0–24.';
	}
	const p = rs.polling;
	if (!isFiniteNumber(p.interval_minutes) || p.interval_minutes < 5 || p.interval_minutes > 1440) {
		return 'Global poll interval must be 5–1440 minutes.';
	}
	if (
		!isFiniteNumber(p.jitter_min_minutes) ||
		!isFiniteNumber(p.jitter_max_minutes) ||
		p.jitter_min_minutes < 0 ||
		p.jitter_max_minutes < p.jitter_min_minutes
	) {
		return 'Jitter max must be greater than or equal to jitter min.';
	}
	if (
		!isFiniteNumber(p.post_reset_delay_min_minutes) ||
		!isFiniteNumber(p.post_reset_delay_max_minutes) ||
		p.post_reset_delay_min_minutes < 0 ||
		p.post_reset_delay_max_minutes < p.post_reset_delay_min_minutes
	) {
		return 'Post-reset delay max must be greater than or equal to min.';
	}
	if (!isFiniteNumber(p.version_check_interval_hours) || p.version_check_interval_hours < 1) {
		return 'CLI version check interval must be at least 1 hour.';
	}
	const a = rs.alerts;
	for (const [label, val, min, max] of [
		['5h Warning (%)', a.warn_5h_pct, 0, 100],
		['5h Critical (%)', a.crit_5h_pct, 0, 100],
		['Weekly Warning (%)', a.warn_weekly_pct, 0, 100],
		['Underuse lead (hours)', a.weekly_underuse_lead_hours, 0, 168],
		['Target remaining (%)', a.weekly_target_remaining_pct, 0, 100],
		['Min remaining (%)', a.weekly_underuse_min_remaining_pct, 0, 100],
		['Same-rule cooldown (min)', a.same_rule_cooldown_minutes, 0, 1440],
		['Reset group window (min)', a.reset_group_window_minutes, 0, 240],
		['Alert batch window (sec)', a.batch_window_seconds, 0, 600],
		['Fast-unblock threshold (%)', a.fast_unblock_threshold_pct, 0, 100],
		['Idle 5h threshold (%)', a.idle_5h_threshold_pct, 0, 50],
		['Idle cycles before notice', a.idle_streak_resets, 1, 20]
	] as const) {
		if (!isFiniteNumber(val) || val < min || val > max) {
			return `${label} must be between ${min} and ${max}.`;
		}
	}
	const mb = a.morning_brief;
	if (mb) {
		if (
			mb.format !== 'executive' &&
			mb.format !== 'color_blocks' &&
			mb.format !== 'cards' &&
			mb.format !== 'detailed' &&
			mb.format !== 'compact'
		) {
			return 'Telegram style must be executive, color_blocks, cards, detailed, or compact.';
		}
		if (mb.schedule_mode !== 'quiet_end' && mb.schedule_mode !== 'custom_time') {
			return 'Morning brief schedule must be quiet_end or custom_time.';
		}
		if (!/^([01]\d|2[0-3]):[0-5]\d$/.test((mb.custom_time ?? '').trim())) {
			return 'Custom morning brief time must use 24h HH:MM format (e.g. 09:00).';
		}
		if (!isFiniteNumber(mb.delay_minutes) || mb.delay_minutes < 0 || mb.delay_minutes > 180) {
			return 'Morning brief delay must be 0–180 minutes.';
		}
	}
	for (const [key, prov] of Object.entries(rs.providers)) {
		if (!isFiniteNumber(prov.monthly_price_usd) || prov.monthly_price_usd < 0) {
			return `Provider ${key} monthly price must be 0 or higher.`;
		}
		if (
			!isFiniteNumber(prov.billing_reset_day) ||
			prov.billing_reset_day < 1 ||
			prov.billing_reset_day > 28
		) {
			return `Provider ${key} billing day must be 1–28.`;
		}
		const poll = prov.poll_interval_minutes ?? 0;
		if (!isFiniteNumber(poll) || (poll !== 0 && (poll < 5 || poll > 1440))) {
			return `Provider ${key} poll interval must be 0 or 5–1440 minutes.`;
		}
		const share5 = prov.five_hour_share_pct ?? 0;
		if (!isFiniteNumber(share5) || share5 < 0 || share5 > 100) {
			return `Provider ${key} 5h → Wk prior must be 0–100%.`;
		}
		const shareW = prov.weekly_share_pct ?? 0;
		if (!isFiniteNumber(shareW) || shareW < 0 || shareW > 100) {
			return `Provider ${key} Wk → Mo prior must be 0–100%.`;
		}
	}
	for (const row of rs.model_pricing) {
		if (
			!isFiniteNumber(row.input_per_1m) ||
			!isFiniteNumber(row.cached_input_per_1m) ||
			!isFiniteNumber(row.output_per_1m) ||
			!isFiniteNumber(row.reasoning_per_1m)
		) {
			return `Model pricing for ${row.provider}/${row.model} must contain valid numbers.`;
		}
	}
	return null;
}

export interface PreviewLinePart {
	kind: 'blank' | 'summary' | 'header' | 'color_bar' | 'bar' | 'plan' | 'bullet' | 'callout' | 'text';
	icon?: string;
	bold?: string;
	code?: string;
	bars?: string;
	code2?: string;
	rest?: string;
	indented?: boolean;
}

export type PreviewBlock =
	| { kind: 'line'; line: PreviewLinePart }
	| { kind: 'card'; lines: PreviewLinePart[] }
	| { kind: 'expandable'; headerBold: string; headerRest?: string; lines: PreviewLinePart[] };

const STATUS_DOTS = ['🔴', '🟠', '🟡', '🟢', '⚪'];

function hasColorSquare(s: string): boolean {
	return (
		s.includes('🟩') ||
		s.includes('🟨') ||
		s.includes('🟧') ||
		s.includes('🟥') ||
		s.includes('⬜')
	);
}

export function parseTelegramPreviewLine(raw: string): PreviewLinePart {
	const trimmed = raw.trim();
	if (trimmed === '') return { kind: 'blank' };
	const indented = raw.length > raw.trimStart().length;

	if (trimmed.startsWith('📊 ')) {
		return { kind: 'summary', rest: trimmed };
	}

	for (const icon of ['🔷', '🌙']) {
		if (trimmed.startsWith(`${icon} `)) {
			return { kind: 'header', icon, bold: trimmed.slice(icon.length + 1), indented };
		}
	}

	if (trimmed.startsWith('💡 ')) {
		return { kind: 'callout', rest: trimmed };
	}

	if (hasColorSquare(trimmed)) {
		const sepIdx = trimmed.indexOf(' · ');
		const left = sepIdx !== -1 ? trimmed.slice(0, sepIdx) : trimmed;
		const rest = sepIdx !== -1 ? trimmed.slice(sepIdx + 3) : undefined;
		const parts = left.trim().split(/\s+/);
		if (parts.length >= 2 && hasColorSquare(parts[0])) {
			const bars = parts[0];
			const code = left.slice(left.indexOf(bars) + bars.length).trim();
			return { kind: 'color_bar', bars, code, rest, indented };
		}
		if (parts.length >= 3 && hasColorSquare(parts[1])) {
			const code = parts[0];
			const bars = parts[1];
			const afterBars = left.slice(left.indexOf(bars) + bars.length).trim();
			return { kind: 'color_bar', code, bars, code2: afterBars, rest, indented };
		}
		return { kind: 'text', rest: trimmed, indented };
	}

	if (
		trimmed.includes('▰') ||
		trimmed.includes('▱') ||
		(trimmed.includes('[') &&
			trimmed.includes(']') &&
			(trimmed.includes('█') || trimmed.includes('░')))
	) {
		let icon: string | undefined;
		let body = trimmed;
		for (const dot of STATUS_DOTS) {
			if (body.startsWith(`${dot} `)) {
				icon = dot;
				body = body.slice(dot.length + 1);
				break;
			}
		}
		const sepIdx = body.indexOf(' · ');
		if (sepIdx !== -1) {
			return {
				kind: 'bar',
				icon,
				code: body.slice(0, sepIdx),
				rest: body.slice(sepIdx + 3),
				indented
			};
		}
		return { kind: 'bar', icon, code: body, indented };
	}

	for (const dot of STATUS_DOTS) {
		if (trimmed.startsWith(`${dot} `)) {
			const rest = trimmed.slice(dot.length + 1);
			if (rest.startsWith('5h ') || rest.startsWith('Wk ') || rest.startsWith('Mo ')) {
				const sepIdx = rest.indexOf(' · ');
				return {
					kind: 'bar',
					icon: dot,
					code: sepIdx !== -1 ? rest.slice(0, sepIdx) : rest,
					rest: sepIdx !== -1 ? rest.slice(sepIdx + 3) : undefined,
					indented
				};
			}
			const split5h = rest.indexOf(' · 5h ');
			if (split5h !== -1) {
				const name = rest.slice(0, split5h);
				const tail = rest.slice(split5h + 6);
				const parenIdx = tail.indexOf(' (');
				if (parenIdx !== -1) {
					return {
						kind: 'header',
						icon: dot,
						bold: name,
						code: `5h ${tail.slice(0, parenIdx)}`,
						rest: tail.slice(parenIdx + 1),
						indented
					};
				}
				return { kind: 'header', icon: dot, bold: name, code: `5h ${tail}`, indented };
			}
			return { kind: 'header', icon: dot, bold: rest, indented };
		}
	}

	if (trimmed.startsWith('↳ ')) {
		const rest = trimmed.slice(2);
		const colonIdx = rest.indexOf(': ');
		if (colonIdx !== -1 && colonIdx <= 28) {
			return {
				kind: 'plan',
				bold: rest.slice(0, colonIdx + 1),
				rest: rest.slice(colonIdx + 2),
				indented
			};
		}
		return { kind: 'plan', rest, indented };
	}

	if (trimmed.startsWith('• ')) {
		const rest = trimmed.slice(2);
		const colonIdx = rest.indexOf(': ');
		if (!rest.startsWith('[') && colonIdx !== -1 && colonIdx <= 45) {
			return {
				kind: 'bullet',
				bold: rest.slice(0, colonIdx + 1),
				rest: rest.slice(colonIdx + 2),
				indented
			};
		}
		return { kind: 'bullet', bold: rest, indented };
	}

	return { kind: 'text', rest: trimmed, indented };
}

export function parseTelegramPreviewLines(body: string): PreviewLinePart[] {
	return body.split('\n').map(parseTelegramPreviewLine);
}

export function parseTelegramPreviewBlocks(body: string): PreviewBlock[] {
	const rawLines = body.split('\n');
	const blocks: PreviewBlock[] = [];

	for (let i = 0; i < rawLines.length; ) {
		const trimmed = rawLines[i].trim();

		if (trimmed.startsWith('┃ ') || trimmed === '┃') {
			const cardLines: PreviewLinePart[] = [];
			while (i < rawLines.length) {
				const t = rawLines[i].trim();
				if (!t.startsWith('┃ ') && t !== '┃') break;
				const inner = t.startsWith('┃ ') ? t.slice(2) : '';
				cardLines.push(parseTelegramPreviewLine(inner));
				i++;
			}
			blocks.push({ kind: 'card', lines: cardLines });
			continue;
		}

		if (trimmed.startsWith('▸ ')) {
			const firstInner = trimmed.slice(2);
			let headerBold = firstInner;
			let headerRest: string | undefined;
			const colonIdx = firstInner.indexOf(': ');
			if (colonIdx !== -1 && colonIdx <= 28) {
				headerBold = firstInner.slice(0, colonIdx + 1);
				headerRest = firstInner.slice(colonIdx + 2);
			}
			const expLines: PreviewLinePart[] = [];
			i++;
			while (i < rawLines.length) {
				const t = rawLines[i].trim();
				if (!t.startsWith('▸ ')) break;
				expLines.push(parseTelegramPreviewLine(t.slice(2)));
				i++;
			}
			blocks.push({ kind: 'expandable', headerBold, headerRest, lines: expLines });
			continue;
		}

		blocks.push({ kind: 'line', line: parseTelegramPreviewLine(rawLines[i]) });
		i++;
	}

	return blocks;
}
