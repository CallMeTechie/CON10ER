import { error } from '@sveltejs/kit';
import { api, call, errorMessage, ApiFailure } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ params, parent, fetch }) => {
	await parent();
	if (!session.canEnv('file:read', params.envId)) error(403, m.files_forbidden());
	try {
		const env = await call(
			api.GET('/environments/{envId}', { params: { path: { envId: params.envId } }, fetch })
		);
		return { env, name: params.name };
	} catch (err) {
		error(err instanceof ApiFailure && err.status ? err.status : 500, errorMessage(err));
	}
};
