/**
 * Helpers for the agent's `docker run` enrollment command: a Compose variant and
 * pieces for highlighting.
 */

/** Splits a shell command into words (line continuations and simple quotes). */
function words(command: string): string[] {
	const out: string[] = [];
	const re = /"([^"]*)"|'([^']*)'|(\S+)/g;
	for (const match of command.replace(/\\\n/g, ' ').matchAll(re)) {
		const w = match[1] ?? match[2] ?? match[3] ?? '';
		if (w !== '\\') out.push(w);
	}
	return out;
}

const quote = (v: string) => (/^[\w./:@-]*$/.test(v) && v !== '' ? v : JSON.stringify(v));

/**
 * Turns `docker run -d --name X --restart R -v A:B -e K=V image` into a Compose file.
 * Returns undefined when the command has another shape.
 */
export function composeFromRun(command: string): string | undefined {
	const w = words(command);
	if (w[0] !== 'docker' || w[1] !== 'run') return undefined;
	let name = '';
	let restart = '';
	let image = '';
	const volumes: string[] = [];
	const env: [string, string][] = [];
	for (let i = 2; i < w.length; i++) {
		const a = w[i] ?? '';
		if (a === '-d' || a === '--detach') continue;
		if (a === '--name') name = w[++i] ?? '';
		else if (a === '--restart') restart = w[++i] ?? '';
		else if (a === '-v' || a === '--volume') volumes.push(w[++i] ?? '');
		else if (a === '-e' || a === '--env') {
			const kv = w[++i] ?? '';
			const eq = kv.indexOf('=');
			env.push(eq < 0 ? [kv, ''] : [kv.slice(0, eq), kv.slice(eq + 1)]);
		} else if (a.startsWith('-')) return undefined;
		else image = a;
	}
	if (!image) return undefined;
	const service = name || 'agent';
	const named = volumes
		.map((v) => v.split(':')[0])
		.filter((src) => src && !src.startsWith('/') && !src.startsWith('.'));
	const lines = ['services:', `  ${service}:`, `    image: ${quote(image)}`];
	if (name) lines.push(`    container_name: ${quote(name)}`);
	if (restart) lines.push(`    restart: ${quote(restart)}`);
	if (volumes.length) {
		lines.push('    volumes:');
		for (const v of volumes) lines.push(`      - ${quote(v)}`);
	}
	if (env.length) {
		lines.push('    environment:');
		for (const [k, v] of env) lines.push(`      ${k}: ${quote(v)}`);
	}
	if (named.length) {
		lines.push('volumes:');
		for (const n of named) lines.push(`  ${n}:`);
	}
	return lines.join('\n') + '\n';
}

export interface CommandPart {
	text: string;
	kind: 'plain' | 'url' | 'secret';
}

/** Splits a line into plain text, URLs and enrollment tokens (shortened for display). */
export function highlightLine(line: string): CommandPart[] {
	const parts: CommandPart[] = [];
	const re = /(https?:\/\/[^\s"']+)|(c10e_[A-Za-z0-9_-]+)/g;
	let last = 0;
	for (const match of line.matchAll(re)) {
		const at = match.index ?? 0;
		if (at > last) parts.push({ text: line.slice(last, at), kind: 'plain' });
		if (match[1]) parts.push({ text: match[1], kind: 'url' });
		else {
			const t = match[2] ?? '';
			parts.push({ text: t.length > 14 ? `${t.slice(0, 8)}…${t.slice(-3)}` : t, kind: 'secret' });
		}
		last = at + match[0].length;
	}
	if (last < line.length) parts.push({ text: line.slice(last), kind: 'plain' });
	return parts;
}

/** Whether version `a` is older than `b` (dotted numbers, an optional leading "v"). */
export function olderVersion(a: string | undefined, b: string | undefined): boolean {
	const parse = (v: string | undefined) => {
		const m = /^v?(\d+)\.(\d+)\.(\d+)/.exec(v ?? '');
		return m ? m.slice(1, 4).map(Number) : undefined;
	};
	const x = parse(a);
	const y = parse(b);
	if (!x || !y) return false;
	for (let i = 0; i < 3; i++) {
		const p = x[i] ?? 0;
		const q = y[i] ?? 0;
		if (p !== q) return p < q;
	}
	return false;
}
