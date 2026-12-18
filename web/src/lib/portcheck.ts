/**
 * Port check (0.6.2): the server tells per host port and protocol whether it is free on
 * the host, who holds it and which special cases apply. The install page shows it next
 * to each host port field, the stack plan as a summary. The texts link the matching
 * section of the handbook article on special requirements.
 */
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';

type S = components['schemas'];
export type PortCheck = S['PortCheck'];
export type PortCheckEntry = S['PortCheckEntry'];
export type PortHint = PortCheckEntry['hints'][number];

/** The handbook article with the special cases. */
export const portArticle = 'app-vorlagen/besondere-anforderungen';

/** A hint with the anchors of the handbook article it explains. */
export interface PortHintText {
	code: PortHint;
	text: string;
	links: { anchor: string; label: string }[];
}

export function hintText(code: PortHint): PortHintText {
	const t: Record<PortHint, () => Omit<PortHintText, 'code'>> = {
		port53: () => ({
			text: m.pc_hint_port53(),
			links: [
				{ anchor: 'port-53', label: m.pc_link_port53() },
				{ anchor: 'con10er-dns', label: m.pc_link_dns() }
			]
		}),
		privileged: () => ({
			text: m.pc_hint_privileged(),
			links: [{ anchor: 'port-belegt', label: m.pc_link_busy() }]
		}),
		udp: () => ({
			text: m.pc_hint_udp(),
			links: [
				{ anchor: 'udp', label: m.pc_link_udp() },
				{ anchor: 'firewall', label: m.pc_link_firewall() }
			]
		}),
		edge: () => ({
			text: m.pc_hint_edge(),
			links: [{ anchor: 'edge', label: m.pc_link_edge() }]
		}),
		con10er_dns: () => ({
			text: m.pc_hint_con10er_dns(),
			links: [{ anchor: 'con10er-dns', label: m.pc_link_dns() }]
		}),
		con10er: () => ({
			text: m.pc_hint_con10er(),
			links: [{ anchor: 'port-belegt', label: m.pc_link_busy() }]
		}),
		range: () => ({ text: m.pc_hint_range(), links: [] })
	};
	return { code, ...t[code]() };
}

/** The hints of several entries, each once, in a fixed order. */
export function hintsOf(entries: PortCheckEntry[]): PortHintText[] {
	const order: PortHint[] = [
		'port53',
		'con10er_dns',
		'edge',
		'con10er',
		'privileged',
		'udp',
		'range'
	];
	const seen = new Set(entries.flatMap((e) => e.hints));
	return order.filter((c) => seen.has(c)).map(hintText);
}

/** "53/udp" or "127.0.0.1:53/udp". */
export function portLabel(e: PortCheckEntry): string {
	const port = e.portEnd ? `${e.port}-${e.portEnd}` : `${e.port}`;
	const ip = e.hostIp ? (e.hostIp.includes(':') ? `[${e.hostIp}]:` : `${e.hostIp}:`) : '';
	return `${ip}${port}/${e.protocol}`;
}

export function stateLabel(e: PortCheckEntry): string {
	switch (e.state) {
		case 'free':
			return m.pc_free();
		case 'busy':
			return m.pc_busy();
		case 'own':
			return m.pc_own();
		default:
			return m.pc_unknown();
	}
}

/** Colour of the status dot. */
export function stateDot(e: PortCheckEntry): string {
	switch (e.state) {
		case 'free':
		case 'own':
			return 'bg-dot-ok';
		case 'busy':
			return 'bg-status-danger';
		default:
			return 'bg-dot-neutral';
	}
}

/** Who holds a busy port, without the container link (see holderLink). */
export function holderText(e: PortCheckEntry): string {
	const h = e.holder;
	if (!h) return '';
	switch (h.kind) {
		case 'container':
			if (!h.containerName) return m.pc_by_container_anon();
			return h.stackName
				? m.pc_by_container_stack({ name: h.containerName, stack: h.stackName })
				: m.pc_by_container({ name: h.containerName });
		case 'con10er':
			switch (h.what) {
				case 'edge':
					return m.pc_by_edge();
				case 'dns':
					return m.pc_by_dns();
				case 'route':
					return m.pc_by_route();
				default:
					return m.pc_by_con10er();
			}
		case 'process':
			return m.pc_by_process();
		case 'denied':
			return m.pc_by_denied();
		case 'file':
			return m.pc_by_file({ service: h.what ?? '' });
	}
	return '';
}

/** Link to the container (or its stack) that holds the port, when the caller may see it. */
export function holderLink(envId: string, e: PortCheckEntry): string | undefined {
	const h = e.holder;
	if (h?.kind !== 'container') return undefined;
	if (h.stackId) return `/stacks/${encodeURIComponent(h.stackId)}`;
	if (h.containerId)
		return `/containers/${encodeURIComponent(envId)}/${encodeURIComponent(h.containerId)}`;
	return undefined;
}

/** Why ports stayed unknown (the probe of the whole check). */
export function probeNote(pc: PortCheck): string {
	switch (pc.probe) {
		case 'off':
			return m.pc_probe_off();
		case 'unsupported':
			return m.pc_probe_unsupported();
		case 'failed':
			return m.pc_probe_failed({ error: pc.error ?? '' });
	}
	return '';
}

/** The entries of one template parameter. */
export function entriesFor(pc: PortCheck | undefined, param: string): PortCheckEntry[] {
	return (pc?.ports ?? []).filter((e) => e.param === param);
}
