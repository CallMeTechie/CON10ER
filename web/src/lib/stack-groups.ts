// Stack groups (0.8.1): stacks that belong together, shown together in the
// stack and container lists. Only a view: the stacks stay separate.
import { m } from '#lib/i18n.ts';
import type { Tone } from '#lib/containers.ts';
import type { StackSummary } from '#lib/api/client.ts';

/** Key of the rows without a group (collapse state, filter). */
export const NO_GROUP = '-';

/** Longest name the server accepts. */
export const GROUP_NAME_MAX = 64;

type Bucket = 'failed' | 'partial' | 'stopped' | 'draft' | 'running';

/** How a stack counts for the combined state of its group. */
function bucket(s: StackSummary): Bucket {
	if (s.lastOperation?.status === 'failed') return 'failed';
	const n = s.services;
	if (s.status === 'draft') return 'draft';
	if (n.total > 0 && n.running === n.total) return 'running';
	if (n.running > 0) return 'partial';
	return 'stopped';
}

const ORDER: Bucket[] = ['failed', 'partial', 'stopped', 'draft', 'running'];

/** Combined state of the stacks of a group: the worst one wins, with its count. */
export function groupState(stacks: StackSummary[]): { tone: Tone; label: string } {
	const counts = new Map<Bucket, number>();
	for (const s of stacks) counts.set(bucket(s), (counts.get(bucket(s)) ?? 0) + 1);
	const worst = ORDER.find((b) => counts.has(b)) ?? 'running';
	const count = counts.get(worst) ?? 0;
	switch (worst) {
		case 'failed':
			return { tone: 'error', label: m.sg_state_failed({ count }) };
		case 'partial':
			return { tone: 'warn', label: m.sg_state_partial({ count }) };
		case 'stopped':
			return { tone: 'neutral', label: m.sg_state_stopped({ count }) };
		case 'draft':
			return { tone: 'info', label: m.sg_state_draft({ count }) };
		default:
			return { tone: 'ok', label: m.sg_state_running() };
	}
}

export function stackCount(n: number): string {
	return n === 1 ? m.sg_count_one() : m.sg_count({ count: n });
}

function storageKey(userId: string | undefined): string {
	return `c10.stacks.collapsed.${userId ?? 'anon'}`;
}

/** Collapsed groups of the user (group IDs, NO_GROUP for the rest). */
export function readCollapsed(userId: string | undefined): Set<string> {
	try {
		const raw = localStorage.getItem(storageKey(userId));
		const list: unknown = raw ? JSON.parse(raw) : [];
		return new Set(
			Array.isArray(list) ? list.filter((x): x is string => typeof x === 'string') : []
		);
	} catch {
		return new Set();
	}
}

export function writeCollapsed(userId: string | undefined, ids: Set<string>) {
	try {
		localStorage.setItem(storageKey(userId), JSON.stringify([...ids]));
	} catch {
		// Private mode.
	}
}
