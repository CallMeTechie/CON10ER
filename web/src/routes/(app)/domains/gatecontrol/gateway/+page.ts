import { error } from '@sveltejs/kit';
import { canAnywhere } from '#lib/git.ts';
import { m } from '#lib/i18n.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (!canAnywhere('proxy:manage')) error(403, m.gc_wz_forbidden());
};
