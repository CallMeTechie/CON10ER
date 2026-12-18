import { redirect } from '@sveltejs/kit';
import { legacyTarget } from '#lib/legacy-links.ts';
import { firstSettingsPage } from '#lib/settings-nav.ts';
import { isPlatformAdmin } from '#lib/tenants.ts';
import type { PageLoad } from './$types';

// Einstellungen (0.6.0) has one page per entry of the sub-navigation: old tabs
// (?tab=license …) lead to their page, the bare address to the first page the user may open.
export const load: PageLoad = async ({ parent, url }) => {
	await parent();
	redirect(307, legacyTarget(url, isPlatformAdmin()) ?? firstSettingsPage());
};
