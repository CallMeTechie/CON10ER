/**
 * Support-Anfragen (0.6.0): requests travel up level by level (Mandanten-Admin, Provider,
 * Betreiber, Hersteller). The server decides who sees what; these helpers only label and
 * colour what it returns.
 */
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';
import type { Level } from '#lib/settings-nav.ts';
import { session } from '#lib/session.svelte.ts';
import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';

type S = components['schemas'];
export type SupportRequest = S['SupportRequest'];
export type SupportRequestSummary = S['SupportRequestSummary'];
export type SupportRequestMessage = S['SupportRequestMessage'];
export type SupportRequestFile = S['SupportRequestFile'];
export type SupportRequestLevel = S['SupportRequestLevel'];
export type SupportRequestStatus = S['SupportRequestStatus'];
export type SupportRoute = S['SupportRoute'];
export type SupportPathStep = S['SupportPathStep'];
export type VendorSupport = S['VendorSupport'];
export type Topic = S['SupportRequestSummary']['topic'];

/** Colour level of the settings for a request level (the person is "me"). */
export function levelColour(l: SupportRequestLevel): Level {
	return l === 'user' ? 'me' : l;
}

/** The support inbox is for administrators of a tenant, a provider or the server. */
export const canSupportInbox = (): boolean =>
	!session.view && (isPlatformAdmin() || !!meTenant()?.providerId || session.can('user:manage'));

export const TOPICS: Topic[] = ['access', 'containers', 'backups', 'other'];

export function topicLabel(t: Topic): string {
	return {
		access: m.sr06_topic_access(),
		containers: m.sr06_topic_containers(),
		backups: m.sr06_topic_backups(),
		other: m.sr06_topic_other()
	}[t];
}

export function statusLabel(s: SupportRequestStatus): string {
	return {
		new: m.sr06_status_new(),
		open: m.sr06_status_open(),
		waiting: m.sr06_status_waiting(),
		vendor: m.sr06_status_vendor(),
		done: m.sr06_status_done()
	}[s];
}

/** Badge colours of a status (Neu cyan, Offen indigo, Wartet amber, Beim Hersteller red, Erledigt grey). */
export function statusClass(s: SupportRequestStatus): string {
	return {
		new: 'bg-[#e8f7fd] text-[#075985]',
		open: 'bg-[#eef2ff] text-[#3730a3]',
		waiting: 'bg-[#fef4e2] text-[#92400e]',
		vendor: 'bg-lv-vendor-bg text-lv-vendor',
		done: 'bg-[#f1f3f7] text-ink-muted'
	}[s];
}

export function urgencyLabel(u: SupportRequestSummary['urgency']): string {
	return {
		low: m.sr06_urgency_low(),
		normal: m.sr06_urgency_normal(),
		high: m.sr06_urgency_high()
	}[u];
}

/** Name of a level in lists ("Provider", "Server / Betreiber", …). */
export function levelLabel(l: SupportRequestLevel): string {
	return {
		user: m.sr06_level_user(),
		tenant: m.sr06_level_tenant(),
		provider: m.sr06_level_provider(),
		server: m.sr06_level_server(),
		vendor: m.sr06_level_vendor()
	}[l];
}

/** Initials of a person ("Lena Fischer" → "LF"). */
export function initials(name: string): string {
	const w = name.split(/\s+/).filter(Boolean);
	if (w.length === 0) return '?';
	if (w.length === 1) return w[0]!.slice(0, 2).toUpperCase();
	return ((w[0]![0] ?? '') + (w[w.length - 1]![0] ?? '')).toUpperCase();
}

/** Avatar colour of an author by level. */
export function avatarClass(l: SupportRequestLevel): string {
	return {
		user: 'bg-[#0f766e]',
		tenant: 'bg-lv-tenant',
		provider: 'bg-lv-provider',
		server: 'bg-lv-server',
		vendor: 'bg-lv-vendor'
	}[l];
}

const DAY = 24 * 60 * 60 * 1000;

/** "heute 11:30", "Mo 08:55" (this week), "Mo 21.12. 09:05" (older). */
export function when(v: string, now = Date.now()): string {
	const d = new Date(v);
	const locale = m.vb06_locale();
	const time = new Intl.DateTimeFormat(locale, { timeStyle: 'short' }).format(d);
	if (new Date(now).toDateString() === d.toDateString()) return m.sr06_today({ time });
	const wd = new Intl.DateTimeFormat(locale, { weekday: 'short' }).format(d).replace('.', '');
	if (now - d.getTime() < 6 * DAY) return `${wd} ${time}`;
	const date = new Intl.DateTimeFormat(locale, { day: '2-digit', month: '2-digit' }).format(d);
	return `${wd} ${date} ${time}`;
}

/** Short date for lists: "heute 07:10", "Mo 16:40", "04.12.". */
export function whenShort(v: string, now = Date.now()): string {
	const d = new Date(v);
	if (now - d.getTime() < 6 * DAY) return when(v, now);
	return new Intl.DateTimeFormat(m.vb06_locale(), { day: '2-digit', month: '2-digit' }).format(d);
}

/** "Tom Weber hat die Anfrage an NetHost GmbH weitergegeben" and the like. */
export function eventText(msg: SupportRequestMessage, viewer: SupportRequestLevel): string {
	const who = msg.authorName;
	const target = msg.target ?? '';
	switch (msg.event) {
		case 'forwarded':
			return msg.targetLevel === 'server'
				? m.sr06_ev_forwarded_server({ who })
				: msg.targetLevel === 'tenant'
					? m.sr06_ev_forwarded_tenant({ who, target })
					: m.sr06_ev_forwarded({ who, target });
		case 'returned':
			return msg.targetLevel === 'tenant'
				? m.sr06_ev_returned_tenant({ who, target })
				: m.sr06_ev_returned({ who, target: target || m.sr06_level_provider() });
		case 'escalated':
			return viewer === 'server' && msg.withMessages !== undefined
				? m.sr06_ev_escalated_op()
				: m.sr06_ev_escalated({ who });
		case 'closed':
			return m.sr06_ev_closed({ who });
		case 'reopened':
			return m.sr06_ev_reopened({ who });
		case 'vendor_closed':
			return m.sr06_ev_vendor_closed();
		case 'vendor_reopened':
			return m.sr06_ev_vendor_reopened();
		case 'vendor_failed':
			return m.sr06_ev_vendor_failed({ error: msg.text });
	}
	return '';
}

/** Role line under an author ("Benutzerin · Kanzlei Weber", "Admin · Kanzlei Weber"). */
export function roleLine(msg: SupportRequestMessage, r: SupportRequest): string {
	switch (msg.level) {
		case 'user':
			return m.sr06_role_user({ tenant: r.tenantName });
		case 'tenant':
			return m.sr06_role_tenant({ tenant: r.tenantName });
		case 'provider':
			return r.providerName ?? m.sr06_level_provider();
		case 'server':
			return m.sr06_role_server();
		case 'vendor':
			return m.sr06_role_vendor();
	}
}

/** Remembers the page the person came from, for "Was ich gerade sehe" (no query strings). */
const LAST_PAGE = 'c10.support.lastPage';
export function rememberPage(path: string, title: string) {
	if (path.startsWith('/help') || path.startsWith('/handbook')) return;
	try {
		sessionStorage.setItem(LAST_PAGE, JSON.stringify({ path, title }));
	} catch {
		// storage off
	}
}
export function lastPage(): { path: string; title: string } | undefined {
	try {
		const v = sessionStorage.getItem(LAST_PAGE);
		return v ? (JSON.parse(v) as { path: string; title: string }) : undefined;
	} catch {
		return undefined;
	}
}

/** Remote support durations the vendor may suggest, in minutes, as labels. */
export function durationShort(min: number): string {
	if (min >= 10080) return m.sr06_dur_7d();
	if (min >= 1440) return m.sr06_dur_24h();
	return m.sr06_dur_1h();
}

/** "Provider jährlich" for a plan slug (con10er-provider-yearly). */
export function planName(plan: string | undefined, edition: string): string {
	const p = plan ?? '';
	const ed = p.includes('unlimited')
		? m.sr06_ed_unlimited()
		: ((
				{
					pro: m.sr06_ed_pro(),
					provider: m.sr06_ed_provider(),
					operator: m.sr06_ed_operator()
				} as Record<string, string>
			)[edition] ?? edition);
	const iv = p.includes('monthly')
		? m.sr06_iv_month()
		: p.includes('yearly')
			? m.sr06_iv_year()
			: p.includes('lifetime')
				? m.sr06_iv_lifetime()
				: '';
	return iv ? `${ed} ${iv}` : ed;
}

/** "Stack dms", "Backup-Job kw-dms-täglich" for what a request concerns. */
export function refText(r: S['SupportRequestRef']): string {
	return {
		stack: m.sr06_ref_stack,
		container: m.sr06_ref_container,
		backup_job: m.sr06_ref_backup_job,
		host: m.sr06_ref_host,
		domain: m.sr06_ref_domain,
		other: m.sr06_ref_other
	}[r.type]({ name: r.name });
}
