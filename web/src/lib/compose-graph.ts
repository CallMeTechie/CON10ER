/**
 * What the graphical stack view shows of a Compose file: services with image, ports,
 * variables, mounts, networks and dependencies, plus named volumes and networks (M16).
 */
import { isMap, isScalar, isSeq, parseDocument, type Node } from 'yaml';

export interface GraphPort {
	/** Text as written, e.g. 80:8080 or 8080. */
	raw: string;
	/** Shown on the card: "443→8443", "8080 intern". */
	label: string;
	internal: boolean;
	key: 'ports' | 'expose';
	index: number;
}

export interface GraphEnv {
	name: string;
	value: string;
	/** The value comes from a stack secret (${NAME} with NAME a secret). */
	secret: boolean;
}

export interface GraphMount {
	source: string;
	target: string;
	kind: 'bind' | 'volume' | 'tmpfs';
	index: number;
}

export interface GraphService {
	name: string;
	image?: string;
	build: boolean;
	ports: GraphPort[];
	env: GraphEnv[];
	mounts: GraphMount[];
	networks: string[];
	dependsOn: string[];
	restart?: string;
	/** Short form of the health check command, e.g. "pg_isready". */
	healthcheck?: string;
}

export interface GraphModel {
	services: GraphService[];
	/** Named volumes: declared at the top level or used by a service. */
	volumes: string[];
	networks: string[];
}

function text(n: unknown): string | undefined {
	if (isScalar(n) && n.value != null) return String(n.value);
	return undefined;
}

function names(n: unknown): string[] {
	if (isSeq(n)) return n.items.map((i) => text(i) ?? '').filter(Boolean);
	if (isMap(n)) return n.items.map((p) => text(p.key) ?? '').filter(Boolean);
	return [];
}

const SECRET_RE = /^\$\{([A-Za-z_][A-Za-z0-9_]*)(?:[:?-][^}]*)?\}$/;

function portLabel(raw: string): { label: string; internal: boolean } {
	// [ip:]published:target[/proto]
	const [main, proto] = raw.split('/');
	const parts = (main ?? '').split(':');
	const target = parts[parts.length - 1] ?? '';
	const suffix = proto && proto !== 'tcp' ? `/${proto}` : '';
	if (parts.length < 2) return { label: `${target}${suffix}`, internal: false };
	return { label: `${parts[parts.length - 2]}→${target}${suffix}`, internal: false };
}

function healthShort(n: unknown): string | undefined {
	if (!isMap(n)) return undefined;
	const test = n.get('test', true);
	let cmd: string[] = [];
	if (isSeq(test)) cmd = test.items.map((i) => text(i) ?? '');
	else if (text(test)) cmd = (text(test) ?? '').split(/\s+/);
	if (cmd[0] === 'CMD' || cmd[0] === 'CMD-SHELL') cmd = cmd.slice(1);
	if (cmd[0] === 'NONE') return undefined;
	const first = (cmd.join(' ').trim().split(/\s+/)[0] ?? '').split('/').pop();
	return first || '';
}

/** The graph model; undefined if the YAML cannot be read. */
export function composeGraph(src: string, secretNames: string[] = []): GraphModel | undefined {
	const doc = parseDocument(src, { uniqueKeys: false });
	if (doc.errors.length) return undefined;
	const root = doc.contents as Node | null;
	if (!isMap(root)) return { services: [], volumes: [], networks: [] };
	const secrets = new Set(secretNames);
	const declaredVolumes = names(root.get('volumes', true));
	const volumes = new Set(declaredVolumes);
	const services: GraphService[] = [];
	const svcs = root.get('services', true);
	if (isMap(svcs)) {
		for (const pair of svcs.items) {
			const name = text(pair.key);
			if (!name) continue;
			const s = pair.value;
			const get = (k: string) => (isMap(s) ? s.get(k, true) : undefined);

			const ports: GraphPort[] = [];
			const p = get('ports');
			if (isSeq(p)) {
				p.items.forEach((it, index) => {
					let raw = text(it) ?? '';
					if (isMap(it)) {
						const pub = text(it.get('published', true));
						const tgt = text(it.get('target', true)) ?? '';
						raw = pub ? `${pub}:${tgt}` : tgt;
					}
					if (raw) ports.push({ raw, ...portLabel(raw), key: 'ports', index });
				});
			}
			const ex = get('expose');
			if (isSeq(ex)) {
				ex.items.forEach((it, index) => {
					const raw = text(it) ?? '';
					if (raw) ports.push({ raw, label: raw, internal: true, key: 'expose', index });
				});
			}

			const env: GraphEnv[] = [];
			const e = get('environment');
			const pushEnv = (k: string, v: string) => {
				const m = SECRET_RE.exec(v.trim());
				env.push({ name: k, value: v, secret: !!m && secrets.has(m[1] ?? '') });
			};
			if (isMap(e)) for (const it of e.items) pushEnv(text(it.key) ?? '', text(it.value) ?? '');
			else if (isSeq(e)) {
				for (const it of e.items) {
					const [k, ...rest] = (text(it) ?? '').split('=');
					if (k) pushEnv(k, rest.join('='));
				}
			}

			const mounts: GraphMount[] = [];
			const v = get('volumes');
			if (isSeq(v)) {
				v.items.forEach((it, index) => {
					let source = '';
					let target = '';
					let type = '';
					if (isMap(it)) {
						source = text(it.get('source', true)) ?? '';
						target = text(it.get('target', true)) ?? '';
						type = text(it.get('type', true)) ?? '';
					} else {
						const parts = (text(it) ?? '').split(':');
						if (parts.length === 1) target = parts[0] ?? '';
						else [source = '', target = ''] = parts;
					}
					const kind: GraphMount['kind'] =
						type === 'tmpfs'
							? 'tmpfs'
							: type === 'bind' || /^[./~]/.test(source) || source.startsWith('$')
								? 'bind'
								: 'volume';
					if (kind === 'volume' && source) volumes.add(source);
					mounts.push({ source, target, kind, index });
				});
			}

			services.push({
				name,
				image: text(get('image')),
				build: get('build') != null,
				ports,
				env,
				mounts,
				networks: names(get('networks')),
				dependsOn: names(get('depends_on')),
				restart: text(get('restart')),
				healthcheck: healthShort(get('healthcheck'))
			});
		}
	}
	return { services, volumes: [...volumes], networks: names(root.get('networks', true)) };
}

/** Services by depth: those nobody depends on first, their dependencies after them. */
export function levels(services: GraphService[]): Map<string, number> {
	const dependents = new Map<string, string[]>();
	for (const s of services) {
		for (const d of s.dependsOn) dependents.set(d, [...(dependents.get(d) ?? []), s.name]);
	}
	const level = new Map<string, number>();
	const visit = (name: string, seen: Set<string>): number => {
		const known = level.get(name);
		if (known != null) return known;
		if (seen.has(name)) return 0;
		seen.add(name);
		let l = 0;
		for (const dep of dependents.get(name) ?? []) l = Math.max(l, visit(dep, seen) + 1);
		level.set(name, l);
		return l;
	};
	for (const s of services) visit(s.name, new Set());
	return level;
}
