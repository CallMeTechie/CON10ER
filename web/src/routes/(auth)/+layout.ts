import { error, redirect } from '@sveltejs/kit';
import { errorMessage } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';
import { safeNext, session } from '#lib/session.svelte.ts';
import type { LayoutLoad } from './$types';

// Sign-in and first setup: send the user where they belong if they are already done.
export const load: LayoutLoad = async ({ url, fetch }) => {
	try {
		await session.refresh(fetch);
	} catch (err) {
		error(503, `${m.error_server_unreachable()} (${errorMessage(err)})`);
	}
	const onSetup = url.pathname.startsWith('/setup');
	if (session.status?.setupRequired && !onSetup) redirect(307, '/setup');
	if (!session.status?.setupRequired && onSetup) redirect(307, '/login');
	if (session.me) redirect(307, safeNext(url.searchParams.get('next')));
};
