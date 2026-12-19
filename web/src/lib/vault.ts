/**
 * Tresor (0.5.0): credentials of a tenant with write-only values. Helpers for the vault
 * pages and the stack secrets: kinds, AI levels, status texts and target suggestions.
 */
import type { components } from '#lib/api/schema.d.ts';
import { getLocale, m } from '#lib/i18n.ts';

type S = components['schemas'];
export type VaultEntry = S['VaultEntry'];
export type VaultEntryInput = S['VaultEntryInput'];
export type VaultOverview = S['VaultOverview'];
export type VaultKind = S['VaultKind'];
export type VaultAIAccess = S['VaultAIAccess'];
export type VaultStatus = S['VaultStatus'];
export type VaultUsageLine = S['VaultUsageLine'];
export type VaultReferences = S['VaultReferences'];
export type VaultSecretRef = S['VaultSecretRef'];

export const VAULT_KINDS: VaultKind[] = ['token', 'userpass', 'ssh', 'registry', 'git', 'secret'];
/** Kinds the remote support may create and change (0.8.0; Git and registry stay with the customer). */
export const VENDOR_VAULT_KINDS: VaultKind[] = ['token', 'userpass', 'secret'];

/** Display name of a kind ("Token / API-Key"). */
export function kindLabel(k: VaultKind): string {
	return {
		token: m.v050_kind_token,
		userpass: m.v050_kind_userpass,
		ssh: m.v050_kind_ssh,
		registry: m.v050_kind_registry,
		git: m.v050_kind_git,
		secret: m.v050_kind_secret
	}[k]();
}

/** Short name of a kind for the filter ("Passwort"). */
export function kindFilterLabel(k: VaultKind): string {
	return {
		token: m.v050_filter_token,
		userpass: m.v050_filter_userpass,
		ssh: m.v050_filter_ssh,
		registry: m.v050_filter_registry,
		git: m.v050_filter_git,
		secret: m.v050_filter_secret
	}[k]();
}

/** Label of the AI level badge. */
export function aiLabel(a: VaultAIAccess): string {
	return { off: m.v050_ai_off, read: m.v050_ai_read, write: m.v050_ai_write }[a]();
}

/** Whether entries of this kind (and Git mode) have a user name part. */
export function hasUsername(e: Pick<VaultEntry, 'kind' | 'authMode'>): boolean {
	return (
		e.kind === 'userpass' || e.kind === 'registry' || (e.kind === 'git' && e.authMode !== 'ssh')
	);
}

/** Whether the value is an SSH private key. */
export function isSshKind(kind: VaultKind, authMode?: string): boolean {
	return kind === 'ssh' || (kind === 'git' && authMode === 'ssh');
}

function dateFmt(value: string): string {
	return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric'
	}).format(new Date(value));
}

/** Date of an expiry, e.g. 15.03.2027. */
export function formatDay(value: string | undefined | null): string {
	return value ? dateFmt(value) : '–';
}

/** "läuft in 12 Tagen ab" / "läuft heute ab" / "abgelaufen". */
export function expiryBadge(status: VaultStatus, daysLeft: number | undefined): string {
	if (status === 'expired') return m.v050_status_expired();
	const d = daysLeft ?? 0;
	if (d <= 0) return m.v050_status_today();
	if (d === 1) return m.v050_status_tomorrow();
	return m.v050_status_in_days({ days: d });
}

/** Names of the stacks that use an entry (secrets and Git sources). */
export function usedStacks(e: VaultEntry): string[] {
	return [...new Set([...e.usedBy.stacks, ...e.usedBy.gitSources])];
}

/** "Verwendet von" in two lines; undefined first line = not used. */
export function usedByLines(e: VaultEntry): { first?: string; second?: string } {
	const stacks = usedStacks(e);
	const extra: string[] = [];
	if (e.usedBy.catalogs > 0) extra.push(m.v050_used_catalogs({ count: e.usedBy.catalogs }));
	if (e.usedBy.imagePulls) extra.push(m.v050_used_pulls());
	let first: string | undefined;
	let second: string | undefined;
	if (stacks.length === 1) first = stacks[0];
	else if (stacks.length === 2) {
		first = stacks[0];
		second = '+ ' + stacks[1];
	} else if (stacks.length > 2) first = m.v050_used_stacks({ count: stacks.length });
	if (!first) first = extra.shift();
	if (!second && extra.length) second = '+ ' + extra.join(', ');
	return { first, second };
}

/** Suggested allowed targets for a kind ("Vorschlag für GitHub übernehmen"). */
export function targetSuggestion(
	kind: VaultKind,
	host: string,
	name: string
): { label: string; targets: string[] } | undefined {
	const n = name.toLowerCase();
	if (kind === 'registry' && host.trim()) {
		const h = host.trim().split('/')[0]!.toLowerCase();
		const t = h === 'docker.io' ? ['registry-1.docker.io', 'auth.docker.io'] : [h];
		return { label: m.v050_suggest_for({ name: h }), targets: t };
	}
	if (n.includes('gitlab'))
		return { label: m.v050_suggest_for({ name: 'GitLab' }), targets: ['gitlab.com'] };
	if (kind === 'git' || n.includes('github'))
		return {
			label: m.v050_suggest_for({ name: 'GitHub' }),
			targets: ['github.com', 'api.github.com']
		};
	if (n.includes('stripe'))
		return { label: m.v050_suggest_for({ name: 'Stripe' }), targets: ['api.stripe.com'] };
	if (n.includes('cloudflare'))
		return { label: m.v050_suggest_for({ name: 'Cloudflare' }), targets: ['api.cloudflare.com'] };
	return undefined;
}

/** Hint that a new value matches the format of a known provider. */
export function formatHint(value: string): string | undefined {
	const known: [RegExp, string, string][] = [
		[/^sk_live_/, 'Stripe', 'sk_live_…'],
		[/^sk_test_/, 'Stripe', 'sk_test_…'],
		[/^gh[pousr]_[A-Za-z0-9]{20,}/, 'GitHub', 'ghp_…'],
		[/^github_pat_/, 'GitHub', 'github_pat_…'],
		[/^glpat-/, 'GitLab', 'glpat-…'],
		[/^xox[bp]-/, 'Slack', 'xoxb-…'],
		[/^-----BEGIN [A-Z ]*PRIVATE KEY-----/, 'SSH', 'BEGIN … PRIVATE KEY']
	];
	for (const [re, name, pattern] of known)
		if (re.test(value)) return m.v050_format_ok({ name, pattern });
	return undefined;
}

const DISMISS_KEY = 'con10er.vault.news.dismissed';

/** The "Neu: …" info box stays until dismissed (per browser). */
export function newsDismissed(): boolean {
	try {
		return localStorage.getItem(DISMISS_KEY) === '1';
	} catch {
		return false;
	}
}

export function dismissNews(): void {
	try {
		localStorage.setItem(DISMISS_KEY, '1');
	} catch {
		// Private mode: the box comes back next time.
	}
}

/** Days between now and a date, as the server counts them. */
export function daysAgo(value: string): number {
	return Math.floor((Date.now() - new Date(value).getTime()) / 86400000);
}
