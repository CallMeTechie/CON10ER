// A shallow navigation (`goto(…, { shallow: true })`) changes the address bar but not
// `page.url`. A component that picks its section with `$derived(page.url…)` must navigate
// for real, or its tabs do nothing (KI-Assistent settings, 0.13.2).
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';

const src = path.join(path.dirname(new URL(import.meta.url).pathname), '../src');

/** The arguments of every `$derived(…)` and `$derived.by(…)` in the code. */
function derived(code: string): string[] {
	return [...code.matchAll(/\$derived(?:\.by)?(?:<[^(]*>)?\(/g)].map((m) => {
		const from = m.index + m[0].length;
		let depth = 1;
		let i = from;
		for (; i < code.length && depth > 0; i++)
			if (code[i] === '(') depth++;
			else if (code[i] === ')') depth--;
		return code.slice(from, i - 1);
	});
}
const broken = (code: string) =>
	/shallow:\s*true/.test(code) && derived(code).some((d) => d.includes('page.url.searchParams'));

assert.ok(
	broken(`const sub = $derived.by((): Sub => { return page.url.searchParams.get('sub'); });
	goto(url, { replace: true, shallow: true });`)
);
assert.ok(
	!broken(`let tab = $state(page.url.searchParams.get('tab')); goto(url, { shallow: true });`)
);

const files = fs
	.readdirSync(src, { recursive: true, encoding: 'utf8' })
	.filter((f) => f.endsWith('.svelte') && !f.includes('paraglide'));
assert.ok(files.length > 100, 'the sources are there');
assert.deepEqual(
	files.filter((f) => broken(fs.readFileSync(path.join(src, f), 'utf8'))),
	[],
	'these follow page.url but navigate shallowly'
);
console.log('shallow urls: ok');
