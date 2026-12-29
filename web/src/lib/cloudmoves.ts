/**
 * Moves of stacks between cloud hosts (operator only): the server names steps and reasons by
 * code, this file says them in the language of the interface.
 */
import type { components } from '#lib/api/schema.d.ts';
import { m } from '#lib/i18n.ts';

type S = components['schemas'];
export type CloudMove = S['CloudMove'];
export type CloudMoveItem = S['CloudMoveItem'];
export type CloudHostStacks = S['CloudHostStacks'];
export type CloudLeftover = S['CloudLeftover'];
export type CloudMoveKind = S['CloudMoveKind'];

const REASONS: Record<string, () => string> = {
	busy: m.cloud_mv_r_busy,
	no_place: m.cloud_mv_r_no_place,
	no_disk: m.cloud_mv_r_no_disk,
	other_cpu: m.cloud_mv_r_other_cpu,
	names_taken: m.cloud_mv_r_names_taken,
	source_offline: m.cloud_mv_r_source_offline,
	target_offline: m.cloud_mv_r_target_offline,
	source_back: m.cloud_mv_r_source_back,
	image: m.cloud_mv_r_image,
	file: m.cloud_mv_r_file,
	create: m.cloud_mv_r_create,
	stop: m.cloud_mv_r_stop,
	copy: m.cloud_mv_r_copy,
	compare: m.cloud_mv_r_compare,
	not_ready: m.cloud_mv_r_not_ready,
	backup: m.cloud_mv_r_backup,
	no_backup: m.cloud_mv_r_no_backup,
	changed: m.cloud_mv_r_changed,
	gone: m.cloud_mv_r_gone,
	canceled: m.cloud_mv_r_canceled,
	interrupted: m.cloud_mv_r_interrupted,
	failed: m.cloud_mv_r_failed
};

/** Why an item did not move. */
export function moveReason(i: CloudMoveItem): string {
	return REASONS[i.code ?? '']?.() ?? i.message ?? '';
}

/** Whether a move has not come to its end. */
export const moveRuns = (v: CloudMove): boolean => !v.finishedAt;

export function moveTitle(v: CloudMove): string {
	const host = { host: v.hostName };
	if (moveRuns(v)) {
		if (v.kind === 'stack') return m.cloud_mv_t_stack(host);
		return v.kind === 'host' ? m.cloud_mv_t_host(host) : m.cloud_mv_t_lost(host);
	}
	if (v.status === 'canceled') return m.cloud_mv_e_canceled(host);
	if (v.items.every((i) => i.state === 'failed')) return m.cloud_mv_e_none(host);
	if (v.kind === 'stack') return m.cloud_mv_e_stack(host);
	return v.kind === 'host' ? m.cloud_mv_e_host(host) : m.cloud_mv_e_lost(host);
}

/** What happens right now, in one line. */
export function moveStep(v: CloudMove): string {
	const i = v.items.find((x) => x.state === 'moving' || x.state === 'returning');
	if (!i) return m.cloud_mv_p_wait();
	const what = i.label;
	switch (i.phase) {
		case 'stop':
			return i.percent == null
				? m.cloud_mv_p_stop({ what })
				: m.cloud_mv_p_percent({ what, percent: i.percent });
		case 'start':
			return m.cloud_mv_p_start({ what, host: i.targetName ?? '' });
		case 'undo':
			return m.cloud_mv_p_undo({ what });
		default:
			return v.kind === 'lost' ? m.cloud_mv_p_rebuild({ what }) : m.cloud_mv_p_prepare({ what });
	}
}
