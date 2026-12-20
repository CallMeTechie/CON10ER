// Tests for src/lib/users.ts (run with node; types are stripped): how the user
// list names accounts and shows how each signs in (sign-in with e-mail, 0.10.0),
// and that the sign-in pages ask for the e-mail address.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { daysLeft, loginState, needsEmailFix, userLabel } from '../src/lib/users.ts';

const now = Date.parse('2026-12-20T12:00:00Z');
const day = 86_400_000;

assert.equal(userLabel({ username: 'lhoffmann', email: 'lena@example.com' }), 'lena@example.com');
assert.equal(userLabel({ username: 'jrichter', loginName: 'jrichter' }), 'jrichter');
assert.equal(userLabel({ username: 'x' }), 'x');

assert.equal(
	loginState({ email: 'a@example.com', emailVerified: true, passwordSet: true }, now),
	'confirmed'
);
assert.equal(
	loginState({ email: 'a@example.com', emailVerified: false, passwordSet: true }, now),
	'unverified'
);
assert.equal(loginState({ passwordSet: true }, now), 'missing');
assert.equal(
	loginState({ email: 'info@example.com', emailShared: true, passwordSet: true }, now),
	'shared'
);
assert.equal(
	loginState(
		{
			email: 'd@example.com',
			passwordSet: false,
			inviteExpiresAt: new Date(now + 6 * day).toISOString()
		},
		now
	),
	'invited'
);
assert.equal(loginState({ email: 'd@example.com', passwordSet: false }, now), 'invite_expired');
assert.equal(loginState({ authSource: 'external', email: 'sso@example.com' }, now), 'external');

assert.ok(needsEmailFix({ passwordSet: true }));
assert.ok(needsEmailFix({ email: 'info@example.com', emailShared: true }));
assert.ok(!needsEmailFix({ email: 'a@example.com', emailVerified: true, passwordSet: true }));
assert.ok(!needsEmailFix({ authSource: 'external' }));

assert.equal(daysLeft(new Date(now + 5.5 * day).toISOString(), now), 6);
assert.equal(daysLeft(new Date(now - day).toISOString(), now), 0);

// The sign-in form sends the address as `email`, in a text field (old usernames still work there).
const login = readFileSync(
	new URL('../src/routes/(auth)/login/+page.svelte', import.meta.url),
	'utf8'
);
assert.match(login, /body: \{ email: username\.trim\(\), password \}/);
assert.match(login, /label=\{m\.email_login_field\(\)\}/);
assert.match(login, /inputmode="email"/);
// New users are created without a username.
const dialog = readFileSync(
	new URL('../src/lib/components/UserDialog.svelte', import.meta.url),
	'utf8'
);
assert.doesNotMatch(dialog, /username:/);
assert.match(dialog, /invite: true/);

console.log('users ok');
