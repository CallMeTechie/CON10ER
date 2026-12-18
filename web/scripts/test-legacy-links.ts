// Tests for src/lib/legacy-links.ts (run with node; types are stripped).
import assert from 'node:assert/strict';
import { movedSettingsTarget } from '../src/lib/legacy-links.ts';

const t = (path: string) => movedSettingsTarget(new URL(path, 'https://c10.example'));

// Mein Konto moved to /account; the anchors of the user menu and the e-mails stay.
assert.equal(t('/settings?tab=account'), '/account');
assert.equal(t('/settings?tab=account#sessions'), '/account#sessions');
assert.equal(t('/settings?tab=account#password'), '/account#password');
// Benutzer moved to Zugriff, with the profile of one user.
assert.equal(t('/settings?tab=users'), '/access?tab=users');
assert.equal(t('/settings?tab=users&user=u-1'), '/access?tab=users&user=u-1');
assert.equal(t('/settings?tab=users&user=a%20b'), '/access?tab=users&user=a%20b');
// Four-eyes rules moved next to the approvals.
assert.equal(t('/settings?tab=approvals'), '/approvals?view=rules');
// Server tabs and other pages stay where they are.
assert.equal(t('/settings'), undefined);
assert.equal(t('/settings?tab=license'), undefined);
assert.equal(t('/settings?tab=assistant&sub=rules'), undefined);
assert.equal(t('/access?tab=users'), undefined);

console.log('legacy-links: ok');
