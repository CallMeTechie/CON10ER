import { error, redirect } from '@sveltejs/kit';
import { api, call, errorMessage } from '#lib/api/client.ts';
import { meCloud } from '#lib/cloud.svelte.ts';
import { ownHosts } from '#lib/cloudenv.ts';
import { cloudDetour, cloudDetourNeedsHosts } from '#lib/cloudpages.ts';
import { m } from '#lib/i18n.ts';
import { isPersonalPath, loginUrl, session } from '#lib/session.svelte.ts';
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
	// A role demands a second factor: only the account pages work until it is set up.
	if (session.mfaSetupRequired && !isPersonalPath(url.pathname)) {
		redirect(307, '/settings/security');
	}
	if (meCloud()) {
		const path = url.pathname;
		const own = cloudDetourNeedsHosts(path)
			? ownHosts(await call(api.GET('/environments', { fetch })).catch(() => []))
			: [];
		const to = cloudDetour(path, own);
		if (to) redirect(307, to);
	}
};
