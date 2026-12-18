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

export function longDate(value: string | undefined): string {
	return date(value);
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

export type RouteCertificate = components['schemas']['ProxyRouteCertificate'];
export type IngressHostState = components['schemas']['IngressHost']['state'];

/** "19.12. 06:25" (local time): when the next attempt is due. */
export function shortDateTime(value: string | undefined): string {
	if (!value) return '–';
	const { day, time } = dayAndTime(value);
	return `${day} ${time}`;
}

/** "19.12." and "06:25" (local time) for texts like "am {day} um {time}". */
export function dayAndTime(value: string): { day: string; time: string } {
	const d = new Date(value);
	const loc = getLocale() === 'en' ? 'en-GB' : 'de-DE';
	const day = new Intl.DateTimeFormat(loc, { day: '2-digit', month: '2-digit' }).format(d);
	return {
		day,
		time: new Intl.DateTimeFormat(loc, { hour: '2-digit', minute: '2-digit' }).format(d)
	};
}

/** Whether the CA's rate limit still holds for a certificate (retry is pointless until then). */
export function rateLimitHolds(c: RouteCertificate): boolean {
	return !!c.rateLimited && !!c.nextAttempt && new Date(c.nextAttempt).getTime() > Date.now();
}

/** The CA is Let's Encrypt (its errors say so). */
export function fromLetsEncrypt(c: RouteCertificate): boolean {
	return /let.?s.?encrypt/i.test(`${c.error ?? ''} ${c.detail ?? ''}`);
}

/**
 * Certificate column: dot, label and a second line ("CON10ER Edge · bis …"); `warning` is a
 * failed renewal while the certificate is still served, `raw` the CA's own error (tooltip).
 */
export type CertView = {
	tone: DotTone;
	label: string;
	detail: string;
	warning?: string;
	raw?: string;
};

/** Why the last order failed and when the next one is due, in plain words. */
function failureText(c: RouteCertificate): string {
	const reason = c.rateLimited
		? fromLetsEncrypt(c)
			? m.v06c_cert_limit_le()
			: m.v06c_cert_limit_ca()
		: (c.error ?? '');
	if (!c.nextAttempt) return reason;
	const next = m.v06c_cert_next_attempt({ time: shortDateTime(c.nextAttempt) });
	return reason ? `${reason} – ${next}` : next;
}

/** Certificate column of a route (its own hostname). */
export function certView(r: ProxyRoute): CertView | null {
	return certViewOf(r.certificate);
}

/** Certificate column of one certificate (a route's or an alias'). */
export function certViewOf(c: RouteCertificate): CertView | null {
	const raw = c.detail && c.detail !== c.error ? c.detail : undefined;
	switch (c.status) {
		case 'none':
			return null;
		case 'valid':
			return {
				tone: 'ok',
				label: m.px_cert_valid(),
				detail: itext('gc_cert_until', { date: date(c.notAfter) }),
				warning: c.error ? m.v06c_cert_renew_failed({ text: failureText(c) }) : undefined,
				raw
			};
		case 'expiring':
			return {
				tone: 'warn',
				label: m.px_cert_expiring({ days: daysLeft(c.notAfter) }),
				detail: itext('gc_cert_until', { date: date(c.notAfter) }),
				warning: c.error ? m.v06c_cert_renew_failed({ text: failureText(c) }) : undefined,
				raw
			};
		case 'failed':
			return { tone: 'error', label: m.px_cert_failed(), detail: failureText(c), raw };
		case 'paused':
			return { tone: 'warn', label: m.gc_cert_paused(), detail: c.error ?? '', raw };
		default:
			return { tone: 'info', label: m.gc_cert_pending(), detail: itext('gc_cert_pending_detail') };
	}
}

/** Whether a certificate is usable (served and not expired). */
export function certServed(c: RouteCertificate): boolean {
	return c.status === 'valid' || c.status === 'expiring';
}

/** The entrance reaches the host of a route (CON10ER Edge: directly, via agent or cluster). */
export function edgeReaches(state: IngressHostState | undefined): boolean {
	return (
		state === 'edge_direct' ||
		state === 'edge_agent' ||
		state === 'edge_agent_manager' ||
		state === 'edge_kubernetes'
	);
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

/**
 * How CON10ER Edge reaches the host of a route (`edge` set only while Edge is the entrance):
 * the gateway columns and hints of GateControl do not apply then.
 */
export type EdgeHostInfo = { state: IngressHostState; message?: string };

/** Whether a route needs attention (shown under "Warnungen"). */
export function routeWarning(r: ProxyRoute, edge?: EdgeHostInfo): boolean {
	const gatewayDown = edge
		? !edgeReaches(edge.state)
		: r.gateway?.state === 'offline' || r.gateway?.state === 'error';
	const certs = [r.certificate, ...(r.aliasCertificates ?? [])];
	return (
		!!r.problem ||
		routeConflict(r) ||
		r.sync.status === 'error' ||
		gatewayDown ||
		r.reachable === false ||
		certs.some((c) => c.status === 'expiring' || c.status === 'failed' || !!c.error) ||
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
	since?: string,
	edge?: EdgeHostInfo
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
	if (edge && !edgeReaches(edge.state))
		return { managed: false, text: edge.message || itext('gc_hint_no_gateway') };
	if (!edge && r.gateway?.state === 'offline')
		return {
			managed: false,
			text: since
				? itext('gc_hint_offline_since', { since: sinceText(since) })
				: itext('gc_hint_offline')
		};
	if (!edge && r.gateway && !r.gateway.configured)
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
