/**
 * Reading and formatting Compose files in the browser (stack editor). Loaded on demand
 * together with the editor; the server stays the authority for validation.
 */
import { isMap, isScalar, isSeq, parseDocument, type Node } from 'yaml';

export interface ServiceOutline {
	name: string;
	image?: string;
	build: boolean;
	ports: string[];
	volumes: string[];
	dependsOn: string[];
	networks: string[];
	privileged: boolean;
	healthcheck: boolean;
	restart?: string;
}

export interface ComposeOutline {
	services: ServiceOutline[];
	volumes: string[];
	networks: string[];
}

function text(n: unknown): string | undefined {
	if (isScalar(n) && n.value != null) return String(n.value);
	return undefined;
}

/** Entries of a list, or the keys of a map (Compose allows both in several places). */
function entries(n: unknown): string[] {
	if (isSeq(n)) {
		return n.items
			.map((i) => {
				if (isScalar(i)) return text(i) ?? '';
				if (isMap(i)) {
					// Long syntax: ports {published, target}, volumes {source, target}.
					const pick = (k: string) => text(i.get(k, true));
					const left = pick('published') ?? pick('source');
					const right = pick('target');
					return [left, right].filter(Boolean).join(':');
				}
				return '';
			})
			.filter(Boolean);
	}
	if (isMap(n)) return n.items.map((p) => text(p.key) ?? '').filter(Boolean);
	return [];
}

function keys(n: unknown): string[] {
	return isMap(n) ? n.items.map((p) => text(p.key) ?? '').filter(Boolean) : [];
}

/** Services, images, ports, volumes and dependencies; undefined if the YAML cannot be read. */
export function composeOutline(src: string): ComposeOutline | undefined {
	const doc = parseDocument(src, { uniqueKeys: false });
	if (doc.errors.length) return undefined;
	const root = doc.contents as Node | null;
	if (!isMap(root)) return { services: [], volumes: [], networks: [] };
	const services: ServiceOutline[] = [];
	const svcs = root.get('services', true);
	if (isMap(svcs)) {
		for (const pair of svcs.items) {
			const name = text(pair.key);
			if (!name) continue;
			const s = pair.value;
			const get = (k: string) => (isMap(s) ? s.get(k, true) : undefined);
			services.push({
				name,
				image: text(get('image')),
				build: get('build') != null,
				ports: entries(get('ports')),
				volumes: entries(get('volumes')),
				dependsOn: entries(get('depends_on')),
				networks: entries(get('networks')),
				privileged: text(get('privileged')) === 'true',
				healthcheck: get('healthcheck') != null,
				restart: text(get('restart'))
			});
		}
	}
	return {
		services,
		volumes: keys(root.get('volumes', true)),
		networks: keys(root.get('networks', true))
	};
}

export class FormatError extends Error {}

/** Re-indents the YAML with two spaces; comments are kept. Throws FormatError on syntax errors. */
export function formatYaml(src: string): string {
	const doc = parseDocument(src, { uniqueKeys: false });
	if (doc.errors.length) throw new FormatError(doc.errors[0]?.message ?? '');
	const out = doc.toString({
		indent: 2,
		lineWidth: 0,
		minContentWidth: 0,
		flowCollectionPadding: true
	});
	return out;
}

const VAR_RE = /\$(?:\{([A-Za-z_][A-Za-z0-9_]*)|([A-Za-z_][A-Za-z0-9_]*))/g;

/** Variables the Compose file uses (${NAME} or $NAME; $$ escapes are ignored). */
export function referencedVariables(src: string): string[] {
	const found = new Set<string>();
	for (const line of src.split('\n')) {
		const body = line.replace(/(^|\s)#.*$/, '').replace(/\$\$/g, '');
		for (const m of body.matchAll(VAR_RE)) found.add(m[1] ?? m[2] ?? '');
	}
	return [...found].sort();
}

/** Names defined in a .env text. */
export function envNames(src: string): string[] {
	const out: string[] = [];
	for (const raw of src.split('\n')) {
		const line = raw.trim();
		if (!line || line.startsWith('#')) continue;
		const m = /^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=/.exec(line);
		if (m?.[1]) out.push(m[1]);
	}
	return out;
}
