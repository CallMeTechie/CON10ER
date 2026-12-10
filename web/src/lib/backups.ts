/**
 * Backups with restic (M7). Types come from the generated API schema; helpers format
 * repositories, retention rules and snapshots for the Backups page.
 */
import type { components } from './api/schema';
import type { Tone } from '#lib/containers.ts';
import { formatBytes, getLocale, m } from '#lib/i18n.ts';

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
export type BackupUsage = Schemas['BackupUsage'];
export type BackupOverview = Schemas['BackupOverview'];
export type BackupDatabaseRestore = Schemas['BackupDatabaseRestore'];
export type BackupDatabaseRestoreVariant = Schemas['BackupDatabaseRestoreVariant'];
export type BackupBindMount = Schemas['BackupBindMount'];
export type BackupHostKey = Schemas['BackupHostKey'];
export type BackupHostKeyScan = Schemas['BackupHostKeyScan'];

export const repositoryKinds: BackupRepositoryKind[] = ['local', 'sftp', 's3', 'b2', 'rest'];

/** Secret fields per kind; they are write-only. */
export const secretFieldsByKind: Record<BackupRepositoryKind, (keyof BackupRepositoryConfig)[]> = {
	local: ['password'],
	sftp: ['password'],
	s3: ['password', 'secretAccessKey'],
	b2: ['password', 'accountKey'],
	rest: ['password', 'restPassword']
};

export function kindLabel(kind: BackupRepositoryKind): string {
	switch (kind) {
		case 'local':
			return m.backup_kind_local();
		case 'sftp':
			return m.bkp2_kind_sftp();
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
		case 'sftp':
			return `${c.user ? c.user + '@' : ''}${c.host ?? ''}:${c.port ?? 22}`;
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
		case 'skipped':
			return { tone: 'warn', label: m.bkp2_status_skipped() };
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
		case 'backup_usage':
			return m.bkp2_job_usage();
	}
	return type;
}

/** Short kind label for badges (shown upper case). */
export function kindShort(kind: BackupRepositoryKind): string {
	switch (kind) {
		case 'local':
			return m.bkp2_kind_short_local();
		case 'sftp':
			return 'SFTP';
		case 's3':
			return 'S3';
		case 'b2':
			return 'B2';
		case 'rest':
			return 'REST';
	}
}

function sameDay(a: Date, b: Date): boolean {
	return (
		a.getFullYear() === b.getFullYear() &&
		a.getMonth() === b.getMonth() &&
		a.getDate() === b.getDate()
	);
}

/** "heute 02:30", "gestern 05:10" or "08.12.2026, 02:30". */
export function formatWhen(value: string | undefined | null): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	const tag = getLocale() === 'en' ? 'en-GB' : 'de-DE';
	const time = new Intl.DateTimeFormat(tag, { hour: '2-digit', minute: '2-digit' }).format(d);
	const now = new Date();
	const yesterday = new Date(now.getTime() - 86_400_000);
	if (sameDay(d, now)) return m.bkp2_today_at({ time });
	if (sameDay(d, yesterday)) return m.bkp2_yesterday_at({ time });
	return formatStamp(value);
}

/** "10.12.2026, 02:30". */
export function formatStamp(value: string): string {
	const tag = getLocale() === 'en' ? 'en-GB' : 'de-DE';
	return new Intl.DateTimeFormat(tag, {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric',
		hour: '2-digit',
		minute: '2-digit'
	}).format(new Date(value));
}

/** "14 s", "2 min 11 s", "1 h 5 min". */
export function formatDuration(seconds: number | undefined | null): string {
	if (seconds == null || seconds < 0) return '';
	const s = Math.round(seconds);
	if (s < 60) return `${s} s`;
	if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
	return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

/** Schema version as the migration files name it (00031). */
export function schemaLabel(v: number | undefined | null): string {
	return v ? String(v).padStart(5, '0') : '–';
}

export interface UsageView {
	text: string;
	percent: number | undefined;
	tone: 'normal' | 'high' | 'muted';
}

/** Usage line of a target: "412 GB von 1 TB · 41 %", "212 GB · 1,6 TB frei" or "48 MB". */
export function usageView(u: BackupUsage | undefined, offline = false): UsageView | undefined {
	if (!u || u.usedBytes == null) return undefined;
	const used = u.usedBytes;
	if (u.totalBytes && u.totalBytes > 0) {
		const pct = Math.min(100, Math.round((used / u.totalBytes) * 100));
		const total = formatBytes(u.totalBytes);
		return {
			text: u.totalIsQuota
				? m.bkp2_usage_of_quota({ used: formatBytes(used), total, percent: pct })
				: m.bkp2_usage_of({ used: formatBytes(used), total, percent: pct }),
			percent: pct,
			tone: offline ? 'muted' : pct > 80 ? 'high' : 'normal'
		};
	}
	if (u.freeBytes != null) {
		const pct = Math.round((used / Math.max(1, used + u.freeBytes)) * 100);
		return {
			text: m.bkp2_usage_free({ used: formatBytes(used), free: formatBytes(u.freeBytes) }),
			percent: pct,
			tone: offline ? 'muted' : 'normal'
		};
	}
	return { text: formatBytes(used), percent: undefined, tone: offline ? 'muted' : 'normal' };
}
