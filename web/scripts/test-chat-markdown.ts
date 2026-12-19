// Tests for src/lib/chatmarkdown.ts (run with node; types are stripped).
import assert from 'node:assert/strict';
import { splitRow, textBlocks } from '../src/lib/chatmarkdown.ts';

// A GFM table with alignment, a missing and an extra cell.
const t = textBlocks(
	'Hier die Übersicht:\n| Typ | Name | Wert |\n|---|:---:|---:|\n| Registry | ghcr.io |\n| a | `x|y` | c | zu viel |\n\nDanach.'
);
assert.deepEqual(t[0], { kind: 'p', text: 'Hier die Übersicht:' });
assert.deepEqual(t[1], {
	kind: 'table',
	head: ['Typ', 'Name', 'Wert'],
	align: ['', 'center', 'right'],
	rows: [
		['Registry', 'ghcr.io', ''],
		['a', '`x|y`', 'c']
	]
});
assert.deepEqual(t[2], { kind: 'p', text: 'Danach.' });

// Pipes without a delimiter row stay text.
assert.deepEqual(textBlocks('a | b\nc | d'), [{ kind: 'p', text: 'a | b\nc | d' }]);
assert.deepEqual(splitRow('| a \\| b | c |'), ['a | b', 'c']);

// Headings, task lists, bullets, numbered lists with start and continuation.
assert.deepEqual(textBlocks('## Status\n- [x] fertig\n- [ ] offen'), [
	{ kind: 'h', level: 2, text: 'Status' },
	{
		kind: 'ul',
		items: [
			{ text: 'fertig', checked: true },
			{ text: 'offen', checked: false }
		]
	}
]);
assert.deepEqual(textBlocks('* eins\n* zwei'), [
	{ kind: 'ul', items: [{ text: 'eins' }, { text: 'zwei' }] }
]);
assert.deepEqual(textBlocks('3. drei\n   weiter\n4. vier'), [
	{ kind: 'ol', items: ['drei weiter', 'vier'], start: 3 }
]);
// *italic* at the start of a line is no list.
assert.deepEqual(textBlocks('*wichtig* ist das'), [{ kind: 'p', text: '*wichtig* ist das' }]);

// Code blocks keep their text as written (also Markdown and HTML inside).
assert.deepEqual(textBlocks('```yaml\nservices:\n  app: | x |\n<b>x</b>\n```'), [
	{ kind: 'code', lang: 'yaml', text: 'services:\n  app: | x |\n<b>x</b>' }
]);
// An unclosed fence runs to the end.
assert.deepEqual(textBlocks('```\nabc'), [{ kind: 'code', lang: '', text: 'abc' }]);

// Quotes and rules; HTML stays plain text in a paragraph.
assert.deepEqual(textBlocks('> Hinweis\n> zwei\n\n---\n<script>x</script>'), [
	{ kind: 'quote', text: 'Hinweis\nzwei' },
	{ kind: 'hr' },
	{ kind: 'p', text: '<script>x</script>' }
]);

console.log('chat markdown ok');
