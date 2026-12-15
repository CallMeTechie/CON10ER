/**
 * GateControl with one gateway per host (M25, M29): types and display helpers of the tab
 * Domains › GateControl, the wizard "Gateway einrichten" and the gateway columns elsewhere.
 */
import type { components } from './api/schema';
import { formatRelative, getLocale, m } from '#lib/i18n.ts';
import type { DotTone } from '#lib/proxy.ts';

export type GatewayDetail = components['schemas']['GatewayDetail'];
export type GatewayStep = components['schemas']['GatewayStep'];
export type GatewayCheck = components['schemas']['GatewayCheck'];
export type GatewaySuggestion = components['schemas']['GatewaySuggestion'];
export type GateControlConflict = components['schemas']['GateControlConflict'];
export type GateControlLicense = components['schemas']['GateControlLicense'];
export type GatewayMode = 'tunnel' | 'direct' | 'local';

type GatewayLike = {
	configured: boolean;
	mode?: GatewayMode;
	state: string;
	updating?: boolean;
	endpointPort?: number;
};

/** Label of a mode (Tunnel, Direkt, Lokal). */
export function modeLabel(mode: GatewayMode | undefined): string {
	switch (mode) {
		case 'direct':
			return m.gc_mode_direct();
		case 'local':
			return m.gc_mode_local();
		case 'tunnel':
			return m.gc_mode_tunnel();
		default:
			return '–';
	}
}

/** Colours of the mode chip: Lokal mint, Direkt blue, Tunnel violet. */
export function modeChipClass(mode: GatewayMode | undefined): string {
	switch (mode) {
		case 'local':
			return 'bg-chip-ok text-success-ink';
		case 'tunnel':
			return 'bg-[#f3eefc] text-[#5b21b6]';
		default:
			return 'bg-select text-brand-blue';
	}
}

/** Second line under the mode: how GateControl reaches the gateway. */
export function modeDetail(g: { mode?: GatewayMode; endpointPort?: number }): string {
	switch (g.mode) {
		case 'direct':
			return m.gc_mode_direct_detail({ port: g.endpointPort ?? 8443 });
		case 'local':
			return m.gc_mode_local_detail();
		case 'tunnel':
			return m.gc_mode_tunnel_detail();
		default:
			return '';
	}
}

/** Status of a gateway: dot and label. */
export function gatewayStatus(g: GatewayLike): { tone: DotTone; label: string } {
	if (!g.configured) {
		if (g.state === 'unsupported') return { tone: 'neutral', label: m.gc_state_unsupported() };
		return { tone: 'neutral', label: m.gc_state_none() };
	}
	switch (g.state) {
		case 'running':
			return g.updating
				? { tone: 'info', label: m.gc_state_updating() }
				: { tone: 'ok', label: m.gc_state_running() };
		case 'offline':
			return { tone: 'error', label: m.gc_state_offline() };
		case 'error':
			return { tone: 'error', label: m.gc_state_error() };
		case 'unsupported':
			return { tone: 'neutral', label: m.gc_state_unsupported() };
		default:
			return { tone: 'info', label: m.gc_state_pairing() };
	}
}

/** "vor 12 s", "vor 3 h": short relative time of a heartbeat. */
export function ago(value: string | undefined | null): string {
	if (!value) return '–';
	const t = new Date(value).getTime();
	if (Number.isNaN(t)) return '–';
	const s = Math.max(0, Math.round((Date.now() - t) / 1000));
	if (s < 60) return m.gc_ago_s({ n: s });
	if (s < 3600) return m.gc_ago_min({ n: Math.floor(s / 60) });
	if (s < 86400) return m.gc_ago_h({ n: Math.floor(s / 3600) });
	return formatRelative(value);
}

/** Usage of a license value: "12 von 100", "unbegrenzt". */
export function usageText(u: { used: number; limit: number }): string {
	if (u.limit < 0) return m.gc_license_used_unlimited({ used: u.used });
	return m.gc_license_used({ used: u.used, limit: u.limit });
}

/** Short ID of this installation as shown next to its name (c10-7f3a). */
export function shortInstallation(id: string): string {
	return 'c10-' + id.replace(/-/g, '').slice(0, 4);
}

/** Date as 12.12.2026. */
export function dateText(value: string | undefined): string {
	if (!value) return '–';
	return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric'
	}).format(new Date(value));
}

/** Time of day as 10:42:02. */
export function timeText(value: string): string {
	return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		hour: '2-digit',
		minute: '2-digit',
		second: '2-digit'
	}).format(new Date(value));
}

/** Text of a conflict reported by GateControl. */
export function conflictText(c: GateControlConflict): string {
	if (c.code === 'conflict_port' && c.entryPort) return m.gc_conflict_port({ port: c.entryPort });
	if (c.status === 'conflict') return m.gc_conflict_domain();
	return c.message;
}

/** The handbook articles the GateControl pages link to. */
export const gcHandbook = {
	connect: 'gatecontrol/anbinden',
	gateway: 'gatecontrol/gateway',
	modes: 'gatecontrol/gateway#modus',
	firewall: 'gatecontrol/gateway#firewall',
	home: 'gatecontrol/heimserver',
	certificates: 'gatecontrol/zertifikate',
	problems: 'gatecontrol/probleme',
	conflicts: 'gatecontrol/probleme#konflikt'
} as const;

/** "a, b und c" in the interface language. */
export function listText(items: string[]): string {
	return new Intl.ListFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		style: 'long',
		type: 'conjunction'
	}).format(items);
}

let connCache: Promise<components['schemas']['GateControlConnection'] | undefined> | undefined;
let connCachedAt = 0;

/**
 * The GateControl connection for pages that only show its addresses (DNS target), cached
 * for a minute; undefined without a connection or without proxy:read.
 */
export async function gatecontrolInfo(): Promise<
	components['schemas']['GateControlConnection'] | undefined
> {
	if (!connCache || Date.now() - connCachedAt > 60_000) {
		connCachedAt = Date.now();
		const { api, call } = await import('#lib/api/client.ts');
		connCache = call(api.GET('/gatecontrol')).catch(() => undefined);
	}
	return connCache;
}

/** Checks of the connection test that count: without routes there is no project network to reach. */
export function countedChecks(checks: GatewayCheck[]): GatewayCheck[] {
	return checks.filter(
		(c) =>
			c.state !== 'skipped' && !(c.id === 'networks' && c.state === 'unknown' && !c.values?.length)
	);
}
