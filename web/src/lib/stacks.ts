import { m } from '#lib/i18n.ts';
import type { Tone } from '#lib/containers.ts';
import type { StackOperation, StackPlan, StackStatus } from '#lib/api/client.ts';
import type { components } from './api/schema';

export type StackPlanService = components['schemas']['StackPlanService'];

/** Compose project names: lowercase letters, digits, - and _ (as the server checks). */
export const STACK_NAME_RE = /^[a-z0-9][a-z0-9_-]{0,62}$/;

/** Secret names are variable names, used as ${NAME} in Compose. */
export const SECRET_NAME_RE = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/;

/** Starting point for a new stack. */
export const DEFAULT_COMPOSE = `services:
  app:
    image: nginx:1.27-alpine
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:80"
`;

/** The same for CON10ER Cloud: ports stay inside, visitors come over the address. */
export const CLOUD_COMPOSE = `services:
  app:
    image: nginx:1.27-alpine
    restart: unless-stopped
    expose:
      - "80"
`;

export function stackStatusTone(s: StackStatus): Tone {
	switch (s) {
		case 'running':
			return 'ok';
		case 'partial':
			return 'warn';
		case 'draft':
			return 'info';
		default:
			return 'neutral';
	}
}

export function stackStatusLabel(s: StackStatus): string {
	switch (s) {
		case 'running':
			return m.stack_status_running();
		case 'partial':
			return m.stack_status_partial();
		case 'stopped':
			return m.stack_status_stopped();
		case 'draft':
			return m.stack_status_draft();
		case 'unmanaged':
			return m.stack_status_unmanaged();
	}
}

export function operationKindLabel(kind: StackOperation['kind']): string {
	switch (kind) {
		case 'deploy':
			return m.stack_op_deploy();
		case 'rollback':
			return m.stack_op_rollback();
		case 'down':
			return m.stack_op_down();
		case 'stop':
			return m.stack_op_stop();
		case 'start':
			return m.stack_op_start();
		case 'restart':
			return m.stack_op_restart();
		case 'pull':
			return m.stack_op_pull();
		case 'recreate':
			return m.stk_op_recreate();
		case 'restore':
			return m.backup_job_restore();
	}
}

export function operationStatusTone(status: StackOperation['status']): Tone {
	return status === 'succeeded' ? 'ok' : status === 'failed' ? 'error' : 'info';
}

export function operationStatusLabel(status: StackOperation['status']): string {
	switch (status) {
		case 'running':
			return m.stack_opstatus_running();
		case 'succeeded':
			return m.stack_opstatus_succeeded();
		case 'failed':
			return m.stack_opstatus_failed();
	}
}

/** Duration of an operation as "1:05 min" or "12 s"; undefined while it runs. */
export function operationDuration(op: Pick<StackOperation, 'startedAt' | 'finishedAt'>) {
	if (!op.finishedAt) return undefined;
	const s = Math.max(
		0,
		Math.round((new Date(op.finishedAt).getTime() - new Date(op.startedAt).getTime()) / 1000)
	);
	if (Number.isNaN(s)) return undefined;
	if (s < 60) return m.duration_seconds({ seconds: s });
	return m.duration_minutes({
		minutes: Math.floor(s / 60),
		seconds: String(s % 60).padStart(2, '0')
	});
}

export function stackHref(id: string): string {
	return `/stacks/${encodeURIComponent(id)}`;
}

/** "postgres:16.2" → ["postgres", "16.2"]; a port in the registry host is not a tag. */
function splitImage(image: string): [string, string] {
	const slash = image.lastIndexOf('/');
	const colon = image.lastIndexOf(':');
	if (colon > slash) return [image.slice(0, colon), image.slice(colon + 1)];
	return [image, 'latest'];
}

/** "16.2 → 16.6" for the same repository, else both full names. */
export function imageChange(from: string, to: string): string {
	const [fr, ft] = splitImage(from);
	const [tr, tt] = splitImage(to);
	return fr === tr ? `${ft} → ${tt}` : `${from} → ${to}`;
}

export interface PlanRow {
	key: string;
	kind: StackPlanService['action'];
	names: string[];
	verb: string;
	reason: string;
}

const planOrder: StackPlanService['action'][] = [
	'recreate',
	'create',
	'restart',
	'start',
	'remove'
];

function planReason(s: StackPlanService): string {
	if (s.imageFrom && s.imageTo)
		return m.stk_plan_image({ change: imageChange(s.imageFrom, s.imageTo) });
	if (s.action === 'create') return s.imageTo ?? '';
	if (s.action === 'remove') return m.stk_plan_removed();
	if (s.dependsOn?.length) return m.stk_plan_depends({ names: s.dependsOn.join(', ') });
	if (s.changes.length) {
		const shown = s.changes.slice(0, 3).join(', ');
		return m.stk_plan_changed({ keys: s.changes.length > 3 ? `${shown} …` : shown });
	}
	if (s.action === 'start') return m.stk_plan_not_running();
	return '';
}

/** Rows of "what the deploy does": changed services first, unchanged ones in one row. */
export function planRows(plan: StackPlan): PlanRow[] {
	const services = plan.services ?? [];
	const verbs: Record<StackPlanService['action'], () => string> = {
		recreate: m.stk_plan_recreate,
		create: m.stk_plan_create,
		restart: m.stk_plan_restart,
		start: m.stk_plan_start,
		remove: m.stk_plan_remove,
		unchanged: () => ''
	};
	const rows: PlanRow[] = [];
	for (const action of planOrder) {
		for (const s of services.filter((x) => x.action === action)) {
			rows.push({
				key: s.name,
				kind: action,
				names: [s.name],
				verb: verbs[action](),
				reason: planReason(s)
			});
		}
	}
	const unchanged = services.filter((s) => s.action === 'unchanged').map((s) => s.name);
	if (unchanged.length) {
		rows.push({
			key: '~unchanged',
			kind: 'unchanged',
			names: unchanged,
			verb: '',
			reason: m.stk_plan_unchanged()
		});
	}
	return rows;
}

/** Short explanation of the consequences, if containers are replaced or restarted. */
export function planNote(plan: StackPlan): string | undefined {
	const actions = new Set((plan.services ?? []).map((s) => s.action));
	if (actions.has('recreate') || actions.has('create') || actions.has('remove')) {
		return m.stk_plan_note_replace();
	}
	if (actions.has('restart') || actions.has('start')) return m.stk_plan_note_restart();
	return undefined;
}
