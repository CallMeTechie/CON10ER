import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

// Links in notifications (e.g. the test message) point here.
export const load: PageLoad = () => {
	redirect(307, '/settings/tenant/notifications');
};
