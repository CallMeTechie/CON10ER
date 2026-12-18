/**
 * Fernsupport (0.6.0): the customer grants the vendor's support access for a limited time; the
 * server dials out to the relay and shows a one-time code. The server decides and records
 * everything; these helpers only word it.
 */
import type { components } from '#lib/api/schema.d.ts';
import { activityKey, activityParts, objectKey, outcomeKind } from '#lib/auditoutcome.ts';
import { msg } from '#lib/auditphrases.ts';
import { m } from '#lib/i18n.ts';

type S = components['schemas'];
export type RemoteSupportState = S['RemoteSupportState'];
export type RemoteSupportGrant = S['RemoteSupportGrant'];
export type RemoteSupportEvent = S['RemoteSupportEvent'];

/** Durations of a grant in minutes: 1 hour, 24 hours, 7 days. */
export const REMOTE_DURATIONS = [60, 1440, 10080] as const;

export function durationLabel(minutes: number): string {
	if (minutes === 60) return m.rs06_dur_1h();
	if (minutes === 1440) return m.rs06_dur_24h();
	return m.rs06_dur_7d();
}

export function modeLabel(mode: string): string {
	return mode === 'write' ? m.rs06_mode_write() : m.rs06_mode_read();
}

/** "Nur ansehen · Mandant Standard" or "… · Mandanten A, B". */
export function scopeLabel(g: Pick<RemoteSupportGrant, 'mode' | 'tenants'>): string {
	const names = g.tenants.map((t) => t.name);
	return (
		modeLabel(g.mode) +
		' · ' +
		(names.length === 1
			? m.rs06_scope_tenant({ name: names[0] ?? '' })
			: m.rs06_scope_tenants({ names: names.join(', ') }))
	);
}

/** Pages whose name the live log says in words; the rest use the page title. */
const PAGE_NAMES: [RegExp, () => string][] = [
	[/^\/help\/status/, () => m.ia06_help_tab_status()],
	[/^\/help\/?$/, () => m.ia06_nav_help()],
	[/^\/handbook/, () => m.hb_nav()],
	[/^\/containers\/?$/, () => m.rs06_page_containers()],
	[/^\/stacks\/?$/, () => m.rs06_page_stacks()],
	[/^\/hosts\/?$/, () => m.rs06_page_hosts()],
	[/^\/$/, () => m.rs06_page_dashboard()]
];

const MARK = '\u0000';

/** One part of a live-log line; bold parts are names. */
export interface Part {
	text: string;
	bold?: boolean;
	code?: boolean;
}

function pageName(e: RemoteSupportEvent): Part[] {
	const path = e.path ?? '';
	for (const [re, name] of PAGE_NAMES) if (re.test(path)) return [{ text: name() }];
	const title = (e.title ?? '').replace(/\s*·\s*CON10ER$/, '').trim();
	const detail = /^\/containers\/[^/]+\/[^/]+/.test(path)
		? m.rs06_page_container({ name: MARK })
		: /^\/stacks\/[^/]+/.test(path)
			? m.rs06_page_stack({ name: MARK })
			: '';
	if (title && detail) return marked(detail, { text: title, bold: true });
	return title ? [{ text: title, bold: true }] : [{ text: path, code: true }];
}

/** What a live-log entry says, e.g. "hat Status & Diagnose angesehen". */
export function eventParts(e: RemoteSupportEvent): Part[] {
	switch (e.kind) {
		case 'connect':
			return marked(m.rs06_ev_connect({ code: MARK }), { text: e.text ?? '', code: true });
		case 'disconnect':
			return [{ text: disconnectText(e.text) }];
		case 'page':
			return marked(m.rs06_ev_page({ page: MARK }), ...pageName(e));
		case 'blocked':
			return marked(m.rs06_ev_blocked({ path: MARK }), { text: e.path ?? '', code: true });
		case 'note':
			return [{ text: m.rs06_ev_note() + ' ' }, { text: '„' + (e.text ?? '') + '“', bold: true }];
		default:
			return actionParts(e);
	}
}

function marked(phrase: string, ...parts: Part[]): Part[] {
	const [before = '', after = ''] = phrase.split(MARK);
	return [{ text: before }, ...parts, { text: after }];
}

function actionParts(e: RemoteSupportEvent): Part[] {
	const action = e.action ?? '';
	const ok = outcomeKind(e.outcome) === 'ok';
	let phrase: string | undefined;
	const key = activityKey(action);
	if (key) phrase = msg(ok ? key : 'rel040_try_' + key, { name: MARK });
	else {
		const parts = activityParts(action);
		if (parts) {
			const obj = msg(objectKey(parts.object), { name: MARK });
			phrase = msg((ok ? 'v041_verb_' : 'v041_try_') + parts.verb, { obj });
		}
	}
	if (!phrase) return [{ text: m.rs06_ev_action({ action }) }];
	const [before = '', after = ''] = phrase.split(MARK);
	return phrase.includes(MARK)
		? [{ text: before }, { text: e.resource ?? '', bold: true }, { text: after }]
		: [{ text: phrase }];
}

export function disconnectText(reason?: string): string {
	switch (reason) {
		case 'revoked':
			return m.rs06_ev_end_revoked();
		case 'expired':
			return m.rs06_ev_end_expired();
		case 'disabled':
			return m.rs06_ev_end_disabled();
		case 'replaced':
			return m.rs06_ev_end_replaced();
		case 'ended':
		case 'signed_out':
			return m.rs06_ev_end_vendor();
		default:
			return m.rs06_ev_end_lost();
	}
}

/** "18 Min, von dir getrennt" for the table of earlier grants. */
export function historyDuration(g: RemoteSupportGrant, me?: string): string {
	const min = Math.max(0, Math.round(g.connectedSeconds / 60));
	const len = g.vendorName ? m.rs06_minutes({ n: min }) : m.rs06_unused();
	if (g.endReason === 'revoked')
		return m.rs06_hist_ended_by({
			len,
			who: g.endedByName && g.endedByName !== me ? g.endedByName : m.rs06_hist_you()
		});
	return len;
}
