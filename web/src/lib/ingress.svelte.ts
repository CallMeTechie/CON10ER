/**
 * The entrance of the installation (M30): GateControl, CON10ER Edge or none. Loaded once and
 * shared by the domain tabs, the hosts list and the route dialog.
 */
import type { components } from './api/schema';
import { api, call } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';
import { ingressKey } from '#lib/ingresstexts.ts';

export type Ingress = components['schemas']['Ingress'];
export type IngressHost = components['schemas']['IngressHost'];
export type EdgeSettings = components['schemas']['EdgeSettings'];
export type RouteUser = components['schemas']['RouteUser'];

let current = $state<Ingress | undefined>();
let pending: Promise<Ingress | undefined> | undefined;

export const ingress = {
	get value(): Ingress | undefined {
		return current;
	},
	set(v: Ingress) {
		current = v;
	},
	/** Loads the entrance (once unless fresh); undefined without permission. */
	async load(fresh = false): Promise<Ingress | undefined> {
		if (current && !fresh) return current;
		pending ??= call(api.GET('/ingress'))
			.then((v) => (current = v))
			.catch(() => undefined)
			.finally(() => (pending = undefined));
		return pending;
	}
};

/** Text of the entrance column of a host. */
export function ingressHostText(h: IngressHost | undefined): string {
	switch (h?.state) {
		case 'edge_agent':
			return m.edge_host_edge_agent();
		case 'edge_direct':
			return m.edge_host_edge_direct();
		case 'edge_agent_manager':
			return m.plat_in_agent_manager();
		case 'edge_kubernetes':
			return m.plat_in_kubernetes();
		case 'needs_agent':
			return m.edge_host_needs_agent();
		case 'agent_update':
			return m.edge_host_agent_update();
		case 'agent_offline':
			return m.edge_host_agent_offline();
		case 'unsupported':
			return m.edge_host_unsupported();
		case 'gatecontrol':
			return m.edge_host_gatecontrol();
		default:
			return m.edge_host_none();
	}
}

/** "6 Monate" for HSTS max-age in seconds. */
export function hstsAge(seconds: number): string {
	// 0 means the server's default (6 months), as in the Edge itself.
	const days = Math.round((seconds > 0 ? seconds : 15552000) / 86400);
	if (days >= 30 && days % 30 === 0) return m.edge_months({ n: days / 30 });
	if (days >= 180 && days < 186) return m.edge_months({ n: 6 });
	return m.edge_days({ n: days });
}

type Msg = (args?: Record<string, string | number>) => string;
const msgs = m as unknown as Record<string, Msg | undefined>;

/**
 * A text of the domain views that depends on the entrance: GateControl texts
 * become Edge texts with CON10ER Edge (see ingresstexts.ts). Loads the
 * entrance on first use.
 */
export function itext(key: string, args?: Record<string, string | number>): string {
	if (!current) void ingress.load();
	const f = msgs[ingressKey(key, current?.mode)] ?? msgs[key];
	return f ? f(args) : key;
}
