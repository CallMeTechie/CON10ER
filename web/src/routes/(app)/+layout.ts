import { error, redirect } from '@sveltejs/kit';
import { errorMessage } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';
import { loginUrl, session } from '#lib/session.svelte.ts';
import type { LayoutLoad } from './$types';

// Every page in this group needs a signed-in user.
export const load: LayoutLoad = async ({ url, fetch }) => {
	try {
		await session.ensure(fetch);
	} catch (err) {
		error(503, `${m.error_server_unreachable()} (${errorMessage(err)})`);
	}
	if (session.status?.setupRequired) redirect(307, '/setup');
	if (!session.me) redirect(307, loginUrl(url.pathname + url.search));
};
