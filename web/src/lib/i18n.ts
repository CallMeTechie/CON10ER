/**
 * Internationalisation. Messages live in web/messages/{de,en}.json and are compiled by
 * Paraglide JS into typed functions (`m.some_key()`). German is the base locale.
 */
import { m } from '#lib/paraglide/messages.js';
import { getLocale, setLocale, locales, type Locale } from '#lib/paraglide/runtime.js';

export { m, getLocale, setLocale, locales, type Locale };

/** BCP 47 tag for Intl formatters. */
function tag(): string {
	return getLocale() === 'en' ? 'en-GB' : 'de-DE';
}

/** Time zone chosen in the profile; undefined follows the browser. */
let timeZone: string | undefined;

/** Applies the time zone of the profile ("" or an unknown name: the browser's). */
export function setTimeZone(tz: string | undefined | null) {
	try {
		timeZone = tz
			? new Intl.DateTimeFormat('en', { timeZone: tz }).resolvedOptions().timeZone
			: undefined;
	} catch {
		timeZone = undefined;
	}
}

export function formatDateTime(value: string | undefined | null): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime()) || d.getFullYear() < 1971) return '–';
	return new Intl.DateTimeFormat(tag(), {
		dateStyle: 'medium',
		timeStyle: 'medium',
		timeZone
	}).format(d);
}

/** A date without time, e.g. "31.03.2027". */
export function formatDate(value: string | undefined | null): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime()) || d.getFullYear() < 1971) return '–';
	return new Intl.DateTimeFormat(tag(), {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric',
		timeZone
	}).format(d);
}

export function formatRelative(value: string | undefined | null): string {
	if (!value) return '–';
	const t = new Date(value).getTime();
	if (Number.isNaN(t)) return '–';
	const diff = (t - Date.now()) / 1000;
	const rtf = new Intl.RelativeTimeFormat(tag(), { numeric: 'auto' });
	const abs = Math.abs(diff);
	if (abs < 60) return rtf.format(Math.round(diff), 'second');
	if (abs < 3600) return rtf.format(Math.round(diff / 60), 'minute');
	if (abs < 86400) return rtf.format(Math.round(diff / 3600), 'hour');
	if (abs < 86400 * 30) return rtf.format(Math.round(diff / 86400), 'day');
	if (abs < 86400 * 365) return rtf.format(Math.round(diff / (86400 * 30)), 'month');
	return rtf.format(Math.round(diff / (86400 * 365)), 'year');
}

export function formatNumber(n: number, maxFractionDigits = 0): string {
	return new Intl.NumberFormat(tag(), { maximumFractionDigits: maxFractionDigits }).format(n);
}

/** "12,80 €" (cost estimates of the assistant, 0.8.0). */
export function formatEuro(n: number): string {
	return new Intl.NumberFormat(tag(), { style: 'currency', currency: 'EUR' }).format(n);
}

/** "Dezember 2026" for an accounting month "2026-12". */
export function formatMonth(month: string): string {
	const [y, mo] = month.split('-').map(Number);
	if (!y || !mo) return month;
	return new Intl.DateTimeFormat(tag(), { month: 'long', year: 'numeric', timeZone: 'UTC' }).format(
		new Date(Date.UTC(y, mo - 1, 1))
	);
}

export function formatBytes(bytes: number | undefined | null): string {
	if (bytes == null || bytes < 0) return '–';
	const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
	let v = bytes;
	let i = 0;
	while (v >= 1024 && i < units.length - 1) {
		v /= 1024;
		i++;
	}
	return `${formatNumber(v, v < 10 && i > 0 ? 1 : 0)} ${units[i]}`;
}

/** Display name of a role: translated for built-in roles, the name for custom roles. */
export function roleLabel(role: string): string {
	switch (role) {
		case 'administrator':
			return m.role_administrator();
		case 'operator':
			return m.role_operator();
		case 'viewer':
			return m.role_viewer();
		case 'auditor':
			return m.role_auditor();
		case 'deployer':
			return m.role_deployer();
		case 'assistant':
			return m.role_assistant();
		default:
			return role;
	}
}
