import { error } from '@sveltejs/kit';
import { m } from '#lib/i18n.ts';
import { canSupportInbox } from '#lib/supportrequests.ts';
import type { PageLoad } from './$types';

// The Support-Eingang is for administrators; the server shows each only their levels.
export const load: PageLoad = async ({ parent }) => {
	await parent();
	if (!canSupportInbox()) error(403, m.ia06_forbidden());
};
