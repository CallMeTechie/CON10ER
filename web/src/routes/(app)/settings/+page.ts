import { redirect } from '@sveltejs/kit';
import { movedSettingsTarget } from '#lib/legacy-links.ts';
import { canOpenSettings } from '#lib/nav.ts';
import type { PageLoad } from './$types';

// Einstellungen holds only server settings since 0.4.3: old tabs (Mein Konto, Benutzer,
// Freigaben) moved to their own pages, and users without a settings permission land on
// their account.
export const load: PageLoad = async ({ parent, url }) => {
	await parent();
	const moved = movedSettingsTarget(url);
	if (moved) redirect(307, moved);
	if (!canOpenSettings()) redirect(307, '/account');
};
