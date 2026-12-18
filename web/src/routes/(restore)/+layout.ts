import { error, redirect } from '@sveltejs/kit';
import { errorMessage } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';
import type { LayoutLoad } from './$types';

// Restore of a fresh server from a server backup (0.7.0): only while no user exists.
export const load: LayoutLoad = async ({ fetch }) => {
	try {
		await session.refresh(fetch);
	} catch (err) {
		error(503, `${m.error_server_unreachable()} (${errorMessage(err)})`);
	}
	if (!session.status?.setupRequired) redirect(307, '/login');
};
