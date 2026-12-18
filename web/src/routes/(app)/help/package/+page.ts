import { error } from '@sveltejs/kit';
import { canBundle } from '#lib/help-support.ts';
import { m } from '#lib/i18n.ts';
import type { PageLoad } from './$types';

// Support bundles and remote support are for the operator (the server checks again).
export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (!canBundle()) error(403, m.ia06_forbidden());
};
