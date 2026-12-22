/**
 * Wildcard certificates of CON10ER Edge (M36): *.domain and domain with DNS-01, written at
 * the provider through its API, into a zone of the built-in DNS server, a DNS server of the
 * customer (RFC 2136) or through a CNAME delegation from the provider. Types and small helpers of the page Domains › DNS › Wildcard.
 */
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';
import { providerLabel, type DnsZone } from '#lib/dns.ts';

type S = components['schemas'];
export type EdgeWildcard = S['EdgeWildcard'];
export type EdgeWildcardList = S['EdgeWildcardList'];
export type EdgeWildcardCheck = S['EdgeWildcardCheck'];
export type EdgeWildcardInput = S['EdgeWildcardInput'];
export type WildcardMethod = S['EdgeWildcardMethod'];

export const WILDCARD_HANDBOOK = 'domains/wildcard-zertifikate';

/** Normalised domain of an input ("*.Example.de." → "example.de"). */
export function normDomain(v: string): string {
	return v.trim().toLowerCase().replace(/\.$/, '').replace(/^\*\./, '');
}

/** Whether name lies in zone (or is it). */
export function inZone(name: string, zone: string): boolean {
	return name === zone || name.endsWith('.' + zone);
}

/** The zone of the built-in DNS server a domain lies in. */
export function ownZoneOf(domain: string, zones: DnsZone[]): DnsZone | undefined {
	return zones
		.filter((z) => z.mode === 'authoritative' && inZone(domain, z.name))
		.sort((a, b) => b.name.length - a.name.length)[0];
}

/** The zone at a provider a domain lies in. */
export function providerZoneOf(domain: string, zones: DnsZone[]): DnsZone | undefined {
	return zones
		.filter((z) => z.mode === 'provider' && inZone(domain, z.name))
		.sort((a, b) => b.name.length - a.name.length)[0];
}

/** Short wildcard name like the mockup: "*.apps" for apps.example.de. */
export function shortWildcard(domain: string): string {
	return '*.' + domain.split('.')[0];
}

/** Label behind a zone in the list: CON10ER-DNS or the provider. */
export function zoneWhere(z: DnsZone): string {
	return z.mode === 'authoritative' ? m.wc_where_own() : providerLabel(z.provider);
}

export type Tone = 'ok' | 'info' | 'warn' | 'error' | 'muted';

/** Short state of a wildcard for the zone list. */
export function wildcardState(
	w: EdgeWildcard | undefined,
	locale: string
): { tone: Tone; text: string } {
	if (!w) return { tone: 'muted', text: m.wc_state_none() };
	const date = w.certificate.notAfter
		? new Date(w.certificate.notAfter).toLocaleDateString(locale, {
				day: '2-digit',
				month: '2-digit',
				year: 'numeric'
			})
		: '';
	switch (w.state) {
		case 'setup':
			return { tone: 'info', text: m.wc_state_setup() };
		case 'valid':
			return { tone: 'ok', text: m.wc_state_valid({ name: shortWildcard(w.domain), date }) };
		case 'expiring':
			return { tone: 'warn', text: m.wc_state_expiring({ name: shortWildcard(w.domain), date }) };
		case 'failed':
			return { tone: 'error', text: m.wc_state_failed() };
		default:
			return { tone: 'info', text: m.wc_state_pending() };
	}
}

export const toneDot: Record<Tone, string> = {
	ok: 'bg-dot-ok',
	info: 'bg-brand-blue',
	warn: 'bg-status-warning',
	error: 'bg-status-danger',
	muted: 'bg-dot-neutral'
};
export const toneText: Record<Tone, string> = {
	ok: 'text-success-ink',
	info: 'text-brand-blue',
	warn: 'text-warning-ink',
	error: 'text-danger-ink',
	muted: 'text-ink-muted'
};
