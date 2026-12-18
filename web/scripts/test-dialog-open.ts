// Tests for src/lib/dialog-open.svelte.ts (run with node; types are stripped).
// The helper is compiled with the Svelte compiler and run on the client runtime,
// so the test sees the same reactivity as the browser.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { compileModule } from 'svelte/compiler';

const here = path.dirname(new URL(import.meta.url).pathname);
const file = path.join(here, '../src/lib/dialog-open.svelte.ts');
const js = compileModule(stripTypeScriptTypes(fs.readFileSync(file, 'utf8')), {
	filename: 'dialog-open.svelte.js',
	generate: 'client'
}).js.code;
// Resolve `svelte` from web/node_modules although the module lives in a temp dir.
const svelteDir = path.join(here, '../node_modules/svelte/src');
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'c10-dialog-open-'));
const out = path.join(tmp, 'dialog-open.mjs');
fs.writeFileSync(
	out,
	js
		.replaceAll(
			"'svelte/internal/client'",
			`'${pathToFileURL(path.join(svelteDir, 'internal/client/index.js'))}'`
		)
		.replaceAll("'svelte'", `'${pathToFileURL(path.join(svelteDir, 'index-client.js'))}'`)
);
const { onOpen } = await import(pathToFileURL(out).href);
// The same runtime instances the compiled module uses.
const $ = await import(pathToFileURL(path.join(svelteDir, 'internal/client/index.js')).href);
const { flushSync } = await import(pathToFileURL(path.join(svelteDir, 'index-client.js')).href);
fs.rmSync(tmp, { recursive: true });

// A dialog on a polled page: `open` plus a prop object the page replaces every few seconds.
const open = $.state(false);
const stack = $.state({ id: 's-1', name: 'shop' });
let domain = 'typed by hand';
let inits = 0;

const stop = $.effect_root(() => {
	onOpen(
		() => $.get(open),
		() => {
			// Reads the prop, as the domain wizard reads its stack id.
			inits++;
			domain = `${$.get(stack).id}-initial`;
		}
	);
});
flushSync();
assert.equal(inits, 0, 'closed dialog does not initialise');

$.set(open, true);
flushSync();
assert.equal(inits, 1, 'opening initialises once');
domain = 'shop.example.org';

// The page polls: same stack, new object.
for (let i = 0; i < 3; i++) {
	$.set(stack, { id: 's-1', name: 'shop' });
	flushSync();
}
assert.equal(inits, 1, 'a refresh of the page data does not re-initialise');
assert.equal(domain, 'shop.example.org', 'what the user typed stays');

$.set(open, false);
flushSync();
$.set(open, true);
flushSync();
assert.equal(inits, 2, 'opening again starts fresh');
assert.equal(domain, 's-1-initial');

stop();

// A combined condition (`open && !!user`) re-runs only when its result changes.
const open2 = $.state(true);
const user = $.state<{ id: string } | undefined>({ id: 'u-1' });
let loads = 0;
const stop2 = $.effect_root(() => {
	onOpen(
		() => $.get(open2) && !!$.get(user),
		() => loads++
	);
});
flushSync();
assert.equal(loads, 1);
$.set(user, { id: 'u-1' });
flushSync();
assert.equal(loads, 1, 'a new user object from a refresh does not reload');
$.set(user, undefined);
flushSync();
$.set(user, { id: 'u-2' });
flushSync();
assert.equal(loads, 2, 'a user arriving later loads');
stop2();

console.log('dialog-open: ok');
