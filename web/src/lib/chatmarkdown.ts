/**
 * The Markdown of assistant answers in the chat (0.8.1): headings, paragraphs,
 * lists (numbered, bulleted, task lists), tables (GitHub style), code blocks,
 * quotes and rules. The result is plain data that the chat renders with Svelte
 * elements: no HTML from the answer ever reaches the page (strict CSP, no
 * {@html}). Inline marks (**bold**, *italic*, `code`) stay with inlineMarkdown.
 */

export type Align = 'left' | 'center' | 'right' | '';

export interface ListItem {
	text: string;
	/** Task lists ("- [ ] …", "- [x] …"); undefined for an ordinary item. */
	checked?: boolean;
}

export type TextBlock =
	| { kind: 'p'; text: string }
	| { kind: 'h'; level: number; text: string }
	| { kind: 'ol'; items: string[]; start: number }
	| { kind: 'ul'; items: ListItem[] }
	| { kind: 'table'; head: string[]; align: Align[]; rows: string[][] }
	| { kind: 'code'; lang: string; text: string }
	| { kind: 'quote'; text: string }
	| { kind: 'hr' };

const FENCE = /^\s{0,3}(`{3,}|~{3,})\s*([\w+#.-]*)\s*$/;
const HEADING = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/;
const OL_ITEM = /^\s{0,3}(\d{1,9})[.)]\s+(.*)$/;
const UL_ITEM = /^\s{0,3}[-*+]\s+(.*)$/;
const TASK = /^\[([ xX])\]\s+(.*)$/;
const QUOTE = /^\s{0,3}>\s?(.*)$/;
const RULE = /^\s{0,3}([-*_])(?:\s*\1){2,}\s*$/;
const DELIM_CELL = /^\s*:?-{1,}:?\s*$/;

/** Splits a table row into cells: pipes inside `code` or escaped (\|) stay text. */
export function splitRow(line: string): string[] {
	let s = line.trim();
	if (s.startsWith('|')) s = s.slice(1);
	if (s.endsWith('|') && !s.endsWith('\\|')) s = s.slice(0, -1);
	const cells: string[] = [];
	let cur = '';
	let code = false;
	for (let i = 0; i < s.length; i++) {
		const ch = s[i];
		if (ch === '\\' && s[i + 1] === '|') {
			cur += '|';
			i++;
		} else if (ch === '`') {
			code = !code;
			cur += ch;
		} else if (ch === '|' && !code) {
			cells.push(cur.trim());
			cur = '';
		} else cur += ch;
	}
	cells.push(cur.trim());
	return cells;
}

function isDelimiterRow(line: string): boolean {
	if (!line.includes('-')) return false;
	const cells = splitRow(line);
	return cells.length > 0 && cells.every((c) => DELIM_CELL.test(c));
}

function alignOf(cell: string): Align {
	const c = cell.trim();
	const l = c.startsWith(':');
	const r = c.endsWith(':');
	return l && r ? 'center' : r ? 'right' : l ? 'left' : '';
}

const isTableRow = (line: string) => line.includes('|') && line.trim() !== '';

/** Splits a chat text into blocks. Unknown syntax stays text (shown as written). */
export function textBlocks(text: string): TextBlock[] {
	const lines = text.replace(/\r\n?/g, '\n').split('\n');
	const blocks: TextBlock[] = [];
	let para: string[] = [];
	const flushPara = () => {
		const t = para.join('\n').trim();
		if (t) blocks.push({ kind: 'p', text: t });
		para = [];
	};

	let i = 0;
	while (i < lines.length) {
		const line = lines[i] ?? '';

		const fence = FENCE.exec(line);
		if (fence) {
			flushPara();
			const mark = fence[1] ?? '```';
			const body: string[] = [];
			i++;
			while (i < lines.length && !(lines[i] ?? '').trim().startsWith(mark))
				body.push(lines[i++] ?? '');
			i++; // closing fence (or end of text)
			blocks.push({ kind: 'code', lang: fence[2] ?? '', text: body.join('\n') });
			continue;
		}

		if (!line.trim()) {
			flushPara();
			i++;
			continue;
		}

		const h = HEADING.exec(line);
		if (h) {
			flushPara();
			blocks.push({ kind: 'h', level: (h[1] ?? '#').length, text: h[2] ?? '' });
			i++;
			continue;
		}

		if (RULE.test(line)) {
			flushPara();
			blocks.push({ kind: 'hr' });
			i++;
			continue;
		}

		const next = lines[i + 1] ?? '';
		if (isTableRow(line) && isDelimiterRow(next)) {
			flushPara();
			const head = splitRow(line);
			const align = splitRow(next).map(alignOf);
			const rows: string[][] = [];
			i += 2;
			while (i < lines.length && isTableRow(lines[i] ?? '')) {
				const cells = splitRow(lines[i] ?? '');
				// Rows have as many cells as the head: missing ones empty, extra ones dropped.
				rows.push(head.map((_, c) => cells[c] ?? ''));
				i++;
			}
			while (align.length < head.length) align.push('');
			blocks.push({ kind: 'table', head, align: align.slice(0, head.length), rows });
			continue;
		}

		if (QUOTE.test(line)) {
			flushPara();
			const body: string[] = [];
			while (i < lines.length && QUOTE.test(lines[i] ?? ''))
				body.push(QUOTE.exec(lines[i++] ?? '')?.[1] ?? '');
			blocks.push({ kind: 'quote', text: body.join('\n').trim() });
			continue;
		}

		const ol = OL_ITEM.exec(line);
		const ul = UL_ITEM.exec(line);
		if (ol || ul) {
			flushPara();
			const ordered = !!ol;
			const items: string[] = [];
			const start = ol ? Number(ol[1]) : 1;
			while (i < lines.length) {
				const l = lines[i] ?? '';
				const item = ordered ? OL_ITEM.exec(l) : UL_ITEM.exec(l);
				if (item) {
					items.push((ordered ? item[2] : item[1]) ?? '');
				} else if (l.trim() && /^\s/.test(l) && items.length) {
					// A continuation line of the item (indented).
					items[items.length - 1] += ' ' + l.trim();
				} else break;
				i++;
			}
			if (ordered) blocks.push({ kind: 'ol', items, start });
			else
				blocks.push({
					kind: 'ul',
					items: items.map((t) => {
						const task = TASK.exec(t);
						return task ? { text: task[2] ?? '', checked: task[1] !== ' ' } : { text: t };
					})
				});
			continue;
		}

		para.push(line);
		i++;
	}
	flushPara();
	return blocks;
}
