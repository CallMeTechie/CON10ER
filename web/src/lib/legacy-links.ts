/**
 * Old addresses of pages that moved, so bookmarks, e-mails and notifications that still point
 * to them keep working.
 *
 * 0.4.3: Mein Konto, Benutzer and the four-eyes rules left the server settings.
 * 0.6.0: everything that is configured rather than operated moved into Einstellungen, grouped
 * by level (Persönlich, Mandant, Server); Jobs became a tab of Zeitpläne.
 *
 * Pure functions without SvelteKit imports, so scripts/test-legacy-links.ts can run them.
 */

const S = '/settings';

/** Query string without `drop`, with a leading "?" (or "" when empty). */
function query(url: URL, ...drop: string[]): string {
	const q = new URLSearchParams(url.search);
	for (const d of drop) q.delete(d);
	const s = q.toString();
	return s ? `?${s}` : '';
}

/** Rest of a path after `prefix` ("/tresor/abc" → "/abc"). */
function rest(pathname: string, prefix: string): string {
	return pathname.slice(prefix.length);
}

/** Where a personal anchor of the old Mein Konto page lives now. */
function accountTarget(hash: string): string {
	if (hash === '#password') return `${S}/security#password`;
	if (hash === '#sessions') return `${S}/sessions`;
	if (hash === '#sec-tokens') return `${S}/tokens`;
	return `${S}/profile${hash}`;
}

/** Server tabs of the old Einstellungen page (0.4.3–0.5.x). */
const SERVER_TABS = new Set([
	'login',
	'mail',
	'tls',
	'registries',
	'updates',
	'license',
	'network'
]);

/**
 * Returns the new address (path, query and hash) of an old one, or undefined if the address
 * did not move. `platform` is whether the user is a platform administrator ("Betreiber"): the
 * old audit log leads them to the server audit log, everyone else to the tenant's.
 */
export function legacyTarget(url: URL, platform = false): string | undefined {
	const p = url.pathname.length > 1 ? url.pathname.replace(/\/$/, '') : url.pathname;

	if (p === S) {
		const tab = url.searchParams.get('tab');
		if (!tab) return undefined;
		if (tab === 'account') return accountTarget(url.hash);
		if (tab === 'users') {
			const user = url.searchParams.get('user');
			return `${S}/tenant/users?tab=users` + (user ? `&user=${encodeURIComponent(user)}` : '');
		}
		if (tab === 'approvals') return `${S}/tenant/approvals`;
		if (tab === 'assistant') {
			const sub = url.searchParams.get('sub');
			if (sub === 'rules') return `${S}/tenant/maintenance`;
			if (sub === 'levels' || sub === 'tools' || sub === 'kill')
				return `${S}/tenant/assistant?sub=${sub}`;
			return `${S}/server/ai`;
		}
		if (SERVER_TABS.has(tab)) return `${S}/server/${tab}${query(url, 'tab')}${url.hash}`;
		return undefined;
	}
	if (p === `${S}/notifications`) return `${S}/tenant/notifications`;
	if (p === '/account') return accountTarget(url.hash);
	if (p === '/account/security')
		return url.hash === '#sec-tokens' ? `${S}/tokens` : `${S}/security${url.hash}`;
	if (p === '/access') return `${S}/tenant/users${query(url)}`;
	if (p === '/notifications') return `${S}/tenant/notifications${query(url)}${url.hash}`;
	if (p === '/tresor' || p.startsWith('/tresor/'))
		return `${S}/tenant/tresor${rest(p, '/tresor')}${query(url)}${url.hash}`;
	if (p === '/git-credentials') return `${S}/tenant/tresor?art=git`;
	if (p === '/tenants' || p.startsWith('/tenants/'))
		return `${S}/server/tenants${rest(p, '/tenants')}${query(url)}`;
	if (p === '/audit') return `${S}/${platform ? 'server' : 'tenant'}/audit${query(url)}`;
	if (p === '/approvals' && url.searchParams.get('view') === 'rules')
		return `${S}/tenant/approvals`;
	if (p === '/jobs') {
		const q = query(url, 'tab');
		return `/schedules?tab=jobs${q ? '&' + q.slice(1) : ''}`;
	}
	return undefined;
}
