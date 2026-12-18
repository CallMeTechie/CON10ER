import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

// 0.5.0: Git credentials live in the Tresor.
export const load: PageLoad = () => {
	redirect(307, '/tresor?art=git');
};
