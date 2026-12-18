// Tests for src/lib/token-templates.ts (run with node; types are stripped):
// what each template of the "new API token" dialog grants, and that a token
// never gets a right its owner does not hold.
import assert from 'node:assert/strict';
import {
	TOKEN_TEMPLATES,
	isReadPermission,
	matchPermission,
	ownerHas,
	templateMissing,
	templatePermissions,
	tokenTemplate,
	type TokenTemplateId
} from '../src/lib/token-templates.ts';

const names = [
	'environment:read',
	'container:read',
	'container:start',
	'stack:read',
	'stack:write',
	'stack:deploy',
	'stack:secrets.read',
	'git:read',
	'git:manage',
	'proxy:read',
	'proxy:manage',
	'audit:read',
	'token:manage'
];
const catalog = names.map((name) => ({
	name,
	description: `Beschreibung ${name}`,
	scope: 'environment' as const
}));
const grant = (id: TokenTemplateId, allowed?: string[], custom?: string[]) =>
	templatePermissions(tokenTemplate(id), catalog, allowed, custom);

// Every template is listed once, "all" first and "custom" last.
const ids = TOKEN_TEMPLATES.map((t) => t.id);
assert.deepEqual(ids, ['all', 'read', 'deploy', 'proxy', 'server', 'ci', 'custom']);

// Fixed templates (owner with every right).
assert.equal(grant('all'), undefined, 'all = no restriction');
assert.deepEqual(grant('deploy'), ['stack:read', 'stack:deploy']);
assert.deepEqual(grant('proxy'), ['proxy:read', 'proxy:manage']);
assert.deepEqual(grant('server'), ['stack:read', 'stack:deploy', 'proxy:read', 'proxy:manage']);
assert.deepEqual(grant('ci'), ['stack:read', 'stack:deploy', 'git:read']);

// Read only: every x:read, but not the secret values of stacks.
assert.equal(isReadPermission('stack:secrets.read'), false);
assert.deepEqual(grant('read'), [
	'environment:read',
	'container:read',
	'stack:read',
	'git:read',
	'proxy:read',
	'audit:read'
]);

// Custom: the choice in catalog order, unknown names dropped.
assert.deepEqual(grant('custom', undefined, ['proxy:read', 'stack:read', 'nope:x']), [
	'stack:read',
	'proxy:read'
]);
assert.deepEqual(grant('custom'), []);

// Owner filtering: a template never grants more than the owner holds.
const owner = ['environment:read', 'container:read', 'stack:read', 'stack:deploy', 'audit:read'];
assert.equal(ownerHas('stack:deploy', owner), true);
assert.equal(ownerHas('proxy:manage', owner), false);
assert.equal(ownerHas('proxy:manage', undefined), true, 'unknown owner rights: allow');
assert.deepEqual(grant('read', owner), [
	'environment:read',
	'container:read',
	'stack:read',
	'audit:read'
]);
assert.deepEqual(grant('custom', owner, ['stack:deploy', 'proxy:manage', 'token:manage']), [
	'stack:deploy'
]);
assert.deepEqual(grant('deploy', owner), ['stack:read', 'stack:deploy']);

// Templates needing rights the owner lacks are unavailable, naming the gap.
const missing = (id: TokenTemplateId, allowed?: string[]) =>
	templateMissing(tokenTemplate(id), catalog, allowed);
assert.deepEqual(missing('deploy', owner), []);
assert.deepEqual(missing('proxy', owner), ['proxy:read', 'proxy:manage']);
assert.deepEqual(missing('server', owner), ['proxy:read', 'proxy:manage']);
assert.deepEqual(missing('ci', owner), ['git:read']);
assert.deepEqual(missing('all', []), [], 'all, read and custom are always available');
assert.deepEqual(missing('read', []), []);
assert.deepEqual(missing('custom', []), []);
assert.deepEqual(missing('server'), []);
// A permission the server does not know (older server) also blocks the template.
assert.deepEqual(
	templateMissing(
		tokenTemplate('ci'),
		catalog.filter((p) => p.name !== 'git:read'),
		undefined
	),
	['git:read']
);

// Search over code, label and description, all words must match.
const deploy = catalog.find((p) => p.name === 'stack:deploy')!;
assert.equal(matchPermission(deploy, 'Stacks deployen', ''), true);
assert.equal(matchPermission(deploy, 'Stacks deployen', 'DEPLOY'), true);
assert.equal(matchPermission(deploy, 'Stacks deployen', 'stacks deploy'), true);
assert.equal(matchPermission(deploy, 'Stacks deployen', 'domain'), false);

console.log('token templates ok');
