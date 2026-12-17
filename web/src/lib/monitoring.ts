/**
 * Monitoring & alerts (M32) in the web interface: types, ranges and the formatting of
 * values, conditions and statuses. The server keeps the history and evaluates everything.
 */
import type { components } from './api/schema';
import { formatBytes, formatNumber, getLocale, m } from '#lib/i18n.ts';

type S = components['schemas'];
export type MonitoringQuery = S['MonitoringQueryResult'];
export type MonitoringPoint = S['MonitoringPoint'];
export type MonitoringOverview = S['MonitoringOverview'];
export type MonitoringIncident = S['MonitoringIncident'];
export type MonitoringEvent = S['MonitoringEvent'];
export type ContainerRank = S['MonitoringContainerRank'];
export type UptimeCheck = S['UptimeCheck'];
export type UptimeCheckInput = S['UptimeCheckInput'];
export type UptimeSuggestion = S['UptimeSuggestion'];
export type AlertRule = S['AlertRule'];
export type AlertRuleInput = S['AlertRuleInput'];
export type AlertMetric = S['AlertMetric'];
export type AlertQuiet = S['AlertQuiet'];
export type AlertStep = S['AlertStep'];
export type StatusPage = S['StatusPage'];
export type StatusPageInput = S['StatusPageInput'];
export type PublicStatusPage = S['PublicStatusPage'];
export type PrometheusSettings = S['PrometheusSettings'];
export type RangeKey = MonitoringQuery['range'];

export const hostRanges: RangeKey[] = ['1h', '24h', '30d', '1y'];
export const containerRanges: RangeKey[] = ['1h', '24h', '7d', '1y'];

/** Range after "in" ("4 in 7 Tagen"): German needs the dative. */
export function rangeInLabel(r: RangeKey): string {
	if (r === '7d') return m.rel040_range_in_7d();
	if (r === '30d') return m.rel040_range_in_30d();
	return rangeLabel(r);
}

export function rangeLabel(r: RangeKey): string {
	switch (r) {
		case '1h':
			return m.mon_range_1h();
		case '24h':
			return m.mon_range_24h();
		case '7d':
			return m.mon_range_7d();
		case '30d':
			return m.mon_range_30d();
		default:
			return m.mon_range_1y();
	}
}

function tag(): string {
	return getLocale() === 'en' ? 'en-GB' : 'de-DE';
}

/** Labels below a chart, evenly spread over the range. */
export function axisLabels(from: string, to: string, range: RangeKey, n = 5): string[] {
	const a = new Date(from).getTime();
	const b = new Date(to).getTime();
	const opts: Intl.DateTimeFormatOptions =
		range === '1h' || range === '24h'
			? { hour: '2-digit', minute: '2-digit' }
			: range === '7d'
				? { weekday: 'short' }
				: range === '30d'
					? { day: '2-digit', month: '2-digit' }
					: { month: 'short' };
	const f = new Intl.DateTimeFormat(tag(), opts);
	return Array.from({ length: n }, (_, i) => f.format(new Date(a + ((b - a) * i) / (n - 1))));
}

/** Time of day ("03:10"). */
export function formatClock(value: string | undefined): string {
	if (!value) return '–';
	return new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' }).format(
		new Date(value)
	);
}

/** Short weekday and time ("So 03:12"). */
export function formatDayClock(value: string): string {
	const d = new Date(value);
	const day = new Intl.DateTimeFormat(tag(), { weekday: 'short' }).format(d).replace('.', '');
	return `${day} ${formatClock(value)}`;
}

/** Date and time without year ("08.12. 22:41"). */
export function formatShortDate(value: string): string {
	return new Intl.DateTimeFormat(tag(), {
		day: '2-digit',
		month: '2-digit',
		hour: '2-digit',
		minute: '2-digit'
	}).format(new Date(value));
}

export function formatPercent(v: number | undefined | null): string {
	if (v == null || Number.isNaN(v)) return '–';
	return `${formatNumber(v, v < 10 && v !== 0 ? 1 : 0)} %`;
}

/** Availability with up to two decimals ("99,98 %", "100 %"). */
export function formatAvailability(v: number | undefined | null): string {
	if (v == null) return '–';
	return `${formatNumber(Math.floor(v * 100) / 100, 2)} %`;
}

/** Network rate in Mbit/s ("31 Mbit/s", "0,4 Mbit/s"). */
export function formatMbit(bytesPerSecond: number | undefined | null, unit = true): string {
	if (bytesPerSecond == null) return '–';
	const v = (bytesPerSecond * 8) / 1e6;
	const s = formatNumber(v, v < 10 && v !== 0 ? 1 : 0);
	return unit ? `${s} Mbit/s` : s;
}

/** Memory as "1,9 GB" (decimal GB like the mockups' totals). */
export function formatMemory(bytes: number | undefined | null): string {
	return formatBytes(bytes == null ? bytes : Math.round(bytes));
}

/** "4 min", "2 h 5 min", "3 Tage". */
export function formatDuration(seconds: number): string {
	seconds = Math.round(seconds);
	if (seconds < 60) return m.mon_dur_s({ n: Math.max(0, Math.round(seconds)) });
	if (seconds < 3600) return m.mon_dur_min({ n: Math.round(seconds / 60) });
	if (seconds < 48 * 3600) {
		const h = Math.floor(seconds / 3600);
		const min = Math.round((seconds % 3600) / 60);
		return min ? m.mon_dur_h_min({ h, min }) : m.mon_dur_h({ h });
	}
	return m.mon_dur_days({ n: Math.round(seconds / 86400) });
}

export function metricLabel(metric: AlertMetric): string {
	switch (metric) {
		case 'host_cpu':
			return m.mon_metric_host_cpu();
		case 'host_memory':
			return m.mon_metric_host_memory();
		case 'host_disk':
			return m.mon_metric_host_disk();
		case 'host_disk_days':
			return m.mon_metric_host_disk_days();
		case 'host_network':
			return m.mon_metric_host_network();
		case 'container_cpu':
			return m.mon_metric_container_cpu();
		case 'container_memory':
			return m.mon_metric_container_memory();
		case 'container_restarts':
			return m.mon_metric_container_restarts();
		case 'uptime_down':
			return m.mon_metric_uptime_down();
		case 'uptime_slow':
			return m.mon_metric_uptime_slow();
		default:
			return m.mon_metric_tls_expiry();
	}
}

export const alertMetrics: AlertMetric[] = [
	'host_cpu',
	'host_memory',
	'host_disk',
	'host_disk_days',
	'host_network',
	'container_cpu',
	'container_memory',
	'container_restarts',
	'uptime_down',
	'uptime_slow',
	'tls_expiry'
];

/** What a metric watches. */
export function metricSubject(metric: AlertMetric): 'host' | 'container' | 'check' {
	if (metric.startsWith('host_')) return 'host';
	if (metric.startsWith('container_')) return 'container';
	return 'check';
}

/** Unit after the threshold. */
export function metricUnit(metric: AlertMetric): string {
	switch (metric) {
		case 'host_cpu':
		case 'host_memory':
		case 'host_disk':
		case 'container_cpu':
		case 'container_memory':
			return '%';
		case 'host_network':
			return 'Mbit/s';
		case 'host_disk_days':
		case 'tls_expiry':
			return m.mon_unit_days();
		case 'uptime_slow':
			return 'ms';
		default:
			return '';
	}
}

function short(metric: AlertMetric): string {
	switch (metric) {
		case 'host_cpu':
		case 'container_cpu':
			return 'CPU';
		case 'host_memory':
		case 'container_memory':
			return 'RAM';
		case 'host_disk':
			return 'Disk';
		case 'host_disk_days':
			return m.mon_cond_disk_days();
		case 'host_network':
			return m.mon_cond_network();
		case 'uptime_slow':
			return m.mon_cond_latency();
		case 'tls_expiry':
			return m.mon_cond_tls();
		default:
			return '';
	}
}

/** Condition of a rule as in the table ("CPU > 85 % für 5 min"). */
export function conditionText(
	r: Pick<AlertRule, 'metric' | 'operator' | 'threshold' | 'durationSeconds'>
): string {
	if (r.metric === 'uptime_down') return m.mon_cond_down();
	if (r.metric === 'container_restarts')
		return m.mon_cond_restarts({ n: formatNumber(r.threshold) });
	const unit = metricUnit(r.metric);
	const value = `${formatNumber(r.threshold, 1)}${unit === '%' ? ' %' : unit ? ' ' + unit : ''}`;
	const text = `${short(r.metric)} ${r.operator === 'lt' ? '<' : '>'} ${value}`;
	return r.durationSeconds > 0
		? m.mon_cond_for({ cond: text, dur: formatDuration(r.durationSeconds) })
		: text;
}

/** Quiet hours as in the table ("Mo–Fr 22–6 Uhr leise"). */
export function quietText(q: AlertQuiet | undefined): string {
	if (!q) return '–';
	const parts: string[] = [];
	const days = q.weekdays ?? [];
	if (q.from && q.to && days.length) {
		const names = weekdayNames();
		const sorted = [...days].sort((a, b) => a - b);
		const contiguous = sorted.every((d, i) => i === 0 || d === sorted[i - 1]! + 1);
		const dayText =
			contiguous && sorted.length > 1
				? `${names[sorted[0]! - 1]}–${names[sorted[sorted.length - 1]! - 1]}`
				: sorted.map((d) => names[d - 1]).join(', ');
		parts.push(m.mon_quiet_window({ days: dayText, from: hour(q.from), to: hour(q.to) }));
	}
	if (q.weekend) parts.push(m.mon_quiet_weekend());
	return parts.length ? parts.join(', ') : '–';
}

function hour(hhmm: string): string {
	const [h, mm] = hhmm.split(':');
	return mm === '00' ? String(Number(h)) : hhmm;
}

/** Monday … Sunday, short. */
export function weekdayNames(): string[] {
	const f = new Intl.DateTimeFormat(tag(), { weekday: 'short' });
	// 2026-12-14 is a Monday.
	return Array.from({ length: 7 }, (_, i) =>
		f.format(new Date(Date.UTC(2026, 11, 14 + i, 12))).replace('.', '')
	);
}

/** Kind of a notification channel as a word ("E-Mail", "Push"). */
export function channelKindLabel(kind: string | undefined): string {
	switch (kind) {
		case 'email':
			return m.mon_ch_email();
		case 'ntfy':
		case 'gotify':
		case 'pushover':
			return 'Push';
		case 'slack':
			return 'Slack';
		case 'teams':
			return 'Teams';
		case 'discord':
			return 'Discord';
		case 'telegram':
			return 'Telegram';
		case 'matrix':
			return 'Matrix';
		case 'webhook':
			return 'Webhook';
		default:
			return kind ?? '?';
	}
}

/** Escalation as in the table ("E-Mail → Push → SMS"). */
export function escalationText(steps: AlertStep[]): string {
	if (!steps.length) return '–';
	return steps.map((s) => channelKindLabel(s.channelKind)).join(' → ');
}

export type Tone = 'ok' | 'warn' | 'danger' | 'neutral';

export function uptimeTone(status: UptimeCheck['status']): Tone {
	switch (status) {
		case 'ok':
			return 'ok';
		case 'slow':
		case 'expiring':
		case 'partial':
			return 'warn';
		case 'down':
			return 'danger';
		default:
			return 'neutral';
	}
}

export function uptimeStatusLabel(status: UptimeCheck['status']): string {
	switch (status) {
		case 'ok':
			return m.mon_up_ok();
		case 'slow':
			return m.mon_up_slow();
		case 'expiring':
			return m.mon_up_expiring();
		case 'partial':
			return m.mon_up_partial();
		case 'down':
			return m.mon_up_down();
		default:
			return m.mon_up_unknown();
	}
}

export const toneDot: Record<Tone, string> = {
	ok: 'bg-dot-ok',
	warn: 'bg-status-warning',
	danger: 'bg-status-danger',
	neutral: 'bg-dot-neutral'
};

export const toneText: Record<Tone, string> = {
	ok: 'text-success-ink',
	warn: 'text-warning-ink',
	danger: 'text-danger-ink',
	neutral: 'text-ink-muted'
};

/** Chip colours of the check kinds (HTTP blue, TCP violet, TLS green). */
export const kindChip: Record<UptimeCheck['kind'], string> = {
	http: 'bg-[#eaf1fc] text-[#1f4b99]',
	tcp: 'bg-[#f3eefe] text-[#6d28d9]',
	tls: 'bg-[#e6faf6] text-[#0f766e]'
};
