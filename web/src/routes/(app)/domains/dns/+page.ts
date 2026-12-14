import { error } from '@sveltejs/kit';
import { session } from '#lib/session.svelte.ts';
import { m } from '#lib/i18n.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (!session.can('dns:read')) error(403, m.dns_forbidden());
};
