// Checks that messages/de.json and messages/en.json have the same keys and that every
// message uses the same {placeholders} in both languages. Exits non-zero on a gap.
import { readFileSync } from 'node:fs';

const load = (locale) =>
	JSON.parse(readFileSync(new URL(`../messages/${locale}.json`, import.meta.url), 'utf8'));
const de = load('de');
const en = load('en');
const keys = (o) => Object.keys(o).filter((k) => !k.startsWith('$'));
const params = (s) =>
	[...String(s).matchAll(/\{(\w+)\}/g)]
		.map((x) => x[1])
		.sort()
		.join(',');

const problems = [];
for (const k of keys(de)) if (!(k in en)) problems.push(`missing in en.json: ${k}`);
for (const k of keys(en)) if (!(k in de)) problems.push(`missing in de.json: ${k}`);
for (const k of keys(de)) {
	if (k in en && params(de[k]) !== params(en[k])) {
		problems.push(`placeholders differ for ${k}: de {${params(de[k])}} en {${params(en[k])}}`);
	}
	if (k in en && (!String(de[k]).trim() || !String(en[k]).trim())) {
		problems.push(`empty message: ${k}`);
	}
}

if (problems.length) {
	console.error(problems.join('\n'));
	process.exit(1);
}
console.log(`messages ok: ${keys(de).length} keys in de and en`);
