/**
 * Turns the stored chat messages into what the chat page shows: user bubbles and
 * assistant turns made of text, groups of read tool calls and proposed plans.
 */
import type { components } from './api/schema';
import { getLocale, m } from '#lib/i18n.ts';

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

export type Segment =
	| { kind: 'text'; text: string }
	| { kind: 'tools'; calls: ToolCall[] }
	| { kind: 'plan'; approvalId: string };

export type Turn =
	| { kind: 'user'; key: string; text: string }
	| { kind: 'assistant'; key: string; segments: Segment[] };

/** Groups the messages into turns; tool results are folded into their calls. */
export function buildTurns(messages: ChatMessage[]): Turn[] {
	const turns: Turn[] = [];
	const calls = new Map<string, ToolCall>();
	const plans = new Map<string, string>(); // tool use id -> approval id
	// First pass: results by tool use id.
	for (const msg of messages) {
		for (const b of msg.blocks) {
			if (b.type !== 'tool_result' || !b.toolUseId) continue;
			if (b.approvalId) plans.set(b.toolUseId, b.approvalId);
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
	// Explanations read better before the tool calls they are based on.
	for (const t of turns) {
		if (t.kind !== 'assistant') continue;
		const s = t.segments;
		for (let i = 0; i < s.length - 1; i++) {
			const a = s[i];
			const b = s[i + 1];
			if (a?.kind === 'tools' && b?.kind === 'text') {
				s[i] = b;
				s[i + 1] = a;
				i++;
			}
		}
	}
	return turns;
}

export type TextBlock = { kind: 'p'; text: string } | { kind: 'ol'; items: string[] };

/**
 * Splits a chat text into paragraphs and numbered lists ("1. …" lines); a
 * list item may continue on the following lines until the next number.
 */
export function textBlocks(text: string): TextBlock[] {
	const blocks: TextBlock[] = [];
	let para: string[] = [];
	let list: string[] | null = null;
	const flushPara = () => {
		const t = para.join('\n').trim();
		if (t) blocks.push({ kind: 'p', text: t });
		para = [];
	};
	const flushList = () => {
		if (list?.length) blocks.push({ kind: 'ol', items: list });
		list = null;
	};
	for (const line of text.split('\n')) {
		const item = /^\s*\d+[.)]\s+(.*)$/.exec(line);
		if (item) {
			flushPara();
			list ??= [];
			list.push(item[1] ?? '');
		} else if (list && line.trim() && /^\s/.test(line)) {
			list[list.length - 1] += ' ' + line.trim();
		} else if (!line.trim()) {
			flushList();
			flushPara();
		} else {
			flushList();
			para.push(line);
		}
	}
	flushList();
	flushPara();
	return blocks;
}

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
			return by
				? m.asst_act_plan_executed_by({ title: name, by })
				: m.asst_act_plan_executed({ title: name });
		}
		case 'approval.cancel':
			return m.asst_act_plan_cancelled({ title: name });
		case 'approval.expire':
			return m.asst_act_plan_expired({ title: name });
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
