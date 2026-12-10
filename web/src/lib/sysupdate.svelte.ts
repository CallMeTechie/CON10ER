/** Self-update (M19) and HTTPS in the server (M18): types and the shared "update available" state. */
import { api, call } from '#lib/api/client.ts';
import type { components } from './api/schema';
import { getLocale, m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';

type Schemas = components['schemas'];
export type UpdateStatus = Schemas['UpdateStatus'];
export type UpdateAgent = Schemas['UpdateAgent'];
export type UpdateRun = Schemas['UpdateRun'];
export type UpdateHistoryEntry = Schemas['UpdateHistoryEntry'];
export type ServerTls = Schemas['ServerTls'];
export type ServerTlsInput = Schemas['ServerTlsInput'];
export type ServerTlsCertificate = Schemas['ServerTlsCertificate'];

const DISMISS_KEY = 'con10er.update.dismissed';

/** Whether a newer, verified server version exists (sidebar dot, Updates tab). */
class UpdateHint {
	status = $state<UpdateStatus | undefined>();
	dismissed = $state(
		typeof localStorage === 'undefined' ? '' : (localStorage.getItem(DISMISS_KEY) ?? '')
	);

	get available(): boolean {
		const s = this.status;
		return !!s?.updateAvailable && !!s.latest && s.latest.version !== this.dismissed;
	}

	/** Hide the hint until a newer version than this one appears ("Später"). */
	dismiss(version: string) {
		this.dismissed = version;
		try {
			localStorage.setItem(DISMISS_KEY, version);
		} catch {
			// private mode: only for this page
		}
	}

	async refresh() {
		if (!session.can('system:update')) return;
		try {
			this.status = await call(api.GET('/system/updates'));
		} catch {
			// keep the last state; the Updates tab shows errors
		}
	}
}

export const updateHint = new UpdateHint();

function tag(): string {
	return getLocale() === 'en' ? 'en-GB' : 'de-DE';
}

/** Date as 08.12.2026 (de) or 08/12/2026 (en). */
export function formatDay(value: string | undefined | null): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	return new Intl.DateTimeFormat(tag(), {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric'
	}).format(d);
}

/** Date and time without seconds: 18.11.2026, 03:12. */
export function formatDayTime(value: string | undefined | null): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	return new Intl.DateTimeFormat(tag(), {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric',
		hour: '2-digit',
		minute: '2-digit'
	}).format(d);
}

/** "heute 04:00" or a date with time. */
export function formatWhen(value: string | undefined | null): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	if (d.toDateString() === new Date().toDateString()) {
		const time = new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' }).format(d);
		return m.upd_today({ time });
	}
	return formatDayTime(value);
}

/** Whole days from now until value (negative when past). */
export function daysUntil(value: string): number {
	return Math.floor((new Date(value).getTime() - Date.now()) / 86_400_000);
}

/** "callmetechie/con10er · release.yml" from the full signing identity. */
export function shortIdentity(identity: string): string {
	const r = /^https:\/\/github\.com\/([^/]+\/[^/]+)\/\.github\/workflows\/([^@]+)@/.exec(identity);
	return r?.[1] && r[2] ? `${r[1].toLowerCase()} · ${r[2]}` : identity;
}
