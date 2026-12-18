/**
 * Old addresses of pages that moved in 0.4.3, so bookmarks, e-mails and notifications that
 * still point to them keep working.
 *
 * - `/settings?tab=account` (#password, #sessions) → `/account` (same anchor)
 * - `/settings?tab=users[&user=…]` → `/access?tab=users[&user=…]`
 * - `/settings?tab=approvals` → `/approvals?view=rules` (four-eyes rules of the tenant)
 *
 * Returns the new address (path, query and hash) or undefined if the address did not move.
 */
export function movedSettingsTarget(url: URL): string | undefined {
	if (url.pathname !== '/settings') return undefined;
	const tab = url.searchParams.get('tab');
	if (tab === 'account') return '/account' + url.hash;
	if (tab === 'users') {
		const user = url.searchParams.get('user');
		return '/access?tab=users' + (user ? `&user=${encodeURIComponent(user)}` : '');
	}
	if (tab === 'approvals') return '/approvals?view=rules';
	return undefined;
}
