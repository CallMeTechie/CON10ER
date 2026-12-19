import { redirect } from '@sveltejs/kit';
import { SETTINGS } from '#lib/settings-nav.ts';

// The server default of the scanner moved to Einstellungen › Server › Scanner-Module (0.9.0).
export const load = () => redirect(307, `${SETTINGS.scanModules}?tab=scanner`);
