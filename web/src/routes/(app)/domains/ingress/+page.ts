import { error, redirect } from '@sveltejs/kit';
import { meCloud } from '#lib/cloud.svelte.ts';
import { canAnywhere } from '#lib/git.ts';
import { m } from '#lib/i18n.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	await parent();
	// The entrance belongs to the operator of CON10ER Cloud.
	if (meCloud()) redirect(307, '/domains');
	if (!canAnywhere('proxy:read')) error(403, m.px_forbidden());
};
