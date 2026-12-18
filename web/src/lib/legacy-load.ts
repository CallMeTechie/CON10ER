import { redirect } from '@sveltejs/kit';
import { legacyTarget } from '#lib/legacy-links.ts';
import { isPlatformAdmin } from '#lib/tenants.ts';

/**
 * `load` of an old address (0.6.0): sends the browser on to where the page lives now, see
 * #lib/legacy-links.ts. The parent loads the session first (platform administrators land on
 * the server audit log).
 */
export async function legacyLoad({
	parent,
	url
}: {
	parent: () => Promise<unknown>;
	url: URL;
}): Promise<void> {
	await parent();
	const to = legacyTarget(url, isPlatformAdmin());
	if (to) redirect(307, to);
}
