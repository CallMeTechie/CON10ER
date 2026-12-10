/**
 * Runtimes and connections of environments (M20): badges, the "runtime and connection" line
 * and the features an environment offers.
 */
import type { Environment } from '#lib/api/client.ts';
import type { components } from './api/schema';
import { getLocale, m } from '#lib/i18n.ts';

export type RuntimeId = 'docker' | 'podman' | 'swarm' | 'kubernetes';
/** What a badge shows: the runtime, or "tcp" for Docker reached directly over TCP. */
export type BadgeKind = RuntimeId | 'tcp';
export type Feature = NonNullable<Environment['features']>[number];

/**
 * Runtimes that can be added in this version. Swarm and Kubernetes follow in later
 * milestones; their cards on "Host hinzufügen" stay visible but disabled until then.
 */
export const AVAILABLE_RUNTIMES: Record<RuntimeId, boolean> = {
	docker: true,
	podman: true,
	swarm: false,
	kubernetes: false
};

/** Badge colours from the mockups (background and text). */
export const BADGE_CLASS: Record<BadgeKind, string> = {
	docker: 'bg-[#EAF1FC] text-[#1F4B99]',
	podman: 'bg-[#F3EEFC] text-[#5B21B6]',
	swarm: 'bg-[#E8F7FD] text-[#075985]',
	kubernetes: 'bg-[#EEF2FF] text-[#3730A3]',
	tcp: 'bg-[#F1F3F7] text-[#344054]'
};

const NAMES: Record<BadgeKind, string> = {
	docker: 'Docker',
	podman: 'Podman',
	swarm: 'Swarm',
	kubernetes: 'Kubernetes',
	tcp: 'TCP'
};

/** Runtime of an environment ("docker" for servers that do not report one). */
export function envRuntimeId(env: Pick<Environment, 'runtime'>): RuntimeId {
	return env.runtime ?? 'docker';
}

/** Badge of an environment: Docker over TCP shows "TCP", everything else its runtime. */
export function badgeKind(env: Pick<Environment, 'runtime' | 'connection' | 'kind'>): BadgeKind {
	const rt = envRuntimeId(env);
	if (rt === 'docker' && (env.connection === 'tcp-tls' || env.kind === 'tcp')) return 'tcp';
	return rt;
}

export function badgeLabel(kind: BadgeKind): string {
	return NAMES[kind];
}

/** "27.4.1" → "27.4"; other strings unchanged. */
export function shortVersion(v: string | undefined): string {
	if (!v) return '';
	const match = /^v?(\d+)\.(\d+)/.exec(v);
	return match ? `${match[1]}.${match[2]}` : v;
}

/** Engine version of an environment, e.g. "Docker 27.4" or "Podman 5.3". */
export function engineText(env: Environment): string {
	const v = env.runtimeVersion ?? env.dockerVersion;
	if (!v) return '';
	return `${NAMES[envRuntimeId(env)]} ${shortVersion(v)}`;
}

/** How the server reaches the environment, e.g. "Agent 1.0.3" or "Docker-TCP mit TLS". */
export function connectionText(env: Environment): string {
	switch (env.connection ?? (env.kind === 'agent' ? 'agent' : 'socket')) {
		case 'agent':
			return env.agentVersion
				? m.rt_conn_agent_version({ version: env.agentVersion })
				: m.rt_conn_agent();
		case 'tcp-tls':
			return envRuntimeId(env) === 'docker' ? m.rt_conn_docker_tcp() : m.rt_conn_tcp();
		case 'kubeconfig':
		case 'token':
			return m.rt_conn_api_server();
		default:
			return m.rt_conn_socket();
	}
}

/** "Agent 1.0.3 · Docker 27.4" */
export function runtimeLine(env: Environment): string {
	return [connectionText(env), engineText(env)].filter(Boolean).join(' · ');
}

/** Whether the environment offers a feature (servers before M20 offer everything). */
export function hasFeature(env: Pick<Environment, 'features'>, f: Feature): boolean {
	return env.features ? env.features.includes(f) : true;
}

export type ConnectionTestResult = components['schemas']['EnvironmentConnectionTestResult'];
export type EnvironmentTLS = components['schemas']['EnvironmentTLS'];

/** "SHA256:aa:bb:…:yy:zz" for display. */
export function shortFingerprint(fp: string | undefined): string {
	if (!fp) return '';
	const [algo, hex] = fp.includes(':')
		? [fp.slice(0, fp.indexOf(':')), fp.slice(fp.indexOf(':') + 1)]
		: ['', fp];
	const parts = hex.split(':');
	if (parts.length <= 5) return fp;
	return `${algo}:${parts.slice(0, 3).join(':')}:…:${parts.slice(-2).join(':')}`;
}

/** Date without time, e.g. "14.03.2035". */
export function formatDay(value: string | undefined): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric'
	}).format(d);
}
