import { error, redirect } from '@sveltejs/kit';
import { errorMessage } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';
import { safeNext, serverPath, session } from '#lib/session.svelte.ts';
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
	// Links from e-mails work whether or not someone is signed in.
	const fromMail = ['/confirm-email', '/reset-password', '/forgot-password'].some((p) =>
		url.pathname.startsWith(p)
	);
	if (session.me && !fromMail) {
		const next = safeNext(url.searchParams.get('next'));
		// The sign-in of CON10ER Edge is a page of the server, not of the SPA.
		if (serverPath(next) && typeof window !== 'undefined') window.location.replace(next);
		else redirect(307, next);
	}
};
