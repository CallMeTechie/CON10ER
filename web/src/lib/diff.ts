import { structuredPatch } from 'diff';

export interface DiffLine {
	kind: 'add' | 'del' | 'ctx' | 'hunk';
	text: string;
	/** Line numbers in the old and new text (undefined where the line does not exist). */
	oldNo?: number;
	newNo?: number;
}

export interface UnifiedDiff {
	lines: DiffLine[];
	added: number;
	removed: number;
}

/** Unified diff of two texts with `context` unchanged lines around each change. */
export function unifiedDiff(before: string, after: string, context = 3): UnifiedDiff {
	const patch = structuredPatch('a', 'b', before, after, undefined, undefined, { context });
	const lines: DiffLine[] = [];
	let added = 0;
	let removed = 0;
	for (const h of patch.hunks) {
		lines.push({
			kind: 'hunk',
			text: `@@ -${h.oldStart},${h.oldLines} +${h.newStart},${h.newLines} @@`
		});
		let o = h.oldStart;
		let n = h.newStart;
		for (const raw of h.lines) {
			const sign = raw[0];
			const text = raw.slice(1);
			if (sign === '\\') continue; // "\ No newline at end of file"
			if (sign === '+') {
				lines.push({ kind: 'add', text, newNo: n++ });
				added++;
			} else if (sign === '-') {
				lines.push({ kind: 'del', text, oldNo: o++ });
				removed++;
			} else {
				lines.push({ kind: 'ctx', text, oldNo: o++, newNo: n++ });
			}
		}
	}
	return { lines, added, removed };
}
