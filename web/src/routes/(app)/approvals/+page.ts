import { legacyLoad } from '#lib/legacy-load.ts';
import type { PageLoad } from './$types';

// The four-eyes rules (?view=rules) moved to Einstellungen › Mandant › Freigaben & Vier-Augen.
export const load: PageLoad = legacyLoad;
