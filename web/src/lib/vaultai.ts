/**
 * Tresor für KI (0.5.0): helpers for plans and tool calls of the assistant that use a
 * vault entry (GitHub tools). Values never reach the browser: plans name the entry and
 * the target host, CON10ER sets the value server-side.
 */
import type { components } from '#lib/api/schema.d.ts';
import type { ToolCall } from '#lib/assistantchat.ts';
import { m } from '#lib/i18n.ts';

type S = components['schemas'];
type ApprovalRequest = S['ApprovalRequest'];
type PlanStep = S['PlanStep'];
export type ConversationVaultEntry = S['ConversationVaultEntry'];
export type ApprovalVaultEntry = S['ApprovalVaultEntry'];

export const GITHUB_TOOLS = ['github.repo.read', 'github.file.read', 'github.pull_request.create'];

/** Plans whose steps use the Tresor get the vault cards. */
export function isVaultPlan(a: ApprovalRequest | undefined): boolean {
	return !!a?.vault?.length || !!a?.steps.some((s) => s.vault);
}

export interface DiffLine {
	kind: 'add' | 'del';
	text: string;
}

export interface FileChange {
	path: string;
	/** First changed line (new file numbering); 0 for a new file. */
	line: number;
	lines: DiffLine[];
	more: number;
	isNew: boolean;
}

/** The changed lines of a unified diff (without context), at most max lines. */
export function changedLines(
	path: string,
	diff: string | undefined,
	isNew: boolean,
	max = 12
): FileChange {
	const out: FileChange = { path, line: 0, lines: [], more: 0, isNew };
	let newLine = 0;
	for (const raw of (diff ?? '').split('\n')) {
		if (raw.startsWith('+++') || raw.startsWith('---')) continue;
		const hunk = /^@@ -\d+(?:,\d+)? \+(\d+)/.exec(raw);
		if (hunk) {
			newLine = Number(hunk[1]);
			continue;
		}
		if (raw.startsWith('+') || raw.startsWith('-')) {
			if (!out.line && !isNew) out.line = newLine;
			if (out.lines.length < max) {
				out.lines.push({ kind: raw.startsWith('+') ? 'add' : 'del', text: raw });
			} else out.more++;
			if (raw.startsWith('+')) newLine++;
		} else if (raw.startsWith(' ')) newLine++;
	}
	return out;
}

export interface GithubPlan {
	repo: string;
	branch: string;
	base: string;
	entryId: string;
	entryName: string;
	target: string;
	files: FileChange[];
	/** Result of the pull request step once it ran. */
	pr?: { number: number; url: string; state: string; changedFiles: number };
}

/** What a pull request plan does, read from its steps. */
export function githubPlan(a: ApprovalRequest): GithubPlan | undefined {
	const first = a.steps.find((s) => s.vault);
	if (!first?.vault) return undefined;
	const v = first.vault;
	const plan: GithubPlan = {
		repo: v.repo ?? '',
		branch: v.branch ?? '',
		base: v.base ?? '',
		entryId: v.entryId,
		entryName: v.entryName,
		target: v.target,
		files: []
	};
	for (const s of a.steps) {
		if (s.tool === 'github.file.update') {
			const args = s.arguments as { path?: string; blobSha?: string };
			plan.files.push(changedLines(args.path ?? '', s.diff, !args.blobSha));
		}
		if (s.tool === 'github.pull_request.open' && s.result && typeof s.result === 'object') {
			const r = s.result as {
				number?: number;
				url?: string;
				state?: string;
				changedFiles?: number;
			};
			if (r.number && r.url)
				plan.pr = {
					number: r.number,
					url: r.url,
					state: r.state ?? 'open',
					changedFiles: r.changedFiles ?? plan.files.length
				};
		}
	}
	return plan;
}

/** "github.com/CallMeTechie/con10er-shop/pull/12" for a link text. */
export const shortUrl = (url: string) => url.replace(/^https?:\/\//, '');

/** Tresor access a tool result reports (never the value). */
export interface ToolAccess {
	entryId: string;
	entry: string;
	target: string;
	mode: 'read' | 'write';
}

export function toolAccess(c: ToolCall): ToolAccess | undefined {
	if (!c.output || c.isError) return undefined;
	try {
		const out = JSON.parse(c.output) as { access?: ToolAccess };
		return out.access?.entry ? out.access : undefined;
	} catch {
		return undefined;
	}
}

const base = (p: unknown) =>
	String(p ?? '')
		.split('/')
		.pop() ?? '';

/** Short label of a tool call for the chips of the chat. */
export function toolLabel(c: ToolCall): string {
	switch (c.name) {
		case 'github.repo.read':
			return c.input.repo ? m.vai_tool_repo_read() : m.vai_tool_repos();
		case 'github.file.read':
			return m.vai_tool_file_read({ file: base(c.input.path) || '…' });
		case 'github.pull_request.status':
			return m.vai_tool_status({ n: String(c.input.number ?? '?') });
	}
	return c.name;
}

/** "3 Lesezugriffe mit A und B, automatisch erlaubt" – undefined when no call used the Tresor. */
export function readsText(calls: ToolCall[]): { count: number; entries: string[] } | undefined {
	const used = calls.map(toolAccess);
	if (!used.length || used.some((u) => !u)) return undefined;
	return {
		count: calls.length,
		entries: [...new Set(used.map((u) => u!.entry))]
	};
}

/** Whole minutes until iso (at least 0). */
export function minutesLeft(iso: string, now: number): number {
	return Math.max(0, Math.ceil((new Date(iso).getTime() - now) / 60000));
}

/** Names joined with "," and "und"/"and". */
export function joinNames(list: string[]): string {
	if (list.length < 2) return list.join('');
	return list.slice(0, -1).join(', ') + ' ' + m.vai_and() + ' ' + list.at(-1);
}

export type { PlanStep };
