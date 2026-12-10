/**
 * Editing compose.yaml from the graphical stack view (M16). Changes go through the
 * Document API of the `yaml` package; only the lines around a change are rewritten, so
 * comments, key order, anchors and the formatting of untouched parts stay as they were.
 */
import { diffArrays } from 'diff';
import {
	Document,
	isMap,
	isScalar,
	isSeq,
	parseDocument,
	Scalar,
	YAMLMap,
	YAMLSeq,
	type ToStringOptions
} from 'yaml';

export class ComposeEditError extends Error {}

/** Lines including their line break (the last one may have none). */
function lines(s: string): string[] {
	return s.match(/[^\n]*\n|[^\n]+$/g) ?? [];
}

/** Output options that come close to how the file is written. */
function detectOptions(src: string): ToStringOptions {
	const ls = src.split('\n');
	let indent = 0;
	let indentSeq = true;
	for (let i = 0; i < ls.length; i++) {
		const line = ls[i] ?? '';
		const m = /^( +)\S/.exec(line);
		if (m && !line.trimStart().startsWith('#') && (indent === 0 || m[1]!.length < indent)) {
			indent = m[1]!.length;
		}
		// "key:" followed by "- item" at the same column: sequences are not indented.
		const key = /^( *)[^\s#-][^:]*:\s*(#.*)?$/.exec(line);
		const next = ls[i + 1] ?? '';
		if (key && new RegExp(`^${key[1]}- `).test(next)) indentSeq = false;
	}
	const padded = /[[{] \S/.test(src);
	const tight = /[[{][^\s\]}]/.test(src);
	return {
		indent: indent >= 2 && indent <= 8 ? indent : 2,
		indentSeq,
		lineWidth: 0,
		minContentWidth: 0,
		flowCollectionPadding: padded || !tight
	};
}

/** Lines that differ only in spacing (comment alignment, padding of flow collections). */
function canonical(line: string): string {
	const indent = /^ */.exec(line)?.[0] ?? '';
	return (
		indent +
		line
			.slice(indent.length)
			.replace(/\s+$/, '')
			.replace(/([[{])\s+/g, '$1')
			.replace(/\s+([\]}])/g, '$1')
			.replace(/\s+/g, ' ')
	);
}

function sameLine(a: string, b: string): boolean {
	return a === b || canonical(a) === canonical(b);
}

/**
 * Applies the change of `before` → `after` (both rendered by the yaml package) to the
 * original text `src`, which renders as `before`. Lines that are equal in `src` and
 * `before` anchor the changed regions; everything outside them keeps its original form.
 */
export function splice(src: string, before: string, after: string): string {
	if (before === after) return src;
	if (src === before) return after;
	const s = lines(src);
	const b = lines(before);
	const a = lines(after);
	// before line index → src line index, for lines both texts share.
	const map = new Map<number, number>();
	let bi = 0;
	let si = 0;
	for (const part of diffArrays(s, b, { comparator: (x: string, y: string) => sameLine(x, y) })) {
		const n = part.count ?? part.value.length;
		if (part.added) bi += n;
		else if (part.removed) si += n;
		else for (let k = 0; k < n; k++) map.set(bi++, si++);
	}
	// Changed regions of before → after.
	interface Hunk {
		start: number;
		end: number;
		replacement: string[];
	}
	const hunks: Hunk[] = [];
	bi = 0;
	let current: Hunk | undefined;
	for (const part of diffArrays(b, a)) {
		const n = part.count ?? part.value.length;
		if (part.added) {
			current ??= { start: bi, end: bi, replacement: [] };
			current.replacement.push(...part.value);
		} else if (part.removed) {
			current ??= { start: bi, end: bi, replacement: [] };
			bi += n;
			current.end = bi;
		} else {
			if (current) hunks.push(current);
			current = undefined;
			bi += n;
		}
	}
	if (current) hunks.push(current);

	const out = [...s];
	// Back to front, so earlier indexes stay valid.
	for (const h of hunks.reverse()) {
		let lo = h.start - 1;
		while (lo >= 0 && !map.has(lo)) lo--;
		let hi = h.end;
		while (hi < b.length && !map.has(hi)) hi++;
		const srcLo = lo >= 0 ? map.get(lo)! + 1 : 0;
		const srcHi = hi < b.length ? map.get(hi)! : s.length;
		// Unanchored neighbours take their rendered form.
		const repl = [...b.slice(lo + 1, h.start), ...h.replacement, ...b.slice(h.end, hi)];
		out.splice(srcLo, srcHi - srcLo, ...repl);
	}
	let result = out.join('');
	if (src.endsWith('\n') && !result.endsWith('\n')) result += '\n';
	return result;
}

/** Parses, lets `change` edit the document and returns the new text. */
export function editCompose(src: string, change: (doc: Document) => void): string {
	const doc = parseDocument(src, { uniqueKeys: false });
	if (doc.errors.length) throw new ComposeEditError(doc.errors[0]?.message ?? '');
	const opts = detectOptions(src);
	const before = doc.toString(opts);
	if (doc.contents == null) doc.contents = doc.createNode({}) as never;
	change(doc);
	const after = doc.toString(opts);
	return splice(src, before, after);
}

// --- helpers on the document ---

function quoted(doc: Document, v: string): Scalar {
	const s = doc.createNode(v) as Scalar;
	s.type = Scalar.QUOTE_DOUBLE;
	return s;
}

function mapAt(doc: Document, path: (string | number)[]): YAMLMap | undefined {
	const n = doc.getIn(path, true);
	return isMap(n) ? n : undefined;
}

function service(doc: Document, name: string): YAMLMap {
	const s = mapAt(doc, ['services', name]);
	if (!s) throw new ComposeEditError(`service ${name} not found`);
	return s;
}

function scalarText(n: unknown): string | undefined {
	return isScalar(n) && n.value != null ? String(n.value) : undefined;
}

/** Key of a list entry or map pair in a list-or-map field (depends_on, networks). */
function entryNames(n: unknown): string[] {
	if (isSeq(n)) return n.items.map((i) => scalarText(i) ?? '').filter(Boolean);
	if (isMap(n)) return n.items.map((p) => scalarText(p.key) ?? '').filter(Boolean);
	return [];
}

/** Ensures a map at path (creates it, or adds the key to an existing map). */
function ensureMap(doc: Document, path: string[]): YAMLMap {
	const existing = doc.getIn(path, true);
	if (isMap(existing)) return existing;
	const m = new YAMLMap();
	doc.setIn(path, m);
	return doc.getIn(path, true) as YAMLMap;
}

/** Sets (or with "" removes) a scalar; an existing node keeps its comment and quoting. */
function setScalar(doc: Document, m: YAMLMap, key: string, value: string) {
	const existing = m.get(key, true);
	if (!value) m.delete(key);
	else if (isScalar(existing)) existing.value = value;
	else m.set(key, doc.createNode(value));
}

// --- operations ---

export function setImage(src: string, svc: string, image: string): string {
	return editCompose(src, (doc) => {
		setScalar(doc, service(doc, svc), 'image', image.trim());
	});
}

export function setRestart(src: string, svc: string, restart: string): string {
	return editCompose(src, (doc) => {
		setScalar(doc, service(doc, svc), 'restart', restart);
	});
}

/** Adds a port: "80:8080" or "8080" (published); "8080/expose" is not used. */
export function addPort(src: string, svc: string, port: string, internal = false): string {
	return editCompose(src, (doc) => {
		const s = service(doc, svc);
		const key = internal ? 'expose' : 'ports';
		const list = s.get(key, true);
		const item = quoted(doc, port.trim());
		if (isSeq(list)) list.add(item);
		else {
			const seq = new YAMLSeq();
			seq.add(item);
			s.set(key, seq);
		}
	});
}

/** Removes entry `index` of ports or expose. */
export function removePort(
	src: string,
	svc: string,
	key: 'ports' | 'expose',
	index: number
): string {
	return editCompose(src, (doc) => {
		const s = service(doc, svc);
		const list = s.get(key, true);
		if (!isSeq(list)) return;
		list.delete(index);
		if (list.items.length === 0) s.delete(key);
	});
}

/** Sets an environment variable (map or KEY=VALUE list syntax is kept). */
export function setEnv(src: string, svc: string, name: string, value: string): string {
	return editCompose(src, (doc) => {
		const s = service(doc, svc);
		const env = s.get('environment', true);
		if (isSeq(env)) {
			const i = env.items.findIndex((it) => {
				const t = scalarText(it) ?? '';
				return t === name || t.startsWith(name + '=');
			});
			const item = doc.createNode(`${name}=${value}`);
			if (i >= 0) env.set(i, item);
			else env.add(item);
			return;
		}
		const m = isMap(env) ? env : ensureMap(doc, ['services', svc, 'environment']);
		const existing = m.get(name, true);
		if (isScalar(existing)) {
			existing.value = value;
		} else m.set(doc.createNode(name), doc.createNode(value));
	});
}

export function removeEnv(src: string, svc: string, name: string): string {
	return editCompose(src, (doc) => {
		const s = service(doc, svc);
		const env = s.get('environment', true);
		if (isSeq(env)) {
			const i = env.items.findIndex((it) => {
				const t = scalarText(it) ?? '';
				return t === name || t.startsWith(name + '=');
			});
			if (i >= 0) env.delete(i);
			if (env.items.length === 0) s.delete('environment');
		} else if (isMap(env)) {
			env.delete(name);
			if (env.items.length === 0) s.delete('environment');
		}
	});
}

/** Adds a name to a list-or-map field (depends_on, networks). */
function addName(doc: Document, svc: string, key: string, name: string, mapValue: () => unknown) {
	const s = service(doc, svc);
	const field = s.get(key, true);
	if (entryNames(field).includes(name)) return;
	if (isMap(field)) field.set(doc.createNode(name), mapValue());
	else if (isSeq(field)) field.add(doc.createNode(name));
	else {
		const seq = new YAMLSeq();
		seq.add(doc.createNode(name));
		s.set(key, seq);
	}
}

function removeName(doc: Document, svc: string, key: string, name: string) {
	const s = mapAt(doc, ['services', svc]);
	if (!s) return;
	const field = s.get(key, true);
	if (isMap(field)) field.delete(name);
	else if (isSeq(field)) {
		const i = field.items.findIndex((it) => scalarText(it) === name);
		if (i >= 0) field.delete(i);
	} else return;
	if ((isMap(field) || isSeq(field)) && field.items.length === 0) s.delete(key);
}

export function addDependency(src: string, svc: string, dep: string): string {
	return editCompose(src, (doc) =>
		addName(doc, svc, 'depends_on', dep, () => doc.createNode({ condition: 'service_started' }))
	);
}

export function removeDependency(src: string, svc: string, dep: string): string {
	return editCompose(src, (doc) => removeName(doc, svc, 'depends_on', dep));
}

export function attachNetwork(src: string, svc: string, net: string): string {
	return editCompose(src, (doc) => addName(doc, svc, 'networks', net, () => null));
}

export function detachNetwork(src: string, svc: string, net: string): string {
	return editCompose(src, (doc) => removeName(doc, svc, 'networks', net));
}

/** Removes mount `index` of a service. */
export function removeMount(src: string, svc: string, index: number): string {
	return editCompose(src, (doc) => {
		const s = service(doc, svc);
		const list = s.get('volumes', true);
		if (!isSeq(list)) return;
		list.delete(index);
		if (list.items.length === 0) s.delete('volumes');
	});
}

/** Adds a mount "source:target" to a service. */
export function addMount(src: string, svc: string, source: string, target: string): string {
	return editCompose(src, (doc) => {
		const s = service(doc, svc);
		const list = s.get('volumes', true);
		const item = doc.createNode(`${source}:${target}`);
		if (isSeq(list)) list.add(item);
		else {
			const seq = new YAMLSeq();
			seq.add(item);
			s.set('volumes', seq);
		}
	});
}

export const NAME_RE = /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/;

export function addService(src: string, name: string, image: string): string {
	return editCompose(src, (doc) => {
		const services = ensureMap(doc, ['services']);
		if (services.has(name)) throw new ComposeEditError(`service ${name} exists`);
		const body = new YAMLMap();
		body.set('image', doc.createNode(image.trim()));
		services.set(doc.createNode(name), body);
	});
}

/** Removes a service and the dependencies of other services on it. */
export function removeService(src: string, name: string): string {
	return editCompose(src, (doc) => {
		const services = mapAt(doc, ['services']);
		if (!services) return;
		services.delete(name);
		for (const p of services.items) {
			const other = scalarText(p.key);
			if (other) removeName(doc, other, 'depends_on', name);
		}
	});
}

/** Adds a named volume (top level) and optionally mounts it into a service. */
export function addVolume(
	src: string,
	name: string,
	mount?: { service: string; target: string }
): string {
	return editCompose(src, (doc) => {
		const vols = ensureMap(doc, ['volumes']);
		if (!vols.has(name)) vols.set(doc.createNode(name), doc.createNode({}));
		if (mount) {
			const s = service(doc, mount.service);
			const list = s.get('volumes', true);
			const item = doc.createNode(`${name}:${mount.target}`);
			if (isSeq(list)) list.add(item);
			else {
				const seq = new YAMLSeq();
				seq.add(item);
				s.set('volumes', seq);
			}
		}
	});
}

/** Removes a named volume and its mounts. */
export function removeVolume(src: string, name: string): string {
	return editCompose(src, (doc) => {
		const vols = mapAt(doc, ['volumes']);
		vols?.delete(name);
		if (vols && vols.items.length === 0) doc.deleteIn(['volumes']);
		const services = mapAt(doc, ['services']);
		for (const p of services?.items ?? []) {
			const list = isMap(p.value) ? p.value.get('volumes', true) : undefined;
			if (!isSeq(list)) continue;
			for (let i = list.items.length - 1; i >= 0; i--) {
				const it = list.items[i];
				const source = isMap(it)
					? scalarText(it.get('source', true))
					: scalarText(it)?.split(':')[0];
				if (source === name) list.delete(i);
			}
			if (list.items.length === 0 && isMap(p.value)) p.value.delete('volumes');
		}
	});
}

/** Adds a network (top level) and optionally attaches a service to it. */
export function addNetwork(src: string, name: string, attach?: string): string {
	return editCompose(src, (doc) => {
		const nets = ensureMap(doc, ['networks']);
		if (!nets.has(name)) nets.set(doc.createNode(name), doc.createNode({}));
		if (attach) addName(doc, attach, 'networks', name, () => null);
	});
}

// --- what changed ---

export interface ComposeChange {
	kind: '+' | '-' | '~';
	/** Path as shown, e.g. api.environment.LOG_LEVEL (services without prefix). */
	path: string;
	/** Shown after the path: a list item ("80:8080") or the new scalar value. */
	value?: string;
	/** List item (shown in quotes) rather than a value. */
	item?: boolean;
	service?: string;
	/** Top-level key below the service, e.g. ports, environment, restart. */
	key?: string;
	/** Entry below key: variable name or list item. */
	entry?: string;
}

type Plain = unknown;

function toPlain(src: string): Record<string, Plain> | undefined {
	const doc = parseDocument(src, { uniqueKeys: false });
	if (doc.errors.length) return undefined;
	const js = doc.toJS({ maxAliasCount: 1000 }) as unknown;
	return js && typeof js === 'object' && !Array.isArray(js) ? (js as Record<string, Plain>) : {};
}

const isObj = (v: Plain): v is Record<string, Plain> =>
	v != null && typeof v === 'object' && !Array.isArray(v);

function fmt(v: Plain): string {
	if (v == null) return 'null';
	if (typeof v === 'object') return JSON.stringify(v);
	return String(v);
}

/** environment as map; depends_on and networks as name lists. */
function normalize(key: string, v: Plain): Plain {
	if (key === 'environment' && Array.isArray(v)) {
		const m: Record<string, Plain> = {};
		for (const e of v) {
			const [k, ...rest] = String(e).split('=');
			if (k) m[k] = rest.length ? rest.join('=') : null;
		}
		return m;
	}
	if ((key === 'depends_on' || key === 'networks') && isObj(v)) return Object.keys(v);
	return v;
}

function diffValue(
	out: ComposeChange[],
	path: string,
	key: string,
	svc: string | undefined,
	a: Plain,
	b: Plain
) {
	if (JSON.stringify(a) === JSON.stringify(b)) return;
	if (a === undefined) {
		out.push({
			kind: '+',
			path,
			value: isObj(b) || Array.isArray(b) ? undefined : fmt(b),
			service: svc,
			key
		});
		return;
	}
	if (b === undefined) {
		out.push({ kind: '-', path, service: svc, key });
		return;
	}
	if (Array.isArray(a) && Array.isArray(b)) {
		const as = a.map(fmt);
		const bs = b.map(fmt);
		for (const x of bs)
			if (!as.includes(x))
				out.push({ kind: '+', path, value: x, item: true, service: svc, key, entry: x });
		for (const x of as)
			if (!bs.includes(x))
				out.push({ kind: '-', path, value: x, item: true, service: svc, key, entry: x });
		return;
	}
	if (isObj(a) && isObj(b)) {
		for (const k of new Set([...Object.keys(a), ...Object.keys(b)])) {
			const av = a[k];
			const bv = b[k];
			if (JSON.stringify(av) === JSON.stringify(bv)) continue;
			const p = `${path}.${k}`;
			if (av === undefined) out.push({ kind: '+', path: p, service: svc, key, entry: k });
			else if (bv === undefined) out.push({ kind: '-', path: p, service: svc, key, entry: k });
			else
				out.push({
					kind: '~',
					path: p,
					value: isObj(bv) || Array.isArray(bv) ? undefined : fmt(bv),
					service: svc,
					key,
					entry: k
				});
		}
		return;
	}
	out.push({
		kind: '~',
		path,
		value: isObj(b) || Array.isArray(b) ? undefined : fmt(b),
		service: svc,
		key
	});
}

/** Changes between two Compose files by service and key; undefined if one is unreadable. */
export function composeChanges(before: string, after: string): ComposeChange[] | undefined {
	const a = toPlain(before);
	const b = toPlain(after);
	if (!a || !b) return undefined;
	const out: ComposeChange[] = [];
	const sa = isObj(a.services) ? a.services : {};
	const sb = isObj(b.services) ? b.services : {};
	for (const name of new Set([...Object.keys(sa), ...Object.keys(sb)])) {
		const x = sa[name];
		const y = sb[name];
		if (x === undefined) {
			out.push({ kind: '+', path: name, service: name });
			continue;
		}
		if (y === undefined) {
			out.push({ kind: '-', path: name, service: name });
			continue;
		}
		const ox = isObj(x) ? x : {};
		const oy = isObj(y) ? y : {};
		for (const k of new Set([...Object.keys(ox), ...Object.keys(oy)])) {
			diffValue(out, `${name}.${k}`, k, name, normalize(k, ox[k]), normalize(k, oy[k]));
		}
	}
	for (const top of Object.keys({ ...a, ...b })) {
		if (top === 'services') continue;
		diffValue(out, top, top, undefined, a[top], b[top]);
	}
	return out;
}

/** "+ web.ports "80:8080"" etc. */
export function changeLabel(c: ComposeChange): string {
	if (c.item) return `${c.kind} ${c.path} "${c.value}"`;
	if (c.value != null && c.kind !== '-') return `${c.kind} ${c.path}: ${c.value}`;
	return `${c.kind} ${c.path}`;
}
