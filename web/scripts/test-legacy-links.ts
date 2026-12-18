// Tests for src/lib/legacy-links.ts (run with node; types are stripped).
import assert from 'node:assert/strict';
import { legacyTarget } from '../src/lib/legacy-links.ts';

const t = (path: string, platform = false) =>
	legacyTarget(new URL(path, 'https://c10.example'), platform);

// 0.4.3 addresses of the old settings tabs now lead into Einstellungen (0.6.0).
assert.equal(t('/settings?tab=account'), '/settings/profile');
assert.equal(t('/settings?tab=account#sessions'), '/settings/sessions');
assert.equal(t('/settings?tab=account#password'), '/settings/security#password');
assert.equal(t('/settings?tab=users'), '/settings/tenant/users?tab=users');
assert.equal(t('/settings?tab=users&user=u-1'), '/settings/tenant/users?tab=users&user=u-1');
assert.equal(t('/settings?tab=users&user=a%20b'), '/settings/tenant/users?tab=users&user=a%20b');
assert.equal(t('/settings?tab=approvals'), '/settings/tenant/approvals');
// Server tabs keep their other parameters (the shop returns with ?license=return).
assert.equal(t('/settings?tab=license'), '/settings/server/license');
assert.equal(t('/settings?tab=license&license=return'), '/settings/server/license?license=return');
assert.equal(t('/settings?tab=updates'), '/settings/server/updates');
assert.equal(t('/settings?tab=login'), '/settings/server/login');
assert.equal(t('/settings?tab=mail'), '/settings/server/mail');
assert.equal(t('/settings?tab=tls'), '/settings/server/tls');
assert.equal(t('/settings?tab=registries'), '/settings/server/registries');
assert.equal(t('/settings?tab=network'), '/settings/server/network');
// The assistant: connection is server-wide, levels, tools and the emergency stop per tenant.
assert.equal(t('/settings?tab=assistant'), '/settings/server/ai');
assert.equal(t('/settings?tab=assistant&sub=connection'), '/settings/server/ai');
assert.equal(t('/settings?tab=assistant&sub=rules'), '/settings/tenant/maintenance');
assert.equal(t('/settings?tab=assistant&sub=tools'), '/settings/tenant/assistant?sub=tools');
assert.equal(t('/settings?tab=assistant&sub=kill'), '/settings/tenant/assistant?sub=kill');
assert.equal(t('/settings'), undefined);
assert.equal(t('/settings?tab=unknown'), undefined);
assert.equal(t('/settings/notifications'), '/settings/tenant/notifications');

// Personal pages (user menu, security e-mails).
assert.equal(t('/account'), '/settings/profile');
assert.equal(t('/account#sessions'), '/settings/sessions');
assert.equal(t('/account#password'), '/settings/security#password');
assert.equal(t('/account#acc-email'), '/settings/profile#acc-email');
assert.equal(t('/account/security'), '/settings/security');
assert.equal(t('/account/security#sec-tokens'), '/settings/tokens');

// Tenant pages.
assert.equal(t('/access'), '/settings/tenant/users');
assert.equal(t('/access?tab=roles'), '/settings/tenant/users?tab=roles');
assert.equal(t('/access?tab=users&user=u-1'), '/settings/tenant/users?tab=users&user=u-1');
assert.equal(t('/notifications'), '/settings/tenant/notifications');
assert.equal(t('/tresor'), '/settings/tenant/tresor');
assert.equal(t('/tresor?art=git'), '/settings/tenant/tresor?art=git');
assert.equal(t('/tresor/neu'), '/settings/tenant/tresor/neu');
assert.equal(t('/tresor/e-1'), '/settings/tenant/tresor/e-1');
assert.equal(t('/tresor/e-1?erneuern=1'), '/settings/tenant/tresor/e-1?erneuern=1');
assert.equal(t('/tresor/e-1/bearbeiten'), '/settings/tenant/tresor/e-1/bearbeiten');
assert.equal(t('/git-credentials'), '/settings/tenant/tresor?art=git');
assert.equal(t('/approvals?view=rules'), '/settings/tenant/approvals');
assert.equal(t('/approvals'), undefined);
assert.equal(t('/approvals?view=mine'), undefined);
assert.equal(t('/approvals/a-1'), undefined);

// Audit log: the tenant's for everyone, the server's for platform administrators.
assert.equal(t('/audit'), '/settings/tenant/audit');
assert.equal(t('/audit?action=vault.'), '/settings/tenant/audit?action=vault.');
assert.equal(t('/audit', true), '/settings/server/audit');
assert.equal(t('/audit?tab=sessions', true), '/settings/server/audit?tab=sessions');

// Server pages.
assert.equal(t('/tenants'), '/settings/server/tenants');
assert.equal(t('/tenants/t-1'), '/settings/server/tenants/t-1');

// Jobs became a tab of Zeitpläne; a job's own page stays.
assert.equal(t('/jobs'), '/schedules?tab=jobs');
assert.equal(t('/jobs?status=failed'), '/schedules?tab=jobs&status=failed');
assert.equal(t('/jobs?schedule=s-1'), '/schedules?tab=jobs&schedule=s-1');
assert.equal(t('/jobs/j-1'), undefined);

// Pages that did not move.
assert.equal(t('/containers'), undefined);
assert.equal(t('/settings/profile'), undefined);
assert.equal(t('/handbook'), undefined);

console.log('legacy-links: ok');
