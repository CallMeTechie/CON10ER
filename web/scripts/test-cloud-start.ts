// Tests for src/lib/cloudstart.svelte.ts (run with node; types are stripped), compiled and run
// on the client runtime like scripts/test-dialog-open.ts.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { compileModule } from 'svelte/compiler';

const here = path.dirname(new URL(import.meta.url).pathname);
const file = path.join(here, '../src/lib/cloudstart.svelte.ts');
const js = compileModule(stripTypeScriptTypes(fs.readFileSync(file, 'utf8')), {
	filename: 'cloudstart.svelte.js',
	generate: 'client'
}).js.code;
const svelteDir = path.join(here, '../node_modules/svelte/src');
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'c10-cloud-start-'));
const out = path.join(tmp, 'cloudstart.mjs');
fs.writeFileSync(
	out,
	js.replaceAll(
		"'svelte/internal/client'",
		`'${pathToFileURL(path.join(svelteDir, 'internal/client/index.js'))}'`
	)
);
const { startPage } = await import(pathToFileURL(out).href);
const $ = await import(pathToFileURL(path.join(svelteDir, 'internal/client/index.js')).href);
const { flushSync } = await import(pathToFileURL(path.join(svelteDir, 'index-client.js')).href);
fs.rmSync(tmp, { recursive: true });

const tenant = $.state('');
const stacks = $.state(0);
let shown: () => boolean = () => false;
const stop = $.effect_root(() => {
	shown = startPage(
		() => $.get(tenant),
		() => $.get(stacks) === 0
	);
});
flushSync();
assert.equal(shown(), false, 'nothing before the workspace is known');

$.set(tenant, 'a');
flushSync();
assert.equal(shown(), true, 'a workspace without a stack');

// The first app is created; the usage refreshes while its passwords are on the screen.
$.set(stacks, 1);
flushSync();
assert.equal(shown(), true, 'the page stays when the first stack counts');

$.set(tenant, '');
flushSync();
assert.equal(shown(), false, 'nothing may be started any more');

$.set(tenant, 'b');
flushSync();
assert.equal(shown(), false, 'another workspace with stacks shows its dashboard');
stop();

console.log('cloud-start: ok');
