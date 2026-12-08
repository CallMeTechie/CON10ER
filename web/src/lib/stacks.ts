import { m } from '#lib/i18n.ts';
import type { Tone } from '#lib/containers.ts';
import type { StackOperation, StackStatus } from '#lib/api/client.ts';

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
