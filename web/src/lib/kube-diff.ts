/**
 * Compact diff of a Kubernetes object for the "Manifest anwenden" panel: only the changed
 * lines, each group under the YAML path it belongs to, written relative to the path before
 * ("spec:" then "template.spec.containers[0]:"). Long image references are shortened to
 * "…/name:tag".
 */
import { structuredPatch } from 'diff';

export interface KubeDiffLine {
	kind: 'path' | 'add' | 'del';
	text: string;
	/** Nesting level for the indentation (two spaces each). */
	depth: number;
	/** The unshortened line, when `text` was shortened. */
	full?: string;
}

const KEY = /^\s*(?:-\s+)?([^\s:#][^:#]*?):(\s|$)/;
const indentOf = (l: string) => /^ */.exec(l)?.[0].length ?? 0;
const isItem = (l: string) => /^\s*-(\s|$)/.test(l);
const blank = (l: string) => !l.trim() || l.trimStart().startsWith('#');

/** Path segments above line `idx`: ["spec", "template", "spec", "containers", "[0]"]. */
export function yamlAncestors(lines: string[], idx: number): string[] {
	const path: string[] = [];
	let limit = indentOf(lines[idx] ?? '');
	let i = idx - 1;
	while (i >= 0 && limit > 0) {
		const l = lines[i] ?? '';
		const ind = indentOf(l);
		if (blank(l) || ind >= limit) {
			i--;
			continue;
		}
		if (isItem(l)) {
			// A list item: count the items before it up to the key that holds the list.
			let n = 0;
			let j = i - 1;
			for (; j >= 0; j--) {
				const lj = lines[j] ?? '';
				if (blank(lj)) continue;
				const indj = indentOf(lj);
				if (indj < ind || (indj === ind && !isItem(lj))) break;
				if (indj === ind && isItem(lj)) n++;
			}
			path.unshift(`[${n}]`);
			const parent = lines[j];
			const key = parent !== undefined ? KEY.exec(parent) : null;
			if (!parent || !key?.[1]) break;
			path.unshift(key[1].trim());
			limit = indentOf(parent);
			i = j - 1;
			continue;
		}
		const key = KEY.exec(l);
		if (key?.[1]) path.unshift(key[1].trim());
		limit = ind;
		i--;
	}
	return path;
}

function joinPath(segs: string[]): string {
	return segs.reduce((s, p) => (p.startsWith('[') || !s ? s + p : `${s}.${p}`), '');
}

/** "image: ghcr.io/acme/shop-worker:2.15.0" → "image: …/shop-worker:2.15.0" */
function shorten(text: string): string {
	return text.replace(/^(\s*(?:-\s+)?image:\s*)(\S+\/)([^/\s]+)$/, (all, head, path, last) =>
		path.split('/').length > 2 ? `${head}…/${last}` : all
	);
}

function line(kind: 'add' | 'del', raw: string, base: number, depth: number): KubeDiffLine {
	const extra = Math.max(0, Math.floor((indentOf(raw) - base) / 2));
	const text = shorten(raw.trim());
	return {
		kind,
		text,
		depth: depth + extra,
		...(text !== raw.trim() ? { full: raw.trim() } : {})
	};
}

const META = new Set(['apiVersion', 'kind', 'metadata', 'status']);

/** The lines of a new object without apiVersion, kind and metadata (its content). */
function newObjectLines(after: string): KubeDiffLine[] {
	const lines = after.split('\n');
	const blocks: { key: string; body: string[] }[] = [];
	for (const l of lines) {
		if (!l.trim()) continue;
		if (indentOf(l) === 0 && !isItem(l)) {
			const key = KEY.exec(l)?.[1] ?? '';
			blocks.push({ key, body: [] });
			const rest = l.slice(l.indexOf(':') + 1).trim();
			if (rest) blocks[blocks.length - 1]!.body.push(`  ${rest}`);
		} else blocks[blocks.length - 1]?.body.push(l);
	}
	const content = blocks.filter((b) => !META.has(b.key));
	if (content.length === 1) {
		const body = content[0]!.body;
		const base = Math.min(...body.filter((l) => l.trim()).map(indentOf));
		return body.map((l) => line('add', l, base, 0));
	}
	return content.flatMap((b) => [
		line('add', `${b.key}:`, 0, 0),
		...b.body.map((l) => line('add', l, 0, 0))
	]);
}

/**
 * Puts a changed scalar right after the line it replaces ("- image: a", "+ image: b"), ahead
 * of other lines the hunk adds.
 */
function pairChanges(raw: string[]): string[] {
	const scalar = (r: string) => /^\s*(?:-\s+)?[^\s:#][^:#]*?:\s+\S/.test(r.slice(1));
	const keyAt = (r: string) => `${indentOf(r.slice(1))}:${KEY.exec(r.slice(1))?.[1] ?? ''}`;
	const adds = raw.filter((r) => r[0] === '+');
	const used = new Set<string>();
	const out: string[] = [];
	for (const r of raw) {
		if (r[0] !== '-') continue;
		out.push(r);
		const match = scalar(r)
			? adds.find((a) => !used.has(a) && scalar(a) && keyAt(a) === keyAt(r))
			: undefined;
		if (match) {
			used.add(match);
			out.push(match);
		}
	}
	return [...out, ...adds.filter((a) => !used.has(a))];
}

/** Changed lines of one object, grouped under their YAML paths. */
export function compactKubeDiff(before: string, after: string): KubeDiffLine[] {
	if (!before.trim()) return newObjectLines(after);
	const patch = structuredPatch('a', 'b', before, after, undefined, undefined, { context: 0 });
	const oldLines = before.split('\n');
	const newLines = after.split('\n');
	const out: KubeDiffLine[] = [];
	let prev: string[] = [];
	for (const h of patch.hunks) {
		const path =
			h.newLines > 0
				? yamlAncestors(newLines, h.newStart - 1)
				: yamlAncestors(oldLines, h.oldStart - 1);
		let common = 0;
		while (common < path.length && common < prev.length && path[common] === prev[common]) common++;
		// A list index belongs to its key: never start a header with "[0]".
		if (common > 0 && path[common]?.startsWith('[')) common--;
		const rest = path.slice(common);
		if (rest.length) out.push({ kind: 'path', text: `${joinPath(rest)}:`, depth: common ? 1 : 0 });
		const depth = rest.length ? (common ? 2 : 1) : common ? 1 : 0;
		const body = pairChanges(h.lines.filter((r) => r[0] === '+' || r[0] === '-'));
		const base = Math.min(...body.map((r) => indentOf(r.slice(1))));
		for (const r of body) out.push(line(r[0] === '+' ? 'add' : 'del', r.slice(1), base, depth));
		prev = path;
	}
	return out;
}
