import { legacyLoad } from '#lib/legacy-load.ts';

// the audit log is split into Mandant › Audit-Log and Server › Server-Audit-Log
export const load = legacyLoad;
