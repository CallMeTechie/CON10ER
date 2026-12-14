/**
 * Domains, built-in proxy and certificates (M25, M27): types and display helpers shared by
 * the pages under /domains.
 */
import type { components } from './api/schema';
import { getLocale, m } from '#lib/i18n.ts';

export type ProxyHost = components['schemas']['ProxyHost'];
export type ProxyRoute = components['schemas']['ProxyRoute'];
export type ProxyRouteInput = components['schemas']['ProxyRouteInput'];
export type ProxySettings = components['schemas']['ProxySettings'];
export type ProxyAccessEntry = components['schemas']['ProxyAccessEntry'];
export type ProxyCertificate = components['schemas']['ProxyCertificate'];
export type AcmeDnsProvider = components['schemas']['AcmeDnsProvider'];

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

/** Certificate column of a route: dot, label and a second line. */
export function certView(r: ProxyRoute): { tone: DotTone; label: string; detail: string } | null {
	const c = r.certificate;
	switch (c.status) {
		case 'none':
			return null;
		case 'valid':
			return {
				tone: 'ok',
				label: m.px_cert_valid(),
				detail: c.name?.startsWith('*.')
					? m.px_cert_wildcard()
					: m.px_cert_until({ date: date(c.notAfter) })
			};
		case 'expiring':
			return {
				tone: 'warn',
				label: m.px_cert_expiring({ days: daysLeft(c.notAfter) }),
				detail: c.error ? m.px_cert_renew_failed() : m.px_cert_until({ date: date(c.notAfter) })
			};
		case 'failed':
			return { tone: 'error', label: m.px_cert_failed(), detail: c.error ?? '' };
		case 'edge':
			return { tone: 'ok', label: m.tun_cert_edge(), detail: m.tun_cert_edge_detail() };
		default:
			return { tone: 'neutral', label: m.px_cert_pending(), detail: m.px_cert_pending_detail() };
	}
}

/** Whether a route needs attention (shown under "Warnungen"). */
export function routeWarning(r: ProxyRoute): boolean {
	return (
		!!r.problem ||
		r.reachable === false ||
		r.certificate.status === 'expiring' ||
		r.certificate.status === 'failed' ||
		r.dns?.status === 'mismatch'
	);
}

/** The "Hinweis" column: problems first, then options. */
export function routeHint(r: ProxyRoute, host: ProxyHost | undefined): string {
	if (r.problem) return r.problem;
	if (r.certificate.status === 'failed' && r.certificate.error) return r.certificate.error;
	if (!r.enabled) return m.px_hint_disabled();
	if (host && (!host.configured || !host.enabled)) return m.px_hint_no_proxy();
	if (r.reachable === false) return m.px_hint_unreachable();
	if (r.dns?.status === 'mismatch') return m.dom_hint_dns_elsewhere();
	if (r.dns?.status === 'missing') return m.dom_hint_dns_missing();
	const parts: string[] = [];
	if (r.basicAuthUsers.length) parts.push(m.px_hint_basic_auth());
	if (r.ipAllow.length === 1 && !r.basicAuthUsers.length)
		parts.push(m.px_hint_ip_allow_one({ range: r.ipAllow[0] ?? '' }));
	else if (r.ipAllow.length) parts.push(m.px_hint_ip_allow());
	if (!parts.length && host?.swarm) parts.push(m.px_hint_swarm());
	return parts.join(' · ');
}

/** Label of a proxy state. */
export function stateLabel(s: ProxyHost['state']): string {
	switch (s) {
		case 'running':
			return m.px_state_running();
		case 'pending':
			return m.px_state_pending();
		case 'stopped':
			return m.px_state_stopped();
		case 'error':
			return m.px_state_error();
		case 'unreachable':
			return m.px_state_unreachable();
		default:
			return m.px_state_off();
	}
}

export function stateTone(s: ProxyHost['state']): 'ok' | 'warn' | 'error' | 'neutral' {
	switch (s) {
		case 'running':
			return 'ok';
		case 'pending':
			return 'warn';
		case 'error':
		case 'unreachable':
			return 'error';
		default:
			return 'neutral';
	}
}

/** Zone of a hostname for the filter: the last two labels (example.de). */
export function baseDomain(host: string): string {
	return host.split('.').slice(-2).join('.');
}

/* Tunnel (M29) */

export type ProxyTunnel = components['schemas']['ProxyTunnel'];
export type ProxyTunnelHostname = components['schemas']['ProxyTunnelHostname'];

/** Label of a tunnel state. */
export function tunnelStateLabel(s: ProxyTunnel['state']): string {
	switch (s) {
		case 'connected':
			return m.tun_state_connected();
		case 'connecting':
			return m.tun_state_connecting();
		case 'pending':
			return m.tun_state_pending();
		case 'stopped':
			return m.tun_state_stopped();
		case 'error':
			return m.tun_state_error();
		case 'unreachable':
			return m.tun_state_unreachable();
		default:
			return m.tun_state_off();
	}
}

export function tunnelStateTone(s: ProxyTunnel['state']): 'ok' | 'warn' | 'error' | 'neutral' {
	switch (s) {
		case 'connected':
			return 'ok';
		case 'connecting':
		case 'pending':
			return 'warn';
		case 'error':
		case 'unreachable':
			return 'error';
		default:
			return 'neutral';
	}
}

/** Label and tone of a hostname's way through the tunnel. */
export function tunnelHostView(h: ProxyTunnelHostname): { tone: DotTone; label: string } {
	switch (h.status) {
		case 'routed':
			return { tone: 'ok', label: m.tun_host_routed() };
		case 'missing':
			return { tone: 'warn', label: m.tun_host_missing() };
		case 'elsewhere':
			return { tone: 'error', label: m.tun_host_elsewhere({ service: h.service ?? '' }) };
		case 'tcp':
			return { tone: 'neutral', label: m.tun_host_tcp() };
		case 'extra':
			return { tone: 'neutral', label: m.tun_host_extra() };
		default:
			return { tone: 'neutral', label: m.tun_host_unknown() };
	}
}
