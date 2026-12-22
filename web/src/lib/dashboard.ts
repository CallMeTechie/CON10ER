/**
 * Dashboard: collects counts and the items that need attention from the regular API
 * endpoints. Every request is only made with the matching permission; whatever fails or
 * is not allowed is left out instead of failing the page.
 */
import { isCloud, offers } from '#lib/cloudenv.ts';
import {
	api,
	call,
	type AuditEvent,
	type ContainerSummary,
	type Environment
} from '#lib/api/client.ts';
import type { components } from './api/schema';
import type { BackupPolicy, BackupRepository } from '#lib/backups.ts';
import { isProblem } from '#lib/containers.ts';
import { heldBy } from '#lib/held.ts';
import type { Job, ImageUpdate, ScanRun, Schedule } from '#lib/jobs.ts';
import { session, type Permission } from '#lib/session.svelte.ts';
import { getLocale, m } from '#lib/i18n.ts';

type Schemas = components['schemas'];
export type HostLoadHistory = Schemas['HostLoadHistory'];
export type HostLoadPoint = Schemas['HostLoadPoint'];
export type HostLoadRange = HostLoadHistory['range'];
export type StackGitUpdate = Schemas['StackGitUpdate'];
type StackSummary = Schemas['StackSummary'];

/** CPU or memory usage above this share is drawn as alarm in the chart. */
export const ALARM_PERCENT = 90;

/** Whether the user holds `permission` globally or for the environment. */
const canEnv = (permission: Permission, envId: string) => session.canEnv(permission, envId);

/** Runs a request and turns any failure into `undefined`. */
async function maybe<T>(p: Promise<T>): Promise<T | undefined> {
	try {
		return await p;
	} catch {
		return undefined;
	}
}

export interface HostData {
	env: Environment;
	/** Containers (undefined: not allowed or not reachable). */
	containers?: ContainerSummary[];
	/** Stacks (undefined: not allowed or not reachable). */
	stacks?: StackSummary[];
	scans?: ScanRun[];
	imageUpdates?: ImageUpdate[];
}

export interface BackupData {
	repositories: BackupRepository[];
	policies: BackupPolicy[];
	/** Sum of the data added by all cached snapshots (bytes). */
	storedBytes: number;
	snapshots: number;
}

export interface DashboardData {
	hosts: HostData[];
	gitUpdates?: StackGitUpdate[];
	backups?: BackupData;
	schedules?: Schedule[];
	failedJobs?: Job[];
	approvalsForMe?: number;
	activity?: AuditEvent[];
}

/** Loads everything the dashboard shows. Only `/environments` must succeed. */
export async function loadDashboard(): Promise<DashboardData> {
	const envs = await call(api.GET('/environments'));
	const anyEnv = (p: Permission) => envs.some((e) => canEnv(p, e.id));

	const hostsP = Promise.all(
		envs.map(async (env): Promise<HostData> => {
			if (env.status !== 'online') return { env };
			const path = { params: { path: { envId: env.id } } };
			const [containers, stacks, scans, imageUpdates] = await Promise.all([
				canEnv('container:read', env.id)
					? maybe(call(api.GET('/environments/{envId}/containers', path)))
					: undefined,
				canEnv('stack:read', env.id)
					? maybe(call(api.GET('/environments/{envId}/stacks', path)))
					: undefined,
				canEnv('scan:read', env.id) && offers(env, 'scans')
					? maybe(call(api.GET('/environments/{envId}/scans/latest', path)))
					: undefined,
				canEnv('image:read', env.id)
					? maybe(call(api.GET('/environments/{envId}/image-updates', path)))
					: undefined
			]);
			return { env, containers, stacks, scans, imageUpdates };
		})
	);

	const dayAgo = new Date(Date.now() - 86_400_000).toISOString();
	const [hosts, gitUpdates, backups, schedules, failedJobs, approvals, activity] =
		await Promise.all([
			hostsP,
			anyEnv('stack:read') ? maybe(call(api.GET('/dashboard/stack-updates'))) : undefined,
			session.can('backup:read') || anyEnv('backup:read') ? loadBackups() : undefined,
			anyEnv('job:read') ? maybe(call(api.GET('/schedules'))) : undefined,
			anyEnv('job:read')
				? maybe(
						call(api.GET('/jobs', { params: { query: { status: 'failed', limit: 50 } } })).then(
							(p) => p.items.filter((j) => (j.finishedAt ?? j.createdAt) >= dayAgo)
						)
					)
				: undefined,
			session.canAny(['assistant:use', 'assistant:manage']) || anyEnv('approval:decide')
				? maybe(call(api.GET('/approvals/summary')))
				: undefined,
			session.can('audit:read')
				? maybe(call(api.GET('/audit', { params: { query: { limit: 5 } } })).then((p) => p.items))
				: undefined
		]);
	return {
		hosts,
		gitUpdates,
		backups,
		schedules,
		failedJobs,
		approvalsForMe: approvals?.pendingForMe,
		activity
	};
}

async function loadBackups(): Promise<BackupData | undefined> {
	const [repositories, policies] = await Promise.all([
		maybe(call(api.GET('/backup-repositories'))),
		maybe(call(api.GET('/backup-policies')))
	]);
	if (!repositories) return undefined;
	const lists = await Promise.all(
		repositories.map((r) =>
			maybe(
				call(
					api.GET('/backup-repositories/{repositoryId}/snapshots', {
						params: { path: { repositoryId: r.id }, query: { limit: 1000 } }
					})
				)
			)
		)
	);
	let storedBytes = 0;
	let snapshots = 0;
	for (const l of lists) {
		for (const s of l?.items ?? []) {
			snapshots++;
			storedBytes += s.summary?.dataAdded ?? 0;
		}
	}
	return { repositories, policies: policies ?? [], storedBytes, snapshots };
}

// ---------------------------------------------------------------------------
// Counts for the tiles

export interface ContainerCounts {
	total: number;
	running: number;
	stopped: number;
	failing: number;
}

/** Containers of all hosts: from the container lists where allowed, else the host counts. */
export function containerCounts(hosts: HostData[]): ContainerCounts {
	const c = { total: 0, running: 0, stopped: 0, failing: 0 };
	for (const h of hosts) {
		if (h.containers) {
			const held = heldBy(h.stacks);
			for (const x of h.containers) {
				c.total++;
				if (isProblem(x) && !held(x)) c.failing++;
				else if (x.state === 'running') c.running++;
				else c.stopped++;
			}
		} else if (h.env.containers) {
			c.total += h.env.containers.total;
			c.running += h.env.containers.running;
			c.stopped += h.env.containers.total - h.env.containers.running;
		}
	}
	return c;
}

export interface StackCounts {
	/** Managed stacks. */
	total: number;
	/** Compose projects CON10ER does not manage (e.g. CON10ER itself), counted apart. */
	unmanaged: number;
	updates: number;
	lastDeploy?: { name: string; at: string };
}

/** Managed stacks of all hosts with pending updates (Git or newer images). */
export function stackCounts(hosts: HostData[], updates: StackUpdate[]): StackCounts | undefined {
	if (!hosts.some((h) => h.stacks)) return undefined;
	const out: StackCounts = { total: 0, unmanaged: 0, updates: 0 };
	const withUpdate = new Set(updates.map((u) => u.stackId));
	for (const h of hosts) {
		for (const s of h.stacks ?? []) {
			if (!s.managed) {
				out.unmanaged++;
				continue;
			}
			out.total++;
			if (s.id && withUpdate.has(s.id)) out.updates++;
			if (s.deployedAt && (!out.lastDeploy || s.deployedAt > out.lastDeploy.at)) {
				out.lastDeploy = { name: s.name, at: s.deployedAt };
			}
		}
	}
	return out;
}

export interface StackUpdate {
	stackId: string;
	name: string;
	envId: string;
	git?: StackGitUpdate;
	/** Images of the stack's containers with a newer version in the registry. */
	images: string[];
}

/** Stacks with a newer Git commit or newer images of their containers. */
export function stackUpdates(hosts: HostData[], git: StackGitUpdate[] | undefined): StackUpdate[] {
	const byId = new Map<string, StackUpdate>();
	for (const g of git ?? []) {
		byId.set(g.stackId, {
			stackId: g.stackId,
			name: g.stackName,
			envId: g.environmentId,
			git: g,
			images: []
		});
	}
	for (const h of hosts) {
		const newer = new Set(
			(h.imageUpdates ?? [])
				.filter((u) => u.status === 'update-available')
				.flatMap((u) => [u.image, u.imageId ?? ''])
		);
		if (newer.size === 0 || !h.containers || !h.stacks) continue;
		for (const s of h.stacks) {
			if (!s.managed || !s.id) continue;
			const images = [
				...new Set(
					h.containers
						.filter(
							(c) =>
								c.stack === s.name && (newer.has(c.image) || newer.has(normalizeImage(c.image)))
						)
						.map((c) => c.image)
				)
			];
			if (images.length === 0) continue;
			const u = byId.get(s.id) ?? { stackId: s.id, name: s.name, envId: h.env.id, images: [] };
			u.images = images;
			byId.set(s.id, u);
		}
	}
	return [...byId.values()];
}

/** docker.io/library/nginx:latest for "nginx" – the form the update check reports. */
export function normalizeImage(ref: string): string {
	let name = ref;
	if (!/:[^/]+$/.test(name) && !name.includes('@')) name += ':latest';
	const first = name.split('/')[0] ?? '';
	const hasRegistry =
		name.includes('/') && (first.includes('.') || first.includes(':') || first === 'localhost');
	if (!hasRegistry) name = 'docker.io/' + (name.includes('/') ? name : 'library/' + name);
	return name;
}

export interface HostCounts {
	total: number;
	online: number;
	offline: number;
	pending: number;
	/** The unreachable host seen longest ago. */
	worst?: Environment;
}

export function hostCounts(hosts: HostData[]): HostCounts {
	const own = hosts.filter((h) => !isCloud(h.env));
	const out: HostCounts = { total: own.length, online: 0, offline: 0, pending: 0 };
	for (const { env } of own) {
		if (env.status === 'online') out.online++;
		else if (env.status === 'pending') out.pending++;
		else {
			out.offline++;
			if (!out.worst || (env.lastSeenAt ?? '') < (out.worst.lastSeenAt ?? '')) out.worst = env;
		}
	}
	return out;
}

/** Earliest next run of an enabled backup schedule. */
export function nextBackupRun(schedules: Schedule[] | undefined): string | undefined {
	return (schedules ?? [])
		.filter((s) => s.enabled && s.jobType === 'backup' && s.nextRunAt)
		.map((s) => s.nextRunAt as string)
		.sort()[0];
}

// ---------------------------------------------------------------------------
// Attention items

export type AttentionTone = 'danger' | 'warn' | 'info';

export interface AttentionLink {
	href: string;
	label: string;
}

export interface AttentionItem {
	key: string;
	tone: AttentionTone;
	title: string;
	text: string;
	links: AttentionLink[];
}

const plural = (n: number, one: () => string, other: (p: { count: number }) => string) =>
	n === 1 ? one() : other({ count: n });

/** Builds the list of things that need attention, most urgent first. */
export function attentionItems(data: DashboardData, updates: StackUpdate[]): AttentionItem[] {
	const items: AttentionItem[] = [];
	const envName = (id: string) => data.hosts.find((h) => h.env.id === id)?.env.name ?? id;
	const assistant = session.can('assistant:use');

	// CON10ER Cloud: nothing to do but to know it, however many places are affected.
	if (data.hosts.some(({ env }) => isCloud(env) && env.status !== 'online'))
		items.push({
			key: 'cloud',
			tone: 'warn',
			title: m.cloud_err_offline(),
			text: m.cloud_offline_text(),
			links: []
		});

	// Hosts that are not reachable.
	for (const { env } of data.hosts) {
		if (env.status === 'online' || isCloud(env)) continue;
		const hostLink = { href: `/hosts/${encodeURIComponent(env.id)}`, label: m.dash_open_host() };
		if (env.status === 'pending') {
			items.push({
				key: `host-${env.id}`,
				tone: 'info',
				title: m.dash_att_pending_title({ name: env.name }),
				text: m.dash_att_pending_text(),
				links: [hostLink]
			});
			continue;
		}
		items.push({
			key: `host-${env.id}`,
			tone: 'danger',
			title: m.dash_att_offline_title({ name: env.name }),
			text: env.lastSeenAt
				? m.dash_att_offline_since({ time: formatWhen(env.lastSeenAt) })
				: m.dash_att_offline_never(),
			links: assistant
				? [hostLink, { href: '/assistant', label: m.dash_ask_assistant() }]
				: [hostLink]
		});
	}

	// Containers that crashed or are unhealthy.
	const failing = data.hosts.flatMap((h) => {
		const held = heldBy(h.stacks);
		return (h.containers ?? []).filter((c) => isProblem(c) && !held(c));
	});
	if (failing.length > 0) {
		items.push({
			key: 'containers',
			tone: 'danger',
			title: plural(failing.length, m.dash_att_containers_one, m.dash_att_containers_other),
			text: m.dash_att_containers_text({ names: listNames(failing.map((c) => c.name)) }),
			links: [{ href: '/containers', label: m.dash_open_containers() }]
		});
	}

	// Failed backups.
	for (const p of data.backups?.policies ?? []) {
		if (p.lastStatus !== 'failed') continue;
		items.push({
			key: `backup-${p.id}`,
			tone: 'danger',
			title: m.dash_att_backup_title({ name: p.name }),
			text: p.lastError || m.dash_att_backup_text({ when: formatWhen(p.lastRunAt) }),
			links: [{ href: '/backups', label: m.dash_open_backups() }]
		});
	}

	// Critical and high vulnerabilities of the newest scans.
	const scans = data.hosts.flatMap((h) => h.scans ?? []);
	const critical = scans.reduce((n, s) => n + s.summary.bySeverity.critical, 0);
	const high = scans.reduce((n, s) => n + s.summary.bySeverity.high, 0);
	const rank = (s: ScanRun) => s.summary.bySeverity.critical * 1000 + s.summary.bySeverity.high;
	const affected = scans.filter(
		(s) => (critical > 0 ? s.summary.bySeverity.critical : s.summary.bySeverity.high) > 0
	);
	const worst = [...affected].sort((a, b) => rank(b) - rank(a))[0];
	if (worst) {
		const fixable =
			critical > 0
				? worst.summary.fixableBySeverity.critical
				: worst.summary.fixableBySeverity.high;
		const params = { image: worst.image, host: envName(worst.environmentId), count: fixable };
		let text: string = fixable > 0 ? m.dash_att_cve_fixable(params) : m.dash_att_cve_nofix(params);
		if (affected.length > 1)
			text += ' ' + m.dash_att_cve_more_images({ count: affected.length - 1 });
		const links = [{ href: `/scans/${encodeURIComponent(worst.id)}`, label: m.dash_open_scan() }];
		if (fixable > 0 && canEnv('image:manage', worst.environmentId)) {
			links.push({
				href: `/images?env=${encodeURIComponent(worst.environmentId)}`,
				label: m.dash_update_image()
			});
		}
		items.push({
			key: 'cves',
			tone: 'warn',
			title:
				critical > 0
					? plural(critical, m.dash_att_cve_critical_one, m.dash_att_cve_critical_other)
					: plural(high, m.dash_att_cve_high_one, m.dash_att_cve_high_other),
			text,
			links
		});
	}

	// Failed jobs of the last day (backups are reported above).
	const jobs = (data.failedJobs ?? []).filter((j) => j.type !== 'backup');
	const lastJob = jobs[0];
	if (lastJob) {
		items.push({
			key: 'jobs',
			tone: 'warn',
			title: plural(jobs.length, m.dash_att_jobs_one, m.dash_att_jobs_other),
			text: m.dash_att_jobs_text({
				type: jobTypeName(lastJob.type),
				host: envName(lastJob.environmentId)
			}),
			links: [{ href: '/schedules?tab=jobs&status=failed', label: m.dash_open_jobs() }]
		});
	}

	// Approvals the user may decide.
	if (data.approvalsForMe) {
		items.push({
			key: 'approvals',
			tone: 'info',
			title: plural(data.approvalsForMe, m.dash_att_approvals_one, m.dash_att_approvals_other),
			text: m.dash_att_approvals_text(),
			links: [{ href: '/approvals', label: m.dash_open_approvals() }]
		});
	}

	// Stacks with updates.
	for (const u of updates) {
		const ref = u.git?.ref || m.dash_att_git_default_ref();
		const text = u.git
			? u.git.autoDeploy
				? m.dash_att_git_auto({ ref })
				: m.dash_att_git_waiting({ ref })
			: u.images.length > 1
				? m.dash_att_image_update_more({ image: u.images[0] ?? '', count: u.images.length - 1 })
				: m.dash_att_image_update({ image: u.images[0] ?? '' });
		items.push({
			key: `stack-${u.stackId}`,
			tone: 'info',
			title: m.dash_att_update_title({ name: u.name }),
			text,
			links: [
				{
					href: `/stacks/${encodeURIComponent(u.stackId)}${u.git ? '?tab=git' : ''}`,
					label: m.dash_open_stack()
				}
			]
		});
	}
	const order: Record<AttentionTone, number> = { danger: 0, warn: 1, info: 2 };
	return items.sort((a, b) => order[a.tone] - order[b.tone]);
}

function listNames(names: string[]): string {
	const shown = names.slice(0, 3).join(', ');
	return names.length > 3 ? `${shown} …` : shown;
}

function jobTypeName(type: string): string {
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
		default:
			return type;
	}
}

// ---------------------------------------------------------------------------
// Formatting

function tag(): string {
	return getLocale() === 'en' ? 'en-GB' : 'de-DE';
}

/** "21:02" for today, otherwise a short date with time: "08.12., 21:02". */
export function formatWhen(value: string | undefined): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	const time = new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' }).format(d);
	if (sameDay(d, new Date())) return time;
	const date = new Intl.DateTimeFormat(tag(), { day: '2-digit', month: '2-digit' }).format(d);
	return `${date}, ${time}`;
}

/** "heute 02:15", "morgen 02:15" or a short date with time. */
export function formatUpcoming(value: string): string {
	const d = new Date(value);
	const time = new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' }).format(d);
	const now = new Date();
	if (sameDay(d, now)) return m.dash_today({ time });
	const tomorrow = new Date(now);
	tomorrow.setDate(now.getDate() + 1);
	if (sameDay(d, tomorrow)) return m.dash_tomorrow({ time });
	return formatWhen(value);
}

function sameDay(a: Date, b: Date): boolean {
	return (
		a.getFullYear() === b.getFullYear() &&
		a.getMonth() === b.getMonth() &&
		a.getDate() === b.getDate()
	);
}

/** Compact duration since `value`: "3 min", "5 h", "2 Tagen". */
export function durationSince(value: string): string {
	const s = Math.max(0, (Date.now() - new Date(value).getTime()) / 1000);
	if (s < 3600) return m.dash_dur_minutes({ count: Math.max(1, Math.round(s / 60)) });
	if (s < 86_400) return m.dash_dur_hours({ count: Math.round(s / 3600) });
	const days = Math.round(s / 86_400);
	return days === 1 ? m.dash_dur_day() : m.dash_dur_days({ count: days });
}

/** Spelled-out number for small counts ("Zwei"), digits otherwise. */
export function spelledCount(n: number): string {
	const words = m.dash_number_words().split('|');
	return words[n] ?? String(n);
}

export function capitalize(s: string): string {
	return s.charAt(0).toUpperCase() + s.slice(1);
}

// ---------------------------------------------------------------------------
// Chart

/**
 * SVG path through the points (sorted by x) as a smooth curve that does not overshoot
 * between them (monotone cubic interpolation).
 */
export function smoothPath(pts: [number, number][]): string {
	const xs = pts.map((p) => p[0]);
	const ys = pts.map((p) => p[1]);
	const n = pts.length;
	const at = (a: number[], i: number) => a[i] ?? 0;
	const f = (v: number) => v.toFixed(1);
	if (n === 0) return '';
	let d = `M${f(at(xs, 0))} ${f(at(ys, 0))}`;
	if (n === 1) return d;
	const dx: number[] = [];
	const slope: number[] = [];
	for (let i = 0; i < n - 1; i++) {
		dx.push(at(xs, i + 1) - at(xs, i));
		slope.push(at(dx, i) === 0 ? 0 : (at(ys, i + 1) - at(ys, i)) / at(dx, i));
	}
	const t: number[] = [at(slope, 0)];
	for (let i = 1; i < n - 1; i++) {
		const s0 = at(slope, i - 1);
		const s1 = at(slope, i);
		t.push(s0 * s1 <= 0 ? 0 : (s0 + s1) / 2);
	}
	t.push(at(slope, n - 2));
	for (let i = 0; i < n - 1; i++) {
		const s = at(slope, i);
		if (s === 0) {
			t[i] = 0;
			t[i + 1] = 0;
			continue;
		}
		const a = at(t, i) / s;
		const b = at(t, i + 1) / s;
		const h = a * a + b * b;
		if (h > 9) {
			const k = 3 / Math.sqrt(h);
			t[i] = k * a * s;
			t[i + 1] = k * b * s;
		}
	}
	for (let i = 0; i < n - 1; i++) {
		const h = at(dx, i) / 3;
		const x0 = at(xs, i);
		const x1 = at(xs, i + 1);
		const y0 = at(ys, i);
		const y1 = at(ys, i + 1);
		d += ` C${f(x0 + h)} ${f(y0 + at(t, i) * h)} ${f(x1 - h)} ${f(y1 - at(t, i + 1) * h)} ${f(x1)} ${f(y1)}`;
	}
	return d;
}
