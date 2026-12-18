import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

// 0.5.0: Git credentials live in the Tresor (Einstellungen › Mandant since 0.6.0).
export const load: PageLoad = () => {
	redirect(307, '/settings/tenant/tresor?art=git');
};
