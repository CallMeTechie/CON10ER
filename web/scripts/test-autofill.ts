// Tests for src/lib/autofill.ts (run with node; types are stripped) and the
// settings forms that use it: browsers and password managers must not take a
// secret of a setting (API key, token, SMTP password …) for the CON10ER
// login and fill in the saved user name and password (0.8.1).
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { IGNORE_MANAGERS, plainField, secretField } from '../src/lib/autofill.ts';

const s = secretField('ai-api-key');
assert.equal(s.type, 'password');
assert.equal(s.autocomplete, 'new-password', 'Chrome ignores "off" on password fields');
assert.equal(s.name, 'ai-api-key');
const p = plainField('ai-model');
assert.equal(p.autocomplete, 'off');
for (const x of [s, p]) {
	assert.equal(x['data-1p-ignore'], '');
	assert.equal(x['data-lpignore'], 'true');
	assert.equal(x['data-bwignore'], '');
	assert.ok(!/user|login|email|pass/i.test(x.name), 'no login-like name');
}
assert.deepEqual(Object.keys(IGNORE_MANAGERS).sort(), [
	'data-1p-ignore',
	'data-bwignore',
	'data-form-type',
	'data-lpignore'
]);

const read = (f: string) =>
	readFileSync(new URL(`../src/lib/components/${f}`, import.meta.url), 'utf8');

// The AI provider form: key, model and address carry no login semantics.
const form = read('AiProviderForm.svelte');
assert.match(form, /secretField\('ai-api-key'\)/);
assert.match(form, /plainField\('ai-model'\)/);
assert.match(form, /plainField\('ai-base-url'\)/);
assert.doesNotMatch(form, /type="password"|autocomplete="(username|current-password|email)"/);
// Both the server's and the tenant's connection use it, without fields of their own.
for (const f of ['AssistantSettingsPanel.svelte', 'AssistantTenantConnection.svelte']) {
	const src = read(f);
	assert.match(src, /<AiProviderForm\b/, `${f} uses the shared form`);
	assert.doesNotMatch(src, /type="password"/, `${f} has no password field of its own`);
}

// Every secret field of the settings forms goes through secretField (no bare
// password field that Chrome or Edge would pair with the field before it).
for (const f of [
	'SystemMailPanel.svelte',
	'BackupRepositoryDialog.svelte',
	'IdentityProviderDialog.svelte',
	'KubernetesConnectForm.svelte',
	'dns/DnsAccessFields.svelte',
	'gatecontrol/ConnectForm.svelte',
	'gatecontrol/ConnectionCard.svelte'
]) {
	const src = read(f);
	assert.doesNotMatch(src, /type="password"/, `${f}: bare password field`);
	assert.match(src, /secretField\(/, `${f}: secret field without secretField`);
}
// The access of a DNS provider has one shared form.
for (const f of [
	'dns/DnsZoneCard.svelte',
	'dns/DnsWildcardWizard.svelte',
	'wildcard/WildcardProviderAccess.svelte'
]) {
	assert.match(read(f), /<DnsAccessFields\b/, `${f} uses the shared form`);
	assert.doesNotMatch(read(f), /type="password"/, `${f} has no password field of its own`);
}
for (const f of [
	'fullbackup/FullBackupKeyPanel.svelte',
	'fullbackup/FullBackupCreateDialog.svelte'
]) {
	const src = read(f);
	assert.doesNotMatch(src, /type="password"|autocomplete="current-password"/, `${f}: login field`);
	assert.match(src, /secretField\(/, `${f}: secret field without secretField`);
}
for (const f of ['NotificationChannelDialog.svelte', 'vault/VaultEntryForm.svelte']) {
	assert.match(read(f), /\{\.\.\.IGNORE_MANAGERS\}/, `${f}: ignore markers`);
}

// No secretField/plainField anywhere carries a name a browser would take for a login.
const walk = (d: URL): string[] =>
	readdirSync(d, { withFileTypes: true }).flatMap((e) =>
		e.isDirectory()
			? walk(new URL(`${e.name}/`, d))
			: e.name.endsWith('.svelte')
				? [readFileSync(new URL(e.name, d), 'utf8')]
				: []
	);
let names = 0;
for (const src of walk(new URL('../src/', import.meta.url))) {
	for (const [, n] of src.matchAll(/(?:secretField|plainField)\(['`]([^'`]+)['`]\)/g)) {
		names++;
		assert.ok(!/user|login|email|pass/i.test(n), `login-like field name: ${n}`);
	}
}
assert.ok(names >= 20, `only ${names} marked fields found`);

console.log('autofill ok');
