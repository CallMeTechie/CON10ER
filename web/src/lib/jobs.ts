/**
 * Jobs, schedules, vulnerability scans and image update checks (M6). Types come from the
 * generated API schema; labels and small helpers live here so the pages stay readable.
 */
import type { components } from './api/schema';
import { api, call } from '#lib/api/client.ts';
import type { Tone } from '#lib/containers.ts';
import { session, type Permission } from '#lib/session.svelte.ts';
import { getLocale, m } from '#lib/i18n.ts';

type Schemas = components['schemas'];
export type Job = Schemas['Job'];
export type JobDetail = Schemas['JobDetail'];
export type JobRun = Schemas['JobRun'];
export type JobStatus = Schemas['JobStatus'];
export type JobTypeInfo = Schemas['JobTypeInfo'];
export type Schedule = Schemas['Schedule'];
export type CronPreview = Schemas['CronPreview'];
export type ScanRun = Schemas['ScanRun'];
export type ScanDetail = Schemas['ScanDetail'];
export type Vulnerability = Schemas['Vulnerability'];
export type Severity = Schemas['VulnerabilitySeverity'];
export type SeverityCounts = Schemas['SeverityCounts'];
export type ImageUpdate = Schemas['ImageUpdate'];

/** Parameters of a job; their shape depends on the job type. */
export type JobTarget = Record<string, unknown>;

export const JOB_STATUSES: JobStatus[] = ['queued', 'running', 'succeeded', 'failed', 'cancelled'];

/** Whether a job may still change (and is worth polling). */
export function jobActive(status: JobStatus | undefined): boolean {
	return status === 'queued' || status === 'running';
}

export function jobStatusLabel(s: JobStatus): string {
	switch (s) {
		case 'queued':
			return m.jobs_status_queued();
		case 'running':
			return m.jobs_status_running();
		case 'succeeded':
			return m.jobs_status_succeeded();
		case 'failed':
			return m.jobs_status_failed();
		case 'cancelled':
			return m.jobs_status_cancelled();
	}
	return s;
}

export function jobStatusTone(s: JobStatus): Tone {
	switch (s) {
		case 'running':
			return 'info';
		case 'succeeded':
			return 'ok';
		case 'failed':
			return 'error';
		case 'cancelled':
			return 'warn';
		default:
			return 'neutral';
	}
}

export function jobTypeLabel(type: string): string {
	switch (type) {
		case 'scan':
			return m.jobs_type_scan();
		case 'image_update_check':
			return m.jobs_type_image_update_check();
		case 'system_prune':
			return m.jobs_type_system_prune();
		case 'git_sync':
			return m.jobs_type_git_sync();
		case 'stack_update':
			return m.jobs_type_stack_update();
		case 'container_exec':
			return m.jobs_type_container_exec();
	}
	return type;
}

/** Translated description of a job type; unknown types use the server's (German) text. */
export function jobTypeDescription(info: Pick<JobTypeInfo, 'name' | 'description'>): string {
	switch (info.name) {
		case 'scan':
			return m.jobs_type_scan_desc();
		case 'image_update_check':
			return m.jobs_type_image_update_check_desc();
		case 'system_prune':
			return m.jobs_type_system_prune_desc();
		case 'git_sync':
			return m.jobs_type_git_sync_desc();
		case 'stack_update':
			return m.jobs_type_stack_update_desc();
		case 'container_exec':
			return m.jobs_type_container_exec_desc();
	}
	return info.description;
}

/**
 * Permissions a job type always needs besides `job:manage`. Entries with a note in
 * parentheses (e.g. `image:manage (images)`) depend on the target and are left out.
 */
export function requiredPermissions(info: JobTypeInfo): Permission[] {
	return info.permissions.filter((p) => !p.includes(' ')).map((p) => p as Permission);
}

/** Whether the user may start jobs of this type on the environment. */
export function canStartJobType(info: JobTypeInfo, envId: string): boolean {
	return (
		session.canEnv('job:manage', envId) &&
		requiredPermissions(info).every((p) => session.canEnv(p, envId))
	);
}

/** Who started a job, for display. */
export function jobActorLabel(j: Pick<Job, 'createdBy' | 'actorType'>): string {
	if (j.createdBy === 'scheduler') return m.jobs_actor_scheduler();
	if (j.createdBy === 'scan-after-deploy') return m.jobs_actor_scan_after_deploy();
	if (j.actorType === 'system') return j.createdBy || m.jobs_actor_system();
	return j.createdBy;
}

/** Seconds between two timestamps (end defaults to now), or undefined. */
function seconds(start: string | undefined, end: string | undefined): number | undefined {
	if (!start) return undefined;
	const s = new Date(start).getTime();
	const e = end ? new Date(end).getTime() : Date.now();
	if (Number.isNaN(s) || Number.isNaN(e)) return undefined;
	return Math.max(0, Math.round((e - s) / 1000));
}

export function formatSeconds(s: number | undefined): string {
	if (s == null) return '–';
	if (s < 60) return m.duration_seconds({ seconds: s });
	if (s < 3600)
		return m.duration_minutes({
			minutes: Math.floor(s / 60),
			seconds: String(s % 60).padStart(2, '0')
		});
	return m.jobs_duration_hours({
		hours: Math.floor(s / 3600),
		minutes: String(Math.floor((s % 3600) / 60)).padStart(2, '0')
	});
}

/** Run time of a job or attempt; running ones count up to now. */
export function runDuration(r: { startedAt?: string; finishedAt?: string }): string {
	return formatSeconds(seconds(r.startedAt, r.finishedAt));
}

function str(v: unknown): string {
	return typeof v === 'string' ? v : '';
}

/**
 * Short human-readable description of a job target. `stackName` resolves stack IDs when
 * the caller knows them.
 */
export function targetSummary(
	type: string,
	target: JobTarget | undefined,
	stackName?: (id: string) => string | undefined
): string {
	const t = target ?? {};
	const stack = (id: string) => (id ? (stackName?.(id) ?? id.slice(0, 8)) : '');
	switch (type) {
		case 'scan': {
			if (t.allImages) return m.jobs_target_all_images();
			const images = [str(t.image), ...(Array.isArray(t.images) ? t.images.map(str) : [])].filter(
				Boolean
			);
			return images.join(', ');
		}
		case 'image_update_check':
			return str(t.stackId)
				? m.jobs_target_stack({ name: stack(str(t.stackId)) })
				: m.jobs_target_all_containers();
		case 'system_prune': {
			const parts: string[] = [];
			if (t.containers) parts.push(m.jobs_prune_containers());
			if (t.images) parts.push(t.allImages ? m.jobs_prune_all_images() : m.jobs_prune_images());
			if (t.networks) parts.push(m.jobs_prune_networks());
			if (t.volumes) parts.push(m.jobs_prune_volumes());
			return parts.join(', ');
		}
		case 'git_sync':
		case 'stack_update':
			return m.jobs_target_stack({ name: stack(str(t.stackId)) });
		case 'container_exec': {
			const cmd = Array.isArray(t.cmd) ? t.cmd.map(str).join(' ') : '';
			return `${str(t.container)}: ${cmd}`;
		}
	}
	const keys = Object.keys(t);
	return keys.length ? JSON.stringify(t) : '';
}

/** Polls a job until it is finished; resolves with the final job. */
export async function waitForJob(
	jobId: string,
	opts: { signal?: AbortSignal; intervalMs?: number } = {}
): Promise<Job> {
	const interval = opts.intervalMs ?? 1500;
	for (;;) {
		const d = await call(api.GET('/jobs/{jobId}', { params: { path: { jobId } } }));
		if (!jobActive(d.job.status) || opts.signal?.aborted) return d.job;
		await new Promise((resolve) => setTimeout(resolve, interval));
	}
}

export function jobHref(id: string): string {
	return `/jobs/${encodeURIComponent(id)}`;
}

// ---- Schedules ----

/** Time zone of the browser, falling back to UTC. */
export function browserTimeZone(): string {
	try {
		return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
	} catch {
		return 'UTC';
	}
}

/** IANA time zones the browser knows, with UTC first. */
export function timeZones(): string[] {
	let list: string[] = [];
	try {
		list = Intl.supportedValuesOf('timeZone');
	} catch {
		list = [];
	}
	return ['UTC', ...list.filter((z) => z !== 'UTC')];
}

/** Date and time in a given time zone, e.g. for the next runs of a schedule. */
export function formatInZone(value: string | undefined | null, timeZone: string): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	try {
		return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
			weekday: 'short',
			year: 'numeric',
			month: '2-digit',
			day: '2-digit',
			hour: '2-digit',
			minute: '2-digit',
			timeZone,
			timeZoneName: 'short'
		}).format(d);
	} catch {
		return d.toISOString();
	}
}

export interface CronPreset {
	cron: string;
	label: () => string;
}

export const CRON_PRESETS: CronPreset[] = [
	{ cron: '0 * * * *', label: m.schedules_preset_hourly },
	{ cron: '0 3 * * *', label: m.schedules_preset_daily },
	{ cron: '0 4 * * 0', label: m.schedules_preset_weekly },
	{ cron: '0 4 1 * *', label: m.schedules_preset_monthly }
];

// ---- Scans ----

/** Severities from most to least severe. */
export const SEVERITIES: Severity[] = [
	'critical',
	'high',
	'medium',
	'low',
	'negligible',
	'unknown'
];

export function severityLabel(s: Severity): string {
	switch (s) {
		case 'critical':
			return m.scans_sev_critical();
		case 'high':
			return m.scans_sev_high();
		case 'medium':
			return m.scans_sev_medium();
		case 'low':
			return m.scans_sev_low();
		case 'negligible':
			return m.scans_sev_negligible();
		default:
			return m.scans_sev_unknown();
	}
}

export function severityTone(s: Severity): Tone {
	switch (s) {
		case 'critical':
		case 'high':
			return 'error';
		case 'medium':
			return 'warn';
		case 'low':
			return 'info';
		default:
			return 'neutral';
	}
}

/** Most severe level with findings, or undefined for a clean result. */
export function worstSeverity(c: SeverityCounts): Severity | undefined {
	return SEVERITIES.find((s) => c[s] > 0);
}

export function scannerLabel(s: string | undefined): string {
	if (s === 'grype') return 'Grype';
	if (s === 'trivy') return 'Trivy';
	return m.scans_scanner_default();
}

export function scanStatusLabel(s: ScanRun['status']): string {
	switch (s) {
		case 'running':
			return m.jobs_status_running();
		case 'succeeded':
			return m.scans_status_succeeded();
		default:
			return m.jobs_status_failed();
	}
}

export function scanStatusTone(s: ScanRun['status']): Tone {
	return s === 'running' ? 'info' : s === 'succeeded' ? 'ok' : 'error';
}

export function scanHref(id: string): string {
	return `/scans/${encodeURIComponent(id)}`;
}

/** Only http(s) links from scanner output are shown as links. */
export function safeUrl(u: string | undefined): string | undefined {
	if (!u) return undefined;
	try {
		const url = new URL(u);
		return url.protocol === 'https:' || url.protocol === 'http:' ? url.href : undefined;
	} catch {
		return undefined;
	}
}

// ---- Image updates ----

/**
 * Normalises an image reference the way the server does (docker.io/library/nginx:latest),
 * so container images can be matched with update check results.
 */
export function normalizeImageRef(ref: string): string {
	let r = ref.trim();
	let digest = '';
	const at = r.indexOf('@');
	if (at >= 0) {
		digest = r.slice(at);
		r = r.slice(0, at);
	}
	let tag = '';
	const slash = r.lastIndexOf('/');
	const colon = r.lastIndexOf(':');
	if (colon > slash) {
		tag = r.slice(colon + 1);
		r = r.slice(0, colon);
	}
	const parts = r.split('/');
	let registry = 'docker.io';
	const first = parts[0] ?? '';
	if (parts.length > 1 && (first.includes('.') || first.includes(':') || first === 'localhost')) {
		registry = first.toLowerCase();
		parts.shift();
	}
	if (registry === 'index.docker.io' || registry === 'registry-1.docker.io') registry = 'docker.io';
	if (registry === 'docker.io' && parts.length === 1) parts.unshift('library');
	if (!tag && !digest) tag = 'latest';
	return `${registry}/${parts.join('/')}${tag ? `:${tag}` : ''}${digest}`;
}

export function imageUpdateLabel(s: ImageUpdate['status']): string {
	switch (s) {
		case 'update-available':
			return m.imgupd_status_available();
		case 'up-to-date':
			return m.imgupd_status_current();
		case 'pinned':
			return m.imgupd_status_pinned();
		case 'error':
			return m.imgupd_status_error();
		default:
			return m.imgupd_status_unknown();
	}
}

export function imageUpdateTone(s: ImageUpdate['status']): Tone {
	switch (s) {
		case 'update-available':
			return 'warn';
		case 'up-to-date':
			return 'ok';
		case 'error':
			return 'error';
		default:
			return 'neutral';
	}
}

/** Looks up the update check result for an image by reference or image ID. */
export function findImageUpdate(
	list: ImageUpdate[] | undefined,
	refs: string[],
	imageId?: string
): ImageUpdate | undefined {
	if (!list?.length) return undefined;
	const wanted = new Set(refs.map(normalizeImageRef));
	return (
		list.find((u) => wanted.has(u.image)) ??
		(imageId ? list.find((u) => u.imageId === imageId) : undefined)
	);
}
