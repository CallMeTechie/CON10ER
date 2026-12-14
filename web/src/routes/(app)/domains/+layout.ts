import { error } from '@sveltejs/kit';
import { canAnywhere } from '#lib/git.ts';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';
import type { LayoutLoad } from './$types';

// Domains needs the proxy (M25-M27) or the DNS zones (M28); the pages check their own part.
export const load: LayoutLoad = async ({ parent }) => {
	await parent();
	if (!canAnywhere('proxy:read') && !session.can('dns:read')) error(403, m.px_forbidden());
};
