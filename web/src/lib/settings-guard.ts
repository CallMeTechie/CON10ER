import { error } from '@sveltejs/kit';
import { m } from '#lib/i18n.ts';
import { canOpenSettingsPage } from '#lib/settings-nav.ts';

/**
 * `load` of a settings page (0.6.0): only who sees the entry in the sub-navigation may open the
 * page. The server checks every request on its own; this only avoids a page full of errors.
 */
export async function settingsGuard({
	parent,
	url
}: {
	parent: () => Promise<unknown>;
	url: URL;
}): Promise<void> {
	await parent();
	if (!canOpenSettingsPage(url.pathname)) error(403, m.ia06_forbidden());
}
