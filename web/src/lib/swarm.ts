/**
 * Docker Swarm (M21): helpers for the Swarm pages (services, nodes, stacks, networks,
 * configs and secrets).
 */
import type { components } from './api/schema';
import type { Environment } from '#lib/api/client.ts';
import { environmentSelection } from '#lib/shell.svelte.ts';
import { shortVersion } from '#lib/runtimes.ts';
import { formatNumber, getLocale, m } from '#lib/i18n.ts';

export type SwarmNode = components['schemas']['SwarmNode'];
export type SwarmService = components['schemas']['SwarmService'];
export type SwarmServiceDetail = components['schemas']['SwarmServiceDetail'];
export type SwarmTask = components['schemas']['SwarmTask'];
export type SwarmStack = components['schemas']['SwarmStack'];
export type SwarmStackDetail = components['schemas']['SwarmStackDetail'];
export type SwarmNetwork = components['schemas']['SwarmNetwork'];
export type SwarmObject = components['schemas']['SwarmObject'];
export type SwarmPort = components['schemas']['SwarmPort'];
export type SwarmUpdateConfig = components['schemas']['SwarmUpdateConfig'];
export type SwarmUpdate = components['schemas']['SwarmUpdate'];

/**
 * The Swarm environment a page shows: `?env=` if given, else the one chosen in the switcher
 * if it is a swarm, else the first online swarm, else the first swarm.
 */
export function swarmEnvId(environments: Environment[] | undefined, param: string | null): string {
	if (param) return param;
	const swarms = (environments ?? []).filter((e) => e.runtime === 'swarm');
	const chosen = swarms.find((e) => e.id === environmentSelection.id);
	return (chosen ?? swarms.find((e) => e.status === 'online') ?? swarms[0])?.id ?? '';
}

/** How the server reaches the manager, e.g. "Agent auf fsn-mgr-1". */
export function managerLine(env: Environment): string {
	const node = env.swarm?.nodeName ?? env.hostname ?? '';
	const via =
		env.connection === 'agent'
			? m.swarm_via_agent()
			: env.connection === 'tcp-tls'
				? m.swarm_via_tcp()
				: m.swarm_via_socket();
	return node ? m.swarm_via_on({ via, node }) : via;
}

/** "swarm-fsn · 3 Nodes · Docker 27.4 · Agent auf fsn-mgr-1" */
export function swarmSubtitle(env: Environment | undefined): string {
	if (!env) return '';
	const parts = [env.name];
	if (env.swarm) parts.push(nodeCount(env.swarm.nodes));
	const v = env.runtimeVersion ?? env.dockerVersion;
	if (v) parts.push(`Docker ${shortVersion(v)}`);
	if (env.status === 'online') parts.push(managerLine(env));
	return parts.join(' · ');
}

export function nodeCount(n: number): string {
	return n === 1 ? m.swarm_nodes_one() : m.swarm_nodes_count({ count: n });
}

/** "443→8443", "9090" (published equals target), "80, 443"; "–" without ports. */
export function formatPorts(ports: SwarmPort[]): string {
	const shown = ports.filter((p) => p.published);
	if (!shown.length) return '–';
	return shown
		.map((p) => {
			const proto = p.protocol && p.protocol !== 'tcp' ? `/${p.protocol}` : '';
			return p.published === p.target
				? `${p.target}${proto}`
				: `${p.published}→${p.target}${proto}`;
		})
		.join(', ');
}

/** Tag of an image reference ("3.2.1" of "ghcr.io/acme/web-api:3.2.1"). */
export function imageTag(ref: string | undefined): string {
	if (!ref) return '';
	const r = ref.split('@')[0] ?? ref;
	const slash = r.lastIndexOf('/');
	const colon = r.lastIndexOf(':');
	return colon > slash ? r.slice(colon + 1) : 'latest';
}

/** "HH:MM" of a time stamp in local time. */
export function clockTime(value: string | undefined): string {
	if (!value) return '';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '';
	return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		hour: '2-digit',
		minute: '2-digit'
	}).format(d);
}

export type UpdateTone = 'ok' | 'info' | 'warn' | 'error';

/** Text and tone of the "Update" column. */
export function updateText(u: SwarmUpdate): { text: string; tone: UpdateTone; progress?: number } {
	const progress = u.total ? Math.round(((u.done ?? 0) / u.total) * 100) : undefined;
	switch (u.state) {
		case 'updating':
			return {
				text: m.swarm_update_running({ done: u.done ?? 0, total: u.total ?? 0 }),
				tone: 'info',
				progress
			};
		case 'rollback_started':
			return {
				text: m.swarm_update_rollback_running({ done: u.done ?? 0, total: u.total ?? 0 }),
				tone: 'warn',
				progress
			};
		case 'paused':
			return { text: m.swarm_update_paused(), tone: 'warn' };
		case 'rollback_paused':
			return { text: m.swarm_update_rollback_paused(), tone: 'warn' };
		case 'rolled_back':
			return {
				text: u.completedAt
					? m.swarm_update_rolled_back_at({ time: clockTime(u.completedAt) })
					: m.swarm_update_rolled_back(),
				tone: 'warn'
			};
		case 'failing':
			return { text: m.swarm_update_failing(), tone: 'error' };
		default:
			return { text: m.swarm_update_current(), tone: 'ok' };
	}
}

export const UPDATE_TONE_CLASS: Record<UpdateTone, string> = {
	ok: 'text-[#0F766E]',
	info: 'text-brand-blue',
	warn: 'text-[#92400E]',
	error: 'text-[#B91C1C]'
};

/** "Rolling Update · parallel 1 · Pause 10 s · bei Fehler zurückrollen" */
export function updateConfigLine(c: SwarmUpdateConfig | undefined): string {
	if (!c) return '';
	const parts = [m.swarm_rolling_update()];
	parts.push(
		c.parallelism === 0 ? m.swarm_parallel_all() : m.swarm_parallel({ count: c.parallelism })
	);
	parts.push(
		c.delaySeconds > 0
			? m.swarm_pause_seconds({ seconds: formatNumber(c.delaySeconds, 1) })
			: m.swarm_no_pause()
	);
	parts.push(
		c.failureAction === 'rollback'
			? m.swarm_on_failure_rollback()
			: c.failureAction === 'continue'
				? m.swarm_on_failure_continue()
				: m.swarm_on_failure_pause()
	);
	if (c.order === 'start-first') parts.push(m.swarm_start_first());
	return parts.join(' · ');
}

/** Colour of a task state. */
export function taskStateClass(state: string): string {
	switch (state) {
		case 'running':
		case 'complete':
			return 'text-[#0F766E]';
		case 'failed':
		case 'rejected':
		case 'orphaned':
			return 'text-[#B91C1C]';
		case 'shutdown':
		case 'remove':
			return 'text-ink-muted';
		default:
			return 'text-brand-blue';
	}
}

/** "2 min", "8 s", "3 h", "2 d" since a time stamp. */
export function sinceShort(value: string | undefined, now = Date.now()): string {
	if (!value) return '–';
	const t = new Date(value).getTime();
	if (Number.isNaN(t)) return '–';
	const s = Math.max(0, Math.round((now - t) / 1000));
	if (s < 60) return `${s} s`;
	if (s < 3600) return `${Math.round(s / 60)} min`;
	if (s < 86400) return `${Math.round(s / 3600)} h`;
	return `${Math.round(s / 86400)} ${getLocale() === 'en' ? 'd' : 'T'}`;
}

/** Share of reserved resources in percent (0–100), undefined without capacity. */
export function reservedPercent(reserved: number, total: number): number | undefined {
	if (!(total > 0)) return undefined;
	return Math.min(100, Math.max(0, Math.round((reserved / total) * 100)));
}

/** Text colours of task names in the log pane, by order of appearance. */
export const TASK_COLORS = [
	'text-[#7DD3FC]',
	'text-[#5EEAD4]',
	'text-[#FBBF24]',
	'text-[#F9A8D4]',
	'text-[#C4B5FD]',
	'text-[#86EFAC]'
];

/** One line of the live service logs. */
export interface ServiceLogLine {
	key: number;
	task: string;
	taskId?: string;
	time?: string;
	line: string;
	stream: string;
}

/** Splits a log line into text and a highlighted level word (WARN, ERROR …). */
export function logLevel(line: string): { before: string; level?: string; after: string } {
	const match = /\b(WARN(?:ING)?|ERROR|ERR|FATAL|PANIC)\b/.exec(line);
	if (!match) return { before: line, after: '' };
	return {
		before: line.slice(0, match.index),
		level: match[0],
		after: line.slice(match.index + match[0].length)
	};
}

/** "Rev. 7 · heute", "Rev. 3 · gestern", "Rev. 5 · 03.12." */
export function revisionText(s: SwarmStack, now = new Date()): string {
	if (!s.managed || s.revision == null) return m.swarm_stack_external();
	const rev = m.swarm_rev({ rev: s.revision });
	if (!s.deployedAt) return rev;
	const d = new Date(s.deployedAt);
	const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
	const diff = Math.round((day(now) - day(d)) / 86400000);
	if (diff === 0) return `${rev} · ${m.swarm_today()}`;
	if (diff === 1) return `${rev} · ${m.swarm_yesterday()}`;
	return rev;
}

/** Valid stack name for docker stack deploy. */
export function validStackName(n: string): boolean {
	return /^[a-z0-9][a-z0-9_-]{0,62}$/.test(n);
}

/** Starting point of the editor for a new stack. */
export const STACK_TEMPLATE = `services:
  web:
    image: nginx:1.27-alpine
    ports:
      - "8080:80"
    deploy:
      replicas: 2
      update_config:
        parallelism: 1
        delay: 10s
        failure_action: rollback
`;

/** Whether a Swarm page can load data for the environment. */
export function swarmReady(env: Environment | undefined): boolean {
	return (
		!!env &&
		env.status === 'online' &&
		env.runtime === 'swarm' &&
		env.swarm?.controlAvailable !== false
	);
}

/** Stacks with the most services first, then by name (the order of the stacks card). */
export function orderStacks(stacks: SwarmStack[]): SwarmStack[] {
	return [...stacks].sort((a, b) => b.services - a.services || a.name.localeCompare(b.name));
}

/**
 * Services grouped by stack in the order of `orderStacks`, within a stack in the order they
 * were created (the order of the compose file); services without a stack come last.
 */
export function orderServices(services: SwarmService[], stacks: SwarmStack[]): SwarmService[] {
	const rank = new Map(orderStacks(stacks).map((s, i) => [s.name, i]));
	const pos = (s: SwarmService) => (s.stack ? (rank.get(s.stack) ?? rank.size) : rank.size + 1);
	return [...services].sort(
		(a, b) =>
			pos(a) - pos(b) ||
			(a.stack ?? '').localeCompare(b.stack ?? '') ||
			(a.createdAt ?? '').localeCompare(b.createdAt ?? '') ||
			a.name.localeCompare(b.name)
	);
}
