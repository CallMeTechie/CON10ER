import { error } from '@sveltejs/kit';
import { canAnywhere } from '#lib/git.ts';
import { m } from '#lib/i18n.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (!canAnywhere('network:read')) error(403, m.swarm_forbidden());
};
