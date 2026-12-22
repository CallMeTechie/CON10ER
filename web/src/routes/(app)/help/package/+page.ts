import { error, redirect } from '@sveltejs/kit';
import { meCloud } from '#lib/cloud.svelte.ts';
import { canBundle } from '#lib/help-support.ts';
import { m } from '#lib/i18n.ts';
import type { PageLoad } from './$types';

// Support bundles and remote support are for the operator (the server checks again).
export const load: PageLoad = async ({ parent }) => {
	await parent();
	// A customer of CON10ER Cloud finds the way to the support on the help page.
	if (!canBundle() && meCloud()) redirect(307, '/help');
	if (!canBundle()) error(403, m.ia06_forbidden());
};
