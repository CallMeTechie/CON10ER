/**
 * Backups with restic (M7). Types come from the generated API schema; helpers format
 * repositories, retention rules and snapshots for the Backups page.
 */
import type { components } from './api/schema';
import type { Tone } from '#lib/containers.ts';
import { m } from '#lib/i18n.ts';

type Schemas = components['schemas'];
export type BackupRepository = Schemas['BackupRepository'];
export type BackupRepositoryKind = Schemas['BackupRepositoryKind'];
export type BackupRepositoryConfig = Schemas['BackupRepositoryConfig'];
export type BackupRepositoryTestResult = Schemas['BackupRepositoryTestResult'];
export type BackupRepositoryStats = Schemas['BackupRepositoryStats'];
export type BackupPolicy = Schemas['BackupPolicy'];
export type BackupPolicyRequest = Schemas['BackupPolicyRequest'];
export type BackupSource = Schemas['BackupSource'];
export type BackupHook = Schemas['BackupHook'];
export type BackupRetention = Schemas['BackupRetention'];
export type BackupSnapshot = Schemas['BackupSnapshot'];
export type BackupSnapshotEntry = Schemas['BackupSnapshotEntry'];
export type Job = Schemas['Job'];

export const repositoryKinds: BackupRepositoryKind[] = ['local', 's3', 'b2', 'rest'];

/** Secret fields per kind; they are write-only. */
export const secretFieldsByKind: Record<BackupRepositoryKind, (keyof BackupRepositoryConfig)[]> = {
	local: ['password'],
	s3: ['password', 'secretAccessKey'],
	b2: ['password', 'accountKey'],
	rest: ['password', 'restPassword']
};

export function kindLabel(kind: BackupRepositoryKind): string {
	switch (kind) {
		case 'local':
			return m.backup_kind_local();
		case 's3':
			return m.backup_kind_s3();
		case 'b2':
			return m.backup_kind_b2();
		case 'rest':
			return m.backup_kind_rest();
	}
}

/** Short description of where a repository lives (never contains secrets). */
export function repositoryLocation(r: Pick<BackupRepository, 'kind' | 'config'>): string {
	const c = r.config;
	switch (r.kind) {
		case 'local':
			return c.path ?? '';
		case 's3':
			return `${c.endpoint ?? ''}/${c.bucket ?? ''}${c.prefix ? '/' + c.prefix : ''}`;
		case 'b2':
			return `b2:${c.bucket ?? ''}${c.prefix ? ':' + c.prefix : ''}`;
		case 'rest':
			return c.restUrl ?? '';
	}
}

export interface RepositoryStatus {
	tone: Tone;
	label: string;
}

export function repositoryStatus(r: BackupRepository): RepositoryStatus {
	if (r.lastCheckStatus === 'error') return { tone: 'error', label: m.backup_status_error() };
	if (!r.initializedAt) return { tone: 'warn', label: m.backup_status_uninitialized() };
	return { tone: 'ok', label: m.backup_status_ready() };
}

export function policyStatus(p: BackupPolicy): RepositoryStatus {
	switch (p.lastStatus) {
		case 'succeeded':
			return { tone: 'ok', label: m.backup_policy_status_succeeded() };
		case 'failed':
			return { tone: 'error', label: m.backup_policy_status_failed() };
		default:
			return { tone: 'neutral', label: m.backup_policy_status_never() };
	}
}

type CountKey =
	'keepLast' | 'keepHourly' | 'keepDaily' | 'keepWeekly' | 'keepMonthly' | 'keepYearly';

/** Count fields of a retention rule with their phrase, in restic's order. */
export const retentionCounts: [CountKey, (n: number) => string][] = [
	['keepLast', (n) => m.backup_keep_last({ count: n })],
	['keepHourly', (n) => m.backup_keep_hourly({ count: n })],
	['keepDaily', (n) => m.backup_keep_daily({ count: n })],
	['keepWeekly', (n) => m.backup_keep_weekly({ count: n })],
	['keepMonthly', (n) => m.backup_keep_monthly({ count: n })],
	['keepYearly', (n) => m.backup_keep_yearly({ count: n })]
];

/** Plain-language description of a retention rule, e.g. "the last 3, 7 daily and 4 weekly". */
export function describeRetention(r: BackupRetention | undefined | null): string {
	if (!r) return m.backup_retention_keep_all();
	const parts: string[] = [];
	for (const [key, phrase] of retentionCounts) {
		const v = r[key];
		if (typeof v === 'number' && v > 0) parts.push(phrase(v));
	}
	if (r.keepWithin) parts.push(m.backup_keep_within({ duration: r.keepWithin }));
	if (!parts.length) return m.backup_retention_keep_all();
	const list =
		parts.length === 1
			? parts[0]!
			: parts.slice(0, -1).join(', ') + ' ' + m.backup_and() + ' ' + parts[parts.length - 1];
	return m.backup_retention_keeps({ list });
}

/** Whether a retention rule keeps anything at all (an empty rule would mean "keep all"). */
export function hasRetention(r: BackupRetention | undefined | null): boolean {
	if (!r) return false;
	return retentionCounts.some(([key]) => (r[key] ?? 0) > 0) || !!r.keepWithin;
}

/** Volume a snapshot path belongs to (`/data/<volume>`), if any. */
export function volumeOfPath(p: string): string | undefined {
	const match = /^\/data\/([^/]+)/.exec(p);
	return match?.[1];
}

/** Valid Docker volume name (same rule as the server). */
export function validVolumeName(name: string): boolean {
	return /^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$/.test(name);
}

export function jobStatusTone(status: Job['status']): Tone {
	switch (status) {
		case 'succeeded':
			return 'ok';
		case 'failed':
			return 'error';
		case 'running':
			return 'info';
		case 'cancelled':
			return 'neutral';
		default:
			return 'warn';
	}
}

export function jobStatusLabel(status: Job['status']): string {
	switch (status) {
		case 'queued':
			return m.backup_job_status_queued();
		case 'running':
			return m.backup_job_status_running();
		case 'succeeded':
			return m.backup_job_status_succeeded();
		case 'failed':
			return m.backup_job_status_failed();
		case 'cancelled':
			return m.backup_job_status_cancelled();
	}
}

export function jobTypeLabel(type: string): string {
	switch (type) {
		case 'backup':
			return m.backup_job_backup();
		case 'backup_check':
			return m.backup_job_check();
		case 'backup_prune':
			return m.backup_job_prune();
		case 'backup_restore':
			return m.backup_job_restore();
	}
	return type;
}
