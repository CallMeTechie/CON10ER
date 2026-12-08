import { error } from '@sveltejs/kit';
import { canAnywhere } from '#lib/git.ts';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (!session.can('git:read') && !canAnywhere('git:manage')) error(403, m.git_creds_forbidden());
};
