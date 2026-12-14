import { error, redirect } from '@sveltejs/kit';
import { canAnywhere } from '#lib/git.ts';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (canAnywhere('proxy:read')) return;
	// Only the DNS zones (M28): straight to their tab.
	if (session.can('dns:read')) redirect(307, '/domains/dns');
	error(403, m.px_forbidden());
};
