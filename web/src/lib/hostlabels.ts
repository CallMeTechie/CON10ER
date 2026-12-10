/**
 * Host labels ("key=value" or plain tags) and the label filter of the hosts page. The rules
 * match the server (internal/labels): letters, digits and - _ . per part, at most 20 labels.
 */
import type { Environment } from '#lib/api/client.ts';

export const MAX_LABELS = 20;

const LABEL_RE = /^[\p{L}\p{N}._-]{1,63}(=[\p{L}\p{N}._-]{1,63})?$/u;

/** Whether `s` is a valid label. */
export function validLabel(s: string): boolean {
	return LABEL_RE.test(s);
}

/** Key and value of a label (value undefined for plain tags). */
export function splitLabel(s: string): { key: string; value?: string } {
	const i = s.indexOf('=');
	return i < 0 ? { key: s } : { key: s.slice(0, i), value: s.slice(i + 1) };
}

/** Whether a host with `labels` matches one selector term (same rules as the server). */
export function termMatches(term: string, labels: readonly string[]): boolean {
	const t = splitLabel(term.toLowerCase());
	return labels.some((raw) => {
		const l = splitLabel(raw.toLowerCase());
		if (l.key !== t.key) return false;
		return t.value === undefined || l.value === t.value;
	});
}

/** Whether a host matches every term. */
export function selectorMatches(terms: readonly string[], labels: readonly string[]): boolean {
	return terms.every((t) => termMatches(t, labels));
}

/** Runtime of an environment; "docker" until environments report another one. */
export function envRuntime(env: Environment): string {
	const r = (env as Environment & { runtime?: string }).runtime;
	return r || 'docker';
}

/** Display name of a runtime. */
export function runtimeLabel(runtime: string): string {
	const known: Record<string, string> = {
		docker: 'Docker',
		podman: 'Podman',
		swarm: 'Swarm',
		kubernetes: 'Kubernetes'
	};
	return known[runtime] ?? runtime;
}

/** Filter of the hosts page. */
export interface HostFilterValue {
	labels: string[];
	location: string;
	runtime: string;
	text: string;
}

/** Whether an environment passes the filter. */
export function envMatchesFilter(env: Environment, f: HostFilterValue): boolean {
	const labels = env.labels ?? [];
	if (!selectorMatches(f.labels, labels)) return false;
	if (f.location && (env.location ?? '') !== f.location) return false;
	if (f.runtime && envRuntime(env) !== f.runtime) return false;
	const q = f.text.trim().toLowerCase();
	if (q) {
		const hay = [env.name, env.location ?? '', env.hostname ?? '', ...labels]
			.join('\n')
			.toLowerCase();
		if (!hay.includes(q)) return false;
	}
	return true;
}

/** Short description of an active filter, e.g. "env=prod, Falkenstein". */
export function filterSummary(f: HostFilterValue): string {
	return [...f.labels, f.location, f.runtime && runtimeLabel(f.runtime), f.text.trim()]
		.filter(Boolean)
		.join(', ');
}
