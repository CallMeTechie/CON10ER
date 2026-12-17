import { error, redirect } from '@sveltejs/kit';
import { errorMessage } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';
import { loginUrl, session } from '#lib/session.svelte.ts';
import type { LayoutLoad } from './$types';

// Consent page of OAuth clients (MCP): needs the normal sign-in of CON10ER.
// Error pages (?error=…) need none, so they work signed out, too.
export const load: LayoutLoad = async ({ url, fetch }) => {
	try {
		await session.ensure(fetch);
	} catch (err) {
		error(503, `${m.error_server_unreachable()} (${errorMessage(err)})`);
	}
	if (url.searchParams.has('error')) return;
	if (session.status?.setupRequired) redirect(307, '/setup');
	if (!session.me) redirect(307, loginUrl(url.pathname + url.search));
};
