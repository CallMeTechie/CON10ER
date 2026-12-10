/**
 * Writing the stack draft back into its Git repository (M16): suggested commit message,
 * branch name and a diff whose hunks are named by their YAML path.
 */
import { structuredPatch } from 'diff';
import type { components } from './api/schema';
import { composeChanges } from '#lib/compose-edit.ts';
import { composeGraph } from '#lib/compose-graph.ts';
import { m } from '#lib/i18n.ts';

type Schemas = components['schemas'];
export type GitWritebackInfo = Schemas['GitWritebackInfo'];
export type GitWritebackResult = Schemas['GitWritebackResult'];
export type GitProvider = Schemas['GitProvider'];
export type GitRequest = Schemas['GitRequest'];

export const PROVIDERS: { id: GitProvider; label: string }[] = [
	{ id: 'github', label: 'GitHub' },
	{ id: 'gitlab', label: 'GitLab' },
	{ id: 'gitea', label: 'Gitea' }
];

export interface PathDiffLine {
	kind: 'add' | 'del' | 'hunk';
	text: string;
}

/** Keys above line `idx` with less indentation: services.web.ports for a port item. */
function yamlPath(lines: string[], idx: number): string {
	const line = lines[idx] ?? '';
	let indent = /^ */.exec(line)?.[0].length ?? 0;
	const keys: string[] = [];
	for (let i = idx - 1; i >= 0 && indent > 0; i--) {
		const l = lines[i] ?? '';
		if (!l.trim() || l.trimStart().startsWith('#')) continue;
		const ind = /^ */.exec(l)?.[0].length ?? 0;
		if (ind >= indent) continue;
		const key = /^\s*(?:-\s+)?([^\s:#][^:#]*?):(\s|$)/.exec(l);
		if (key?.[1]) keys.unshift(key[1].trim().replace(/^["']|["']$/g, ''));
		indent = ind;
	}
	return keys.join('.');
}

/** Changed lines only, grouped under the YAML path they belong to. */
export function pathDiff(
	before: string,
	after: string
): { lines: PathDiffLine[]; added: number; removed: number } {
	const patch = structuredPatch('a', 'b', before, after, undefined, undefined, { context: 0 });
	const oldLines = before.split('\n');
	const newLines = after.split('\n');
	const out: PathDiffLine[] = [];
	let added = 0;
	let removed = 0;
	for (const h of patch.hunks) {
		const firstNew = h.newLines > 0 ? h.newStart - 1 : -1;
		const path = firstNew >= 0 ? yamlPath(newLines, firstNew) : yamlPath(oldLines, h.oldStart - 1);
		out.push({ kind: 'hunk', text: `@@ ${path || '/'} @@` });
		for (const raw of h.lines) {
			if (raw.startsWith('+')) {
				out.push({ kind: 'add', text: raw.slice(1) });
				added++;
			} else if (raw.startsWith('-')) {
				out.push({ kind: 'del', text: raw.slice(1) });
				removed++;
			}
		}
	}
	return { lines: out, added, removed };
}

function slug(s: string): string {
	return s
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, '-')
		.replace(/^-+|-+$/g, '')
		.slice(0, 40);
}

const KEY_LABELS: Record<string, () => string> = {
	environment: () => m.stk2_key_environment(),
	ports: () => m.stk2_key_ports(),
	expose: () => m.stk2_key_ports(),
	restart: () => m.stk2_key_restart(),
	image: () => m.stk2_key_image(),
	volumes: () => m.stk2_key_volumes(),
	networks: () => m.stk2_key_networks(),
	depends_on: () => m.stk2_key_depends()
};

function joinWords(words: string[]): string {
	if (words.length <= 1) return words[0] ?? '';
	return `${words.slice(0, -1).join(', ')} ${m.stk2_and()} ${words[words.length - 1]}`;
}

/** Commit message and branch name suggested for the changes from `before` to `after`. */
export function suggestCommit(
	stackName: string,
	before: string,
	after: string,
	fallbackBranch: string
): { message: string; branch: string } {
	const changes = composeChanges(before, after) ?? [];
	const model = composeGraph(after);
	if (changes.length === 0)
		return { message: `${stackName}: ${m.stk2_commit_update()}`, branch: fallbackBranch };
	const topics: string[] = [];
	for (const c of changes) {
		const label = c.service
			? c.key && KEY_LABELS[c.key]
				? KEY_LABELS[c.key]!()
				: (c.key ??
					(c.kind === '+' ? m.stk2_commit_new_service() : m.stk2_commit_removed_service()))
			: c.path.split('.')[0] === 'volumes'
				? m.stk2_key_volumes()
				: c.path.split('.')[0] === 'networks'
					? m.stk2_key_networks()
					: c.path;
		if (!topics.includes(label)) topics.push(label);
	}
	const bullets = changes.slice(0, 20).map((c) => {
		const svc = c.service;
		const rest = svc ? c.path.slice(svc.length + 1) : c.path;
		let what: string;
		if (svc && !c.key) what = c.kind === '+' ? m.stk2_commit_added() : m.stk2_commit_removed();
		else if (c.key === 'environment' && c.entry && c.kind !== '-') {
			const v = model?.services.find((s) => s.name === svc)?.env.find((e) => e.name === c.entry);
			what = `${c.entry}=${v?.value ?? ''}`;
		} else if ((c.key === 'ports' || c.key === 'expose') && c.item)
			what = `${c.kind === '-' ? '−' : ''}Port ${c.value}`;
		else if (c.item) what = `${rest} ${c.kind === '-' ? '−' : '+'}${c.value}`;
		else if (c.value != null && c.kind !== '-') what = `${rest} ${c.value}`;
		else what = `${rest} ${c.kind === '-' ? m.stk2_commit_removed() : m.stk2_commit_changed()}`;
		return `- ${svc ? `${svc}: ` : ''}${what}`;
	});
	const first = changes[0]!;
	const hint = first.entry ?? first.key ?? first.path;
	const branch = `con10er/${slug(stackName)}-${slug(hint) || 'change'}`;
	return {
		message: `${stackName}: ${joinWords(topics.slice(0, 4))}\n\n${bullets.join('\n')}`,
		branch
	};
}
