import { error, redirect } from '@sveltejs/kit';
import { meCloud } from '#lib/cloud.svelte.ts';
import { canRemote } from '#lib/help-support.ts';
import { m } from '#lib/i18n.ts';
import type { PageLoad } from './$types';

// Fernsupport grant operators and, when the operator allows it, tenant administrators for their
// own tenant; the server checks again and answers 403 otherwise.
export const load: PageLoad = async ({ parent }) => {
	await parent();
	// A customer of CON10ER Cloud finds the way to the support on the help page.
	if (!canRemote() && meCloud()) redirect(307, '/help');
	if (!canRemote()) error(403, m.ia06_forbidden());
};
