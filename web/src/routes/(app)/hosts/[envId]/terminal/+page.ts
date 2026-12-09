import { error } from '@sveltejs/kit';
import { api, call, errorMessage, ApiFailure } from '#lib/api/client.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ params, parent, fetch }) => {
	await parent();
	try {
		const env = await call(
			api.GET('/environments/{envId}', { params: { path: { envId: params.envId } }, fetch })
		);
		return { env };
	} catch (err) {
		error(err instanceof ApiFailure && err.status ? err.status : 500, errorMessage(err));
	}
};
