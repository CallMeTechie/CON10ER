import { error } from '@sveltejs/kit';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (!session.can('vault:manage')) error(403, m.v050_forbidden_manage());
};
