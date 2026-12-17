/**
 * All platforms (M31): how the hosts list describes Docker, Podman, Swarm and Kubernetes hosts
 * and how the entrance (CON10ER Edge or GateControl) reaches them.
 */
import type { Environment } from '#lib/api/client.ts';
import type { IngressHost } from '#lib/ingress.svelte.ts';
import { ingressHostText } from '#lib/ingress.svelte.ts';
import { envRuntimeId, shortVersion } from '#lib/runtimes.ts';
import { m } from '#lib/i18n.ts';

export type Tone = 'ok' | 'warn' | 'error' | 'muted';

/** Dot and text colours of a status (mockup HostsPlatforms). */
export const TONE_CLASS: Record<Tone, { text: string; dot: string }> = {
	ok: { text: 'text-[#0F766E]', dot: 'bg-[#14B8A6]' },
	warn: { text: 'text-[#92400E]', dot: 'bg-[#F59E0B]' },
	error: { text: 'text-[#B91C1C]', dot: 'bg-[#EF4444]' },
	muted: { text: 'text-ink-muted', dot: 'bg-[#94A3B8]' }
};

/** The line below the runtime badge, e.g. "Agent 1.1.0" or "3 Nodes · Agent auf Manager". */
export function platformLine(env: Environment, ih?: IngressHost): string {
	const rt = envRuntimeId(env);
	const conn = env.connection ?? (env.kind === 'agent' ? 'agent' : 'socket');
	if (rt === 'kubernetes') {
		const v = shortVersion(ih?.runtimeVersion ?? env.runtimeVersion);
		return [v ? `v${v.replace(/^v/, '')}` : '', m.plat_line_namespace({ ns: 'con10er-system' })]
			.filter(Boolean)
			.join(' · ');
	}
	if (rt === 'swarm') {
		const nodes = ih?.nodes ?? env.swarm?.nodes;
		const parts: string[] = [];
		if (nodes !== undefined)
			parts.push(nodes === 1 ? m.plat_line_node_one() : m.plat_line_nodes({ count: nodes }));
		parts.push(
			conn === 'agent'
				? m.plat_line_agent_manager()
				: conn === 'tcp-tls'
					? m.plat_line_tcp()
					: m.plat_line_socket()
		);
		return parts.join(' · ');
	}
	if (rt === 'podman') {
		const rootless = ih?.rootless ?? env.rootless;
		return [rootless === undefined ? '' : rootless ? 'rootless' : 'rootful', m.plat_line_official()]
			.filter(Boolean)
			.join(' · ');
	}
	if (conn === 'agent')
		return env.agentVersion
			? m.rt_conn_agent_version({ version: env.agentVersion })
			: m.rt_conn_agent();
	if (conn === 'tcp-tls') return m.plat_line_tcp();
	return env.primary ? m.plat_line_self() : m.plat_line_socket();
}

/** Text of the column "Eingang". */
export function ingressText(ih: IngressHost | undefined): string {
	switch (ih?.state) {
		case 'edge_agent_manager':
			return m.plat_in_agent_manager();
		case 'edge_kubernetes':
			return m.plat_in_kubernetes();
		default:
			return ingressHostText(ih);
	}
}

/** Status of a host for its entrance: "bereit", "1 Netz nicht attachable", "kein Eingang", … */
export function platformStatus(
	env: Environment,
	ih: IngressHost | undefined
): { tone: Tone; text: string; title?: string } {
	if (env.status === 'pending') return { tone: 'muted', text: m.env_pending() };
	if (env.status !== 'online') return { tone: 'error', text: m.env_offline() };
	const msg = ih?.message ?? undefined;
	switch (ih?.state) {
		case 'needs_agent':
		case 'none':
		case 'unsupported':
			return { tone: 'muted', text: m.plat_st_none(), title: msg };
		case 'agent_update':
			return { tone: 'warn', text: m.edge_host_agent_update(), title: msg };
		case 'agent_offline':
			return { tone: 'error', text: m.plat_st_agent_offline() };
	}
	const nets = ih?.networks?.length ?? 0;
	if (nets > 0)
		return {
			tone: 'warn',
			text: nets === 1 ? m.plat_st_net_one() : m.plat_st_nets({ count: nets })
		};
	const k = ih?.kubernetes;
	if (k?.message) return { tone: 'error', text: m.plat_st_error(), title: k.message };
	if (k?.deployed && (k.ready ?? 0) < (k.desired ?? 1))
		return { tone: 'warn', text: m.plat_st_starting() };
	return { tone: 'ok', text: m.plat_st_ready() };
}
