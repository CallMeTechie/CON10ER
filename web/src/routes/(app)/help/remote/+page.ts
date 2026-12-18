import { error } from '@sveltejs/kit';
import { canRemote } from '#lib/help-support.ts';
import { m } from '#lib/i18n.ts';
import type { PageLoad } from './$types';

// Fernsupport grant operators and, when the operator allows it, tenant administrators for their
// own tenant; the server checks again and answers 403 otherwise.
export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (!canRemote()) error(403, m.ia06_forbidden());
};
