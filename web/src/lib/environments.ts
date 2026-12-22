import { m } from '#lib/i18n.ts';
import type { Environment } from '#lib/api/client.ts';
import type { Tone } from '#lib/containers.ts';
import { shownEnvironments, shownId } from '#lib/cloudenv.ts';
import { environmentSelection } from '#lib/shell.svelte.ts';

export function envStatusTone(e: Pick<Environment, 'status'>): Tone {
	switch (e.status) {
		case 'online':
			return 'ok';
		case 'pending':
			return 'info';
		default:
			return 'error';
	}
}

export function envStatusLabel(e: Pick<Environment, 'status'>): string {
	switch (e.status) {
		case 'online':
			return m.env_online();
		case 'pending':
			return m.env_pending();
		default:
			return m.env_offline();
	}
}

export function envKindLabel(e: Pick<Environment, 'kind'>): string {
	switch (e.kind) {
		case 'local':
			return m.env_kind_local();
		case 'socket':
			return m.rt_kind_socket();
		case 'tcp':
			return m.rt_kind_tcp();
		case 'kubernetes':
			return m.k8s_kind();
		case 'cloud':
			return m.cloud_brand();
		default:
			return m.env_kind_agent();
	}
}

/** Share of `used` in `total` as 0–100, or undefined when the total is unknown. */
export function percentOf(used: number, total: number): number | undefined {
	if (!(total > 0)) return undefined;
	return Math.min(100, Math.max(0, (used / total) * 100));
}

/** Tone of a utilisation bar: warn from 80 %, error from 95 %. */
export function usageTone(pct: number | undefined): Tone {
	if (pct == null) return 'neutral';
	if (pct >= 95) return 'error';
	if (pct >= 80) return 'warn';
	return 'ok';
}

/** Days until a certificate expires; negative when it has expired. */
export function daysUntil(value: string | undefined | null): number | undefined {
	if (!value) return undefined;
	const t = new Date(value).getTime();
	if (Number.isNaN(t)) return undefined;
	return Math.floor((t - Date.now()) / 86_400_000);
}

/** Translated reason why a host is not online. */
export function envStatusReason(env: { statusCode?: string; statusMessage?: string }): string {
	switch (env.statusCode) {
		case 'awaiting_enrollment':
			return m.env_reason_awaiting_enrollment();
		case 'agent_disconnected':
			return m.env_reason_agent_disconnected();
		case 'not_connected':
			return m.env_reason_not_connected();
		case 'docker_unreachable':
			return m.env_reason_docker_unreachable();
		case 'cloud_unreachable':
			return m.cloud_err_offline();
	}
	return env.statusMessage ?? '';
}

/**
 * Host selected via `?env=`, else the host chosen in the sidebar (if it is known), else the
 * first online host, else the first one.
 */
export function selectedEnvId(
	environments: Environment[] | undefined,
	param: string | null
): string {
	// A single place in CON10ER Cloud (e.g. from an older link) means the one entry.
	if (param) return shownId(environments, param);
	const wanted = shownId(environments, environmentSelection.id);
	environments = environments && shownEnvironments(environments);
	const chosen = environments?.find((e) => e.id === wanted);
	return (
		(chosen ?? environments?.find((e) => e.status === 'online') ?? environments?.[0])?.id ?? ''
	);
}
