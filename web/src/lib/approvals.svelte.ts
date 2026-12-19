import { api, call } from '#lib/api/client.ts';
import type { components } from './api/schema';
import type { Tone } from '#lib/containers.ts';
import { getLocale, m } from '#lib/i18n.ts';

type Schemas = components['schemas'];

export type ApprovalRequest = Schemas['ApprovalRequest'];
export type ApprovalStatus = Schemas['ApprovalStatus'];
export type ApprovalSummary = Schemas['ApprovalSummary'];
export type PlanStep = Schemas['PlanStep'];
export type AssistantStatus = Schemas['AssistantStatus'];
export type AssistantSettings = Schemas['AssistantSettings'];
export type AssistantTool = Schemas['AssistantTool'];
export type Conversation = Schemas['Conversation'];
export type AssistantRules = Schemas['AssistantRules'];
export type AssistantUsage = Schemas['AssistantUsage'];
export type MaintenanceWindow = Schemas['MaintenanceWindow'];
export type MaintenanceWindowRequest = Schemas['MaintenanceWindowRequest'];
export type ScheduleChoice = Schemas['ApprovalScheduleChoice'];
export type ScheduleOption = Schemas['ScheduleOption'];
export type Weekday = MaintenanceWindow['weekdays'][number];
export type ScheduleOptions = Schemas['ApprovalScheduleOptions'];

export interface DecideOptions {
	/** 1-based positions of the approved steps; undefined: all. */
	steps?: number[];
	schedule?: ScheduleChoice;
	/** Names typed for dangerous steps (0.8.0). */
	confirmations?: string[];
	/** Other sources for secret values (0.8.0). */
	secrets?: Schemas['ApprovalSecretChoice'][];
}
export type ConversationDetail = Schemas['ConversationDetail'];
export type ChatMessage = Schemas['ChatMessage'];
export type ChatBlock = Schemas['ChatBlock'];

export const approvalHref = (id: string) => `/approvals/${encodeURIComponent(id)}`;

export function approvalStatusLabel(s: ApprovalStatus): string {
	return {
		pending: m.approval_status_pending,
		scheduled: m.asst2_status_scheduled,
		approved: m.approval_status_approved,
		rejected: m.approval_status_rejected,
		expired: m.approval_status_expired,
		executed: m.approval_status_executed,
		failed: m.approval_status_failed,
		cancelled: m.approval_status_cancelled,
		waiting: m.tool_status_waiting
	}[s]();
}

export function approvalStatusTone(s: ApprovalStatus): Tone {
	switch (s) {
		case 'pending':
		case 'waiting':
			return 'warn';
		case 'approved':
		case 'scheduled':
			return 'info';
		case 'executed':
			return 'ok';
		case 'failed':
		case 'rejected':
			return 'error';
		default:
			return 'neutral';
	}
}

export function stepStatusLabel(s: PlanStep['status']): string {
	return {
		pending: m.approval_step_pending,
		running: m.approval_step_running,
		succeeded: m.approval_step_succeeded,
		failed: m.approval_step_failed,
		skipped: m.approval_step_skipped,
		waiting: m.tool_step_waiting
	}[s]();
}

export function stepStatusTone(s: PlanStep['status']): Tone {
	return s === 'succeeded'
		? 'ok'
		: s === 'failed'
			? 'error'
			: s === 'running'
				? 'info'
				: s === 'waiting'
					? 'warn'
					: 'neutral';
}

/** The step a waiting plan waits for (a step for a person). */
export function waitingStep(a: ApprovalRequest): { step: PlanStep; n: number } | undefined {
	const i = a.steps.findIndex((s) => s.status === 'waiting');
	const step = a.steps[i];
	return step ? { step, n: i + 1 } : undefined;
}

export function levelLabel(level: ApprovalRequest['level']): string {
	return level === 'critical' ? m.approval_level_critical() : m.approval_level_change();
}

export function categoryLabel(c: AssistantTool['category']): string {
	return {
		read: m.ai_category_read,
		change: m.ai_category_change,
		critical: m.ai_category_critical
	}[c]();
}

export function connectionLabel(c: ApprovalRequest['connection']): string {
	return { api: m.approval_conn_api, mcp: m.approval_conn_mcp, chat: m.approval_conn_chat }[c]();
}

export function actorKindLabel(k: ApprovalRequest['actorKind']): string {
	return {
		user: m.approval_actor_user,
		service: m.approval_actor_service,
		assistant: m.approval_actor_assistant
	}[k]();
}

/** Why the current user may not decide; undefined when they may. */
export function cannotDecideText(reason: string | undefined): string | undefined {
	switch (reason) {
		case undefined:
		case '':
			return undefined;
		case 'own_request':
			return m.approval_reason_own();
		case 'already_decided':
			return m.approval_reason_decided();
		case 'service_account':
			return m.approval_reason_service();
		case 'session_required':
			return m.approval_reason_session();
		case 'forbidden':
			return m.approval_reason_forbidden();
		case 'not_pending':
			return m.approval_reason_not_pending();
		default:
			return reason;
	}
}

/** Remaining time until `iso` as "mm:ss" or "h:mm:ss"; "0:00" when passed. */
export function countdown(iso: string, now: number): string {
	const left = Math.max(0, Math.floor((new Date(iso).getTime() - now) / 1000));
	const h = Math.floor(left / 3600);
	const mm = Math.floor((left % 3600) / 60);
	const ss = String(left % 60).padStart(2, '0');
	return h > 0 ? `${h}:${String(mm).padStart(2, '0')}:${ss}` : `${mm}:${ss}`;
}

/** Shared state of the header bell and the kill-switch banner. */
class ApprovalSummaryStore {
	summary = $state<ApprovalSummary | undefined>();

	async refresh(): Promise<void> {
		try {
			this.summary = await call(api.GET('/approvals/summary'));
		} catch {
			// The bell is optional; errors show on the pages themselves.
		}
	}
}

export const approvalSummary = new ApprovalSummaryStore();

export const weekdays: Weekday[] = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];

export function weekdayShort(d: Weekday): string {
	return {
		mon: m.asst2_day_mon,
		tue: m.asst2_day_tue,
		wed: m.asst2_day_wed,
		thu: m.asst2_day_thu,
		fri: m.asst2_day_fri,
		sat: m.asst2_day_sat,
		sun: m.asst2_day_sun
	}[d]();
}

function weekdayLong(d: Weekday): string {
	return {
		mon: m.asst2_dayl_mon,
		tue: m.asst2_dayl_tue,
		wed: m.asst2_dayl_wed,
		thu: m.asst2_dayl_thu,
		fri: m.asst2_dayl_fri,
		sat: m.asst2_dayl_sat,
		sun: m.asst2_dayl_sun
	}[d]();
}

/** "täglich", "Mo–Fr", "Sa", "Mo, Mi" or "2. Dienstag im Monat". */
export function windowDays(w: Pick<MaintenanceWindow, 'weekdays' | 'weekOfMonth'>): string {
	const idx = w.weekdays.map((d) => weekdays.indexOf(d)).sort((a, b) => a - b);
	if (w.weekOfMonth > 0 && idx.length) {
		const days = idx.map((i) => weekdayLong(weekdays[i] ?? 'mon')).join(', ');
		return w.weekOfMonth === 5
			? m.asst2_days_last({ days })
			: m.asst2_days_nth({ n: w.weekOfMonth, days });
	}
	if (idx.length === 7) return m.asst2_days_daily();
	const contiguous = idx.length > 2 && idx.every((v, i) => i === 0 || v === (idx[i - 1] ?? 0) + 1);
	if (contiguous) {
		return `${weekdayShort(weekdays[idx[0] ?? 0] ?? 'mon')}–${weekdayShort(weekdays[idx.at(-1) ?? 0] ?? 'mon')}`;
	}
	return idx.map((i) => weekdayShort(weekdays[i] ?? 'mon')).join(', ');
}

/** "täglich 23:00–01:00". */
export function windowText(w: MaintenanceWindow): string {
	return `${windowDays(w)} ${w.start}–${w.end}`;
}

const locale = () => (getLocale() === 'en' ? 'en-GB' : 'de-DE');

/** Calendar day of t in time zone tz (browser zone if undefined) as days since 1970. */
function dayNumber(t: Date, tz?: string): number {
	const [y, mo, d] = new Intl.DateTimeFormat('en-CA', {
		timeZone: tz,
		year: 'numeric',
		month: '2-digit',
		day: '2-digit'
	})
		.format(t)
		.split('-')
		.map(Number);
	return Date.UTC(y ?? 1970, (mo ?? 1) - 1, d ?? 1) / 86400000;
}

/** HH:MM of a time in tz (browser zone if undefined). */
export function clockTime(iso: string, tz?: string): string {
	return new Date(iso).toLocaleTimeString(locale(), {
		hour: '2-digit',
		minute: '2-digit',
		timeZone: tz
	});
}

function shortDate(d: Date, tz: string | undefined, year: boolean): string {
	return d
		.toLocaleDateString(locale(), {
			weekday: 'short',
			day: '2-digit',
			month: '2-digit',
			timeZone: tz,
			...(year ? { year: 'numeric' } : {})
		})
		.replace(/^(\p{L}+)\.?,?/u, '$1');
}

/** "Heute 23:00", "Morgen 06:00" or "Sa 12.12., 06:00". */
export function whenText(iso: string, now: number, tz?: string): string {
	const d = new Date(iso);
	const days = dayNumber(d, tz) - dayNumber(new Date(now), tz);
	const time = clockTime(iso, tz);
	if (days === 0) return m.asst2_when_today({ time });
	if (days === 1) return m.asst2_when_tomorrow({ time });
	return m.asst2_when_date({ date: shortDate(d, tz, false), time });
}

/** "heute um 23:00", "morgen um 06:00" or "am Sa 12.12. um 06:00". */
export function atText(iso: string, now: number, tz?: string): string {
	const d = new Date(iso);
	const days = dayNumber(d, tz) - dayNumber(new Date(now), tz);
	const time = clockTime(iso, tz);
	if (days === 0) return m.asst2_at_today({ time });
	if (days === 1) return m.asst2_at_tomorrow({ time });
	return m.asst2_at_date({ date: shortDate(d, tz, false), time });
}

/** "heute 23:00", "Sa 12.12." or "Di 12.01.2027" for the next start of a window. */
export function nextText(iso: string, now: number, tz?: string): string {
	const d = new Date(iso);
	if (dayNumber(d, tz) === dayNumber(new Date(now), tz)) {
		return m.asst2_next_today({ time: clockTime(iso, tz) });
	}
	const sameYear =
		new Intl.DateTimeFormat('en', { year: 'numeric', timeZone: tz }).format(d) ===
		new Intl.DateTimeFormat('en', { year: 'numeric', timeZone: tz }).format(new Date(now));
	return shortDate(d, tz, !sameYear);
}

/** "in 1 h 56 min" until iso. */
export function untilText(iso: string, now: number): string {
	const mins = Math.max(0, Math.round((new Date(iso).getTime() - now) / 60000));
	const h = Math.floor(mins / 60);
	const mm = mins % 60;
	if (h >= 48) return m.asst2_in_days({ days: Math.round(h / 24) });
	return h > 0 ? m.asst2_in_hours({ h, m: mm }) : m.asst2_in_minutes({ m: mm });
}

/** "Schritt 1", "Schritte 1 und 2", "Schritte 1, 3 und 4", "Schritte 1–3". */
export function stepsText(nums: number[]): string {
	if (nums.length === 1) return m.asst2_step_one({ n: nums[0] ?? 0 });
	// Three or more steps in a row read as a range: "Schritte 1–3".
	if (nums.length > 2 && nums.every((n, i) => i === 0 || n === nums[i - 1]! + 1)) {
		return m.fx050_steps_range({ from: nums[0] ?? 0, to: nums.at(-1) ?? 0 });
	}
	return m.asst2_steps_many({
		list: nums.slice(0, -1).join(', '),
		last: nums.at(-1) ?? 0
	});
}

/** Shared state of the assistant's daily counter for header and side panel. */
class UsageStore {
	usage = $state<AssistantUsage | undefined>();

	async refresh(): Promise<void> {
		try {
			this.usage = await call(api.GET('/assistant/usage'));
		} catch {
			// Optional; shown where it loads.
		}
	}
}

export const assistantUsage = new UsageStore();
