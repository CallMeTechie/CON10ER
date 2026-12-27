/**
 * Turns the stored chat messages into what the chat page shows: user bubbles and
 * assistant turns made of text, groups of read tool calls and proposed plans.
 */
import type { components } from './api/schema';
import { getLocale, m } from '#lib/i18n.ts';
import { api, call } from '#lib/api/client.ts';

type ChatMessage = components['schemas']['ChatMessage'];
type AuditEvent = components['schemas']['AuditEvent'];

export interface ToolCall {
	id: string;
	name: string;
	input: Record<string, unknown>;
	/** Undefined while no result came back (e.g. the turn was cut off). */
	output?: string;
	isError?: boolean;
}

/**
 * A plan of the vendor's assistant in remote support with "Nur ansehen" (0.8.0): shown as a
 * suggestion that nobody can run.
 */
export interface PlanSuggestion {
	title: string;
	reason?: string;
	steps: { number: number; summary: string; risk: string }[];
}

export type Segment =
	| { kind: 'text'; text: string }
	| { kind: 'tools'; calls: ToolCall[] }
	| { kind: 'plan'; approvalId: string }
	| { kind: 'suggestion'; suggestion: PlanSuggestion };

/** Reads the suggestion a tool result carries, if any. */
export function suggestionOf(output: string | undefined): PlanSuggestion | undefined {
	if (!output || !output.startsWith('{')) return undefined;
	try {
		const v = JSON.parse(output) as { suggestion?: PlanSuggestion };
		const sg = v.suggestion;
		return sg && typeof sg.title === 'string' && Array.isArray(sg.steps) ? sg : undefined;
	} catch {
		return undefined;
	}
}

export type Turn =
	| { kind: 'user'; key: string; text: string }
	| { kind: 'assistant'; key: string; segments: Segment[] };

/** Adds messages of a finished turn; those already loaded meanwhile stay once. */
export function mergeMessages(have: ChatMessage[], added: ChatMessage[]): ChatMessage[] {
	const known = new Set(have.map((x) => x.seq));
	return [...have, ...added.filter((x) => !known.has(x.seq))];
}

type Approval = components['schemas']['ApprovalRequest'];

/**
 * Whether a plan ended since the last look. One that ran without asking counts too when it went
 * on after the answer; the server ignores those the assistant already knows the end of.
 */
export function endedNow(before: Approval | undefined, now: Approval): boolean {
	const over = (a: Approval) => a.status === 'executed' || a.status === 'failed';
	return !!before && over(now) && !over(before);
}

/**
 * Asks the assistant to check the result of a plan. The server takes it once per plan and
 * writes the message itself; nothing to show when it was done already or cannot run now.
 */
export async function reportPlanResult(
	conversationId: string,
	planResult: string
): Promise<ChatMessage[]> {
	return call(
		api.POST('/assistant/conversations/{conversationId}/messages', {
			params: { path: { conversationId } },
			body: { text: '', planResult }
		})
	).catch(() => []);
}

/** Groups the messages into turns; tool results are folded into their calls. */
export function buildTurns(messages: ChatMessage[]): Turn[] {
	const turns: Turn[] = [];
	const calls = new Map<string, ToolCall>();
	const plans = new Map<string, string>(); // tool use id -> approval id
	const suggestions = new Map<string, PlanSuggestion>(); // tool use id -> suggestion
	// First pass: results by tool use id.
	for (const msg of messages) {
		for (const b of msg.blocks) {
			if (b.type !== 'tool_result' || !b.toolUseId) continue;
			if (b.approvalId) plans.set(b.toolUseId, b.approvalId);
			const sg = b.isError ? undefined : suggestionOf(b.output);
			if (sg) suggestions.set(b.toolUseId, sg);
			calls.set(b.toolUseId, {
				id: b.toolUseId,
				name: b.toolName ?? '',
				input: {},
				output: b.output,
				isError: b.isError
			});
		}
	}
	let current: Extract<Turn, { kind: 'assistant' }> | undefined;
	const assistantTurn = (seq: number) => {
		if (!current) {
			current = { kind: 'assistant', key: `a${seq}`, segments: [] };
			turns.push(current);
		}
		return current;
	};
	for (const msg of messages) {
		const texts = msg.blocks.filter((b) => b.type === 'text' && b.text?.trim());
		if (msg.role === 'user') {
			// Messages that only carry tool results belong to the running assistant turn.
			if (texts.length === 0) continue;
			current = undefined;
			for (const [i, b] of texts.entries()) {
				turns.push({ kind: 'user', key: `u${msg.seq}-${i}`, text: b.text ?? '' });
			}
			continue;
		}
		const turn = assistantTurn(msg.seq);
		for (const b of msg.blocks) {
			if (b.type === 'text' && b.text?.trim()) {
				turn.segments.push({ kind: 'text', text: b.text });
			} else if (b.type === 'tool_use' && b.toolUseId) {
				const approvalId = plans.get(b.toolUseId);
				if (approvalId) {
					turn.segments.push({ kind: 'plan', approvalId });
					continue;
				}
				const suggestion = suggestions.get(b.toolUseId);
				if (suggestion) {
					turn.segments.push({ kind: 'suggestion', suggestion });
					continue;
				}
				const call: ToolCall = {
					...(calls.get(b.toolUseId) ?? { id: b.toolUseId, name: '' }),
					name: b.toolName ?? '',
					input: b.input ?? {}
				};
				const last = turn.segments.at(-1);
				if (last?.kind === 'tools') last.calls.push(call);
				else turn.segments.push({ kind: 'tools', calls: [call] });
			}
		}
	}
	// Segments stay in the order they happened: first the reads the assistant
	// made, then the answer based on them (as in the 0.2 and 0.3 designs).
	return turns;
}

// Blocks of an answer (paragraphs, lists, tables, code …): see chatmarkdown.ts.
export { textBlocks, type TextBlock } from './chatmarkdown.ts';

export type InlinePart = { kind: 'text' | 'bold' | 'italic' | 'code'; text: string };

/** Minimal Markdown for chat texts: **bold**, *italic* and `code`; everything else stays text. */
export function inlineMarkdown(text: string): InlinePart[] {
	const parts: InlinePart[] = [];
	const re = /\*\*([^*\n]+)\*\*|`([^`\n]+)`|(?<![\w*])\*([^*\s][^*\n]*?)\*(?![\w*])/g;
	let last = 0;
	for (const match of text.matchAll(re)) {
		const at = match.index ?? 0;
		if (at > last) parts.push({ kind: 'text', text: text.slice(last, at) });
		if (match[1] !== undefined) parts.push({ kind: 'bold', text: match[1] });
		else if (match[3] !== undefined) parts.push({ kind: 'italic', text: match[3] });
		else parts.push({ kind: 'code', text: match[2] ?? '' });
		last = at + match[0].length;
	}
	if (last < text.length) parts.push({ kind: 'text', text: text.slice(last) });
	return parts;
}

/**
 * Whether an event belongs in the activity list: a successful change tool call is
 * shown by its approval request already.
 */
export function showActivity(e: AuditEvent): boolean {
	return !(
		e.action === 'assistant.tool.call' &&
		e.outcome === 'success' &&
		e.details?.['category'] !== 'read'
	);
}

/** One line of the activity list for an audit event of the assistant. */
export function activityText(e: AuditEvent): string {
	const name = e.resourceName ?? e.resourceId ?? '';
	const d = e.details ?? {};
	const failed = e.outcome !== 'success';
	switch (e.action) {
		case 'assistant.tool.call':
			if (e.outcome === 'denied') return m.asst_act_tool_denied({ tool: name });
			if (failed) return m.asst_act_tool_failed({ tool: name });
			return d['category'] === 'read'
				? m.asst_act_tool_read({ tool: name })
				: m.asst_act_tool_plan({ tool: name });
		case 'assistant.chat':
			return failed ? m.asst_act_chat_failed() : m.asst_act_chat();
		case 'approval.request':
			return m.asst_act_plan_requested({ title: name });
		case 'approval.execute': {
			const by = Array.isArray(d['approvedBy']) ? (d['approvedBy'] as unknown[]).join(', ') : '';
			if (failed) return m.asst_act_plan_failed({ title: name });
			if (d['autonomous'] === true) return m.asst_act_plan_auto({ title: name });
			return by
				? m.asst_act_plan_executed_by({ title: name, by })
				: m.asst_act_plan_executed({ title: name });
		}
		case 'approval.cancel':
			return m.asst_act_plan_cancelled({ title: name });
		case 'approval.expire':
			return m.asst_act_plan_expired({ title: name });
		case 'vault.entry.use':
			return failed
				? m.vai_act_blocked({ name, reason: String(d['reason'] ?? d['error'] ?? '') })
				: m.vai_act_use({ name, what: String(d['what'] ?? '') });
		default:
			return name ? `${e.action}: ${name}` : e.action;
	}
}

/** "21:04" for today, "gestern"/"yesterday", else a short date. */
export function activityTime(iso: string, now = new Date()): string {
	const d = new Date(iso);
	const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
	const diff = Math.round((day(now) - day(d)) / 86_400_000);
	const tag = getLocale() === 'en' ? 'en-GB' : 'de-DE';
	if (diff === 0) return d.toLocaleTimeString(tag, { hour: '2-digit', minute: '2-digit' });
	if (diff === 1) return m.asst_act_yesterday();
	return d.toLocaleDateString(tag, { day: '2-digit', month: '2-digit' });
}
