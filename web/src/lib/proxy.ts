/**
 * Domains, GateControl with one gateway per host and certificates (M25, M27, M29): types and
 * display helpers shared by the pages under /domains.
 */
import { itext } from '#lib/ingress.svelte.ts';
import type { components } from './api/schema';
import { getLocale, m } from '#lib/i18n.ts';

export type Gateway = components['schemas']['Gateway'];
export type GatewayRef = components['schemas']['GatewayRef'];
export type GateControlConnection = components['schemas']['GateControlConnection'];
export type ProxyRoute = components['schemas']['ProxyRoute'];
export type ProxyRouteInput = components['schemas']['ProxyRouteInput'];
export type ProxySettings = components['schemas']['ProxySettings'];
export type ProxyAccessEntry = components['schemas']['ProxyAccessEntry'];
export type ProxyCertificate = components['schemas']['ProxyCertificate'];

/** Colour family of a status dot with label (DotLabel). */
export type DotTone = 'ok' | 'warn' | 'error' | 'neutral' | 'info';

/** Hostname as shown in lists: with the port of TCP routes and the path of HTTP routes. */
export function routeName(r: ProxyRoute): string {
	if (r.kind === 'tcp') return `${r.hostname}:${r.entryPort ?? ''}`;
	return r.hostname + (r.pathPrefix || '');
}

/** "project · service:port" or the CON10ER interface. */
export function targetText(r: ProxyRoute): string {
	if (r.target.kind === 'ui') return m.px_target_ui();
	return `${r.target.project ?? ''} · ${r.target.service ?? ''}:${r.target.port ?? ''}`;
}

function date(value: string | undefined): string {
	if (!value) return '–';
	return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric'
	}).format(new Date(value));
}

export function shortDate(value: string | undefined): string {
	return date(value);
}

export function daysLeft(value: string | undefined): number {
	if (!value) return 0;
	return Math.max(0, Math.floor((new Date(value).getTime() - Date.now()) / 86_400_000));
}

/** Well-known protocols of TCP targets, for "kein TLS (SSH)". */
const tcpProtocols: Record<number, string> = {
	22: 'SSH',
	25: 'SMTP',
	1883: 'MQTT',
	3306: 'MySQL',
	5432: 'PostgreSQL',
	6379: 'Redis',
	25565: 'Minecraft'
};

/** Certificate column of a route: dot, label and a second line ("GateControl · bis …"). */
export function certView(r: ProxyRoute): { tone: DotTone; label: string; detail: string } | null {
	const c = r.certificate;
	switch (c.status) {
		case 'none':
			return null;
		case 'valid':
			return {
				tone: 'ok',
				label: m.px_cert_valid(),
				detail: itext('gc_cert_until', { date: date(c.notAfter) })
			};
		case 'expiring':
			return {
				tone: 'warn',
				label: m.px_cert_expiring({ days: daysLeft(c.notAfter) }),
				detail: c.error
					? m.px_cert_renew_failed()
					: itext('gc_cert_until', { date: date(c.notAfter) })
			};
		case 'failed':
			return { tone: 'error', label: m.px_cert_failed(), detail: c.error ?? '' };
		case 'paused':
			return { tone: 'warn', label: m.gc_cert_paused(), detail: c.error ?? '' };
		default:
			return { tone: 'info', label: m.gc_cert_pending(), detail: itext('gc_cert_pending_detail') };
	}
}

/** Text instead of a certificate: "kein TLS (SSH)" for TCP, "kein TLS" for HTTP without. */
export function noCertText(r: ProxyRoute): string {
	if (r.sync.status === 'conflict') return '–';
	if (r.kind === 'tcp') {
		const proto = r.target.port ? tcpProtocols[r.target.port] : undefined;
		return proto ? m.gc_cert_none_proto({ proto }) : m.gc_cert_none();
	}
	return m.gc_cert_none();
}

/** The route was not taken over by GateControl (hostname or port taken). */
export function routeConflict(r: ProxyRoute): boolean {
	return r.sync.status === 'conflict';
}

/** Whether a route needs attention (shown under "Warnungen"). */
export function routeWarning(r: ProxyRoute): boolean {
	return (
		!!r.problem ||
		routeConflict(r) ||
		r.sync.status === 'error' ||
		r.gateway?.state === 'offline' ||
		r.gateway?.state === 'error' ||
		r.reachable === false ||
		r.certificate.status === 'expiring' ||
		r.certificate.status === 'failed' ||
		r.dns?.status === 'mismatch'
	);
}

/**
 * The column "Herkunft und Hinweis": whether CON10ER manages the route in GateControl and
 * what to know about it (problems first, then options). `since` is the last heartbeat of an
 * offline gateway.
 */
export function routeHint(
	r: ProxyRoute,
	since?: string
): { managed: boolean; lead?: string; text: string } {
	if (routeConflict(r))
		return {
			managed: false,
			lead: m.gc_hint_conflict_lead(),
			text:
				r.sync.code === 'conflict_port'
					? itext('gc_hint_conflict_port')
					: itext('gc_hint_conflict_domain')
		};
	if (r.problem) return { managed: false, text: r.problem };
	if (r.sync.status === 'error' && r.sync.message) return { managed: false, text: r.sync.message };
	if (r.gateway?.state === 'offline')
		return {
			managed: false,
			text: since
				? itext('gc_hint_offline_since', { since: sinceText(since) })
				: itext('gc_hint_offline')
		};
	if (r.gateway && !r.gateway.configured)
		return { managed: false, text: itext('gc_hint_no_gateway') };
	if (r.certificate.status === 'failed' && r.certificate.error)
		return { managed: true, text: r.certificate.error };
	if (!r.enabled) return { managed: false, text: m.px_hint_disabled() };
	if (r.sync.status === 'skipped' || r.sync.status === 'pending')
		return { managed: false, text: r.sync.message ?? itext('gc_hint_internal') };
	const parts: string[] = [];
	if (r.reachable === false) parts.push(m.px_hint_unreachable());
	if (r.dns?.status === 'mismatch') parts.push(m.dom_hint_dns_elsewhere());
	else if (r.dns?.status === 'missing') parts.push(m.dom_hint_dns_missing());
	if (r.pathPrefix) parts.push(m.gc_hint_path());
	if (r.routeLogin) parts.push(itext('gcb_route_login'));
	if (r.ipAllow.length === 1) parts.push(m.px_hint_ip_allow_one({ range: r.ipAllow[0] ?? '' }));
	else if (r.ipAllow.length) parts.push(m.px_hint_ip_allow());
	if (r.gateway?.mode === 'tunnel') parts.push(m.gc_hint_tunnel());
	return { managed: true, text: parts.join(' · ') };
}

/** "3 h" for "offline seit 3 h". */
function sinceText(value: string): string {
	const s = Math.max(0, Math.round((Date.now() - new Date(value).getTime()) / 1000));
	if (s < 3600) return `${Math.max(1, Math.floor(s / 60))} min`;
	if (s < 86400) return `${Math.floor(s / 3600)} h`;
	return m.gc_days({ n: Math.floor(s / 86400) });
}

/** Zone of a hostname for the filter: the last two labels (example.de). */
export function baseDomain(host: string): string {
	return host.split('.').slice(-2).join('.');
}
