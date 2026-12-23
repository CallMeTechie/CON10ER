/**
 * Domains per project (M26): types and display helpers for the Domains tab of a stack, the
 * "Domain zuweisen" wizard and the overview.
 */
import { itext } from '#lib/ingress.svelte.ts';
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';
import { daysLeft, type DotTone } from '#lib/proxy.ts';

export type StackDomainProposal = components['schemas']['StackDomainProposal'];
export type StackDomainService = components['schemas']['StackDomainService'];
export type StackDomainChoice = components['schemas']['StackDomainChoice'];
export type StackDomainInput = components['schemas']['StackDomainInput'];
export type StackDomainApplyResult = components['schemas']['StackDomainApplyResult'];
export type DomainDnsStatus = components['schemas']['DomainDnsStatus'];
export type DomainDnsRecord = components['schemas']['DomainDnsRecord'];
export type DomainMode = StackDomainService['mode'];
export type RouteCertificate = components['schemas']['ProxyRouteCertificate'];

export const MODES: DomainMode[] = ['main', 'subdomain', 'path', 'tcp', 'internal'];

export function modeLabel(mode: DomainMode): string {
	switch (mode) {
		case 'main':
			return m.dom_mode_main();
		case 'subdomain':
			return m.dom_mode_subdomain();
		case 'path':
			return m.dom_mode_path();
		case 'tcp':
			return m.dom_mode_tcp();
		default:
			return m.dom_mode_internal();
	}
}

function sourceText(source: string | undefined): string {
	switch (source) {
		case 'image':
			return m.dom_src_image();
		case 'expose':
			return m.dom_src_expose();
		case 'label':
			return m.dom_src_label();
	}
	return '';
}

/** Full reason of a decision ("Warum"), translated from its code. */
export function reasonText(s: StackDomainService): string {
	const p = s.reason.params ?? {};
	const port = p.port ?? String(s.port ?? '');
	const proto = p.proto ?? 'HTTP';
	switch (s.reason.code) {
		case 'main_public_port':
			return m.dom_reason_main_public_port({ published: p.published ?? '443', port, proto });
		case 'main_label':
			return m.dom_reason_main_label();
		case 'main_name':
			return m.dom_reason_main_name({ name: p.name ?? s.service, port, proto });
		case 'main_root':
			return m.dom_reason_main_root({ port, proto });
		case 'main_published':
			return m.dom_reason_main_published({ port, proto });
		case 'main_only':
			return m.dom_reason_main_only({ port, proto });
		case 'main_http':
			return m.dom_reason_main_http({ port, proto });
		case 'api':
			return m.dom_reason_api({
				port,
				src: sourceText(p.source),
				name: p.name ?? s.service,
				path: p.path ?? `/${s.service}`
			});
		case 'http_sub':
			return m.dom_reason_http_sub({ port, src: sourceText(p.source) });
		case 'admin_tool':
			return m.dom_reason_admin_tool();
		case 'database':
			return m.dom_reason_database({ port });
		case 'cache':
			return p.users ? m.dom_reason_cache({ users: p.users }) : m.dom_reason_cache_none();
		case 'search':
			return m.dom_reason_search();
		case 'queue':
			return m.dom_reason_queue();
		case 'mqtt_tls':
			return itext('dom_reason_mqtt_tls');
		case 'mqtt_passthrough':
			return itext('dom_reason_mqtt_passthrough');
		case 'tcp_port':
			return itext('dom_reason_tcp_port', { what: p.what ?? '', port });
		case 'protocol_internal':
			return m.dom_reason_protocol_internal({ what: p.what ?? '', port });
		case 'worker':
			return m.dom_reason_worker();
		case 'no_port':
			return m.dom_reason_no_port();
		case 'unknown_port':
			return m.dom_reason_unknown_port({ port });
		case 'host_network':
			return itext('dom_reason_host_network');
		case 'udp':
			return itext('dom_reason_udp');
		case 'udp_tcp':
			return m.dom_reason_udp_tcp({ port });
	}
	return s.reason.text;
}

/** Short reason for the wizard ("einziger Dienst mit Port 443"). */
export function shortReason(s: StackDomainService): string {
	const p = s.reason.params ?? {};
	const port = p.port ?? String(s.port ?? '');
	if (s.mode !== s.proposedMode) return m.dom_short_changed({ mode: modeLabel(s.proposedMode) });
	switch (s.reason.code) {
		case 'main_public_port':
			return m.dom_short_main_public_port({ published: p.published ?? '443' });
		case 'api':
		case 'http_sub':
			return m.dom_short_http({ port });
		case 'admin_tool':
			return s.ipAllow.length ? itext('dom_short_admin_ip') : itext('dom_short_admin');
		case 'database':
			return m.dom_short_database();
		case 'cache':
			return m.dom_short_cache();
		case 'search':
			return m.dom_short_search();
		case 'queue':
			return m.dom_short_queue();
		case 'mqtt_tls':
		case 'mqtt_passthrough':
			return m.dom_short_mqtt();
		case 'tcp_port':
			return m.dom_short_tcp({ what: p.what ?? '' });
		case 'protocol_internal':
			return p.what ?? '';
		case 'worker':
		case 'no_port':
			return m.dom_short_no_port();
		case 'unknown_port':
			return m.dom_short_unknown_port({ port });
		case 'host_network':
			return m.dom_short_host_network();
		case 'udp':
			return m.dom_short_udp();
		case 'udp_tcp':
			return m.dom_short_udp_tcp();
	}
	if (s.reason.code.startsWith('main_')) return m.dom_short_http({ port });
	return s.reason.text;
}

/** Address column: URL, host:port or "db:5432 im Projektnetz". */
export function addressText(s: StackDomainService): string {
	if (s.mode !== 'internal') return s.address ?? '';
	if (!s.port) return m.dom_internal_no_port();
	return m.dom_internal_address({ service: s.service, port: String(s.port) });
}

/** Address without the scheme (wizard). */
export function bareAddress(s: StackDomainService): string {
	return (s.address ?? '').replace(/^https?:\/\//, '');
}

export function dnsView(d: DomainDnsStatus | undefined): { tone: DotTone; label: string } | null {
	if (!d) return null;
	if (d.warning) return { tone: 'warn', label: m.dom_dns_tunnel_zone() };
	switch (d.status) {
		case 'ok':
			return { tone: 'ok', label: m.dom_dns_ok() };
		case 'partial':
			return { tone: 'warn', label: m.dom_dns_partial() };
		case 'mismatch':
			return { tone: 'error', label: m.dom_dns_mismatch() };
		case 'missing':
			return { tone: 'warn', label: m.dom_dns_missing() };
		default:
			return { tone: 'neutral', label: m.dom_dns_unknown() };
	}
}

/** Second line of the DNS column in the overview: provider, wildcard or what it points to. */
export function dnsDetail(d: DomainDnsStatus | undefined, expected?: string): string {
	if (!d) return '';
	if (d.warning) return d.warning;
	if (d.status === 'mismatch') {
		const found = [...d.ipv4, ...d.ipv6][0] ?? '';
		return expected ? m.dom_dns_instead({ found, expected }) : found;
	}
	if (d.status === 'missing') return m.dom_dns_missing_detail();
	if (d.status === 'unknown') return d.error ? m.dom_dns_failed() : m.dom_dns_no_target();
	const parts: string[] = [];
	if (d.wildcard) parts.push(m.dom_dns_wildcard());
	// The provider is already named at the hostname that does not come from the wildcard.
	else if (d.provider) parts.push(providerName(d.provider));
	return parts.join(' · ');
}

export function recordView(status: DomainDnsRecord['status']): { tone: DotTone; label: string } {
	switch (status) {
		case 'ok':
			return { tone: 'ok', label: itext('dom_rec_ok') };
		case 'mismatch':
			return { tone: 'error', label: m.dom_rec_mismatch() };
		case 'missing':
			return { tone: 'warn', label: m.dom_rec_missing() };
		default:
			return { tone: 'neutral', label: m.dom_rec_unknown() };
	}
}

/** Certificate column of a service row. */
export function certCell(
	s: StackDomainService,
	applied: boolean
): { tone: DotTone; label: string } | null {
	if (s.mode === 'internal' || (s.mode === 'tcp' && !s.tls)) return null;
	const c = s.certificate;
	if (!c) return applied ? null : { tone: 'info', label: itext('dom_cert_after_apply') };
	switch (c.status) {
		case 'valid':
			return { tone: 'ok', label: itext('gc_sd_cert_valid') };
		case 'expiring':
			return { tone: 'warn', label: m.px_cert_expiring({ days: daysLeft(c.notAfter) }) };
		case 'failed':
			return { tone: 'error', label: m.px_cert_failed() };
		case 'none':
			return null;
		default:
			return { tone: 'info', label: itext('dom_cert_issuing') };
	}
}

/** Certificate state of an existing route (Domains tab, before it is taken over). */
export function routeCertView(
	c: StackDomainService['certificate']
): { tone: DotTone; label: string } | null {
	switch (c?.status) {
		case undefined:
		case 'none':
			return null;
		case 'valid':
			return { tone: 'ok', label: itext('gc_sd_cert_valid') };
		case 'expiring':
			return { tone: 'warn', label: m.px_cert_expiring({ days: daysLeft(c.notAfter) }) };
		case 'failed':
			return { tone: 'error', label: m.px_cert_failed() };
		default:
			return { tone: 'info', label: itext('dom_cert_issuing') };
	}
}

const providerNames: Record<string, string> = {
	hetzner: 'Hetzner DNS',
	cloudflare: 'Cloudflare',
	inwx: 'INWX',
	ionos: 'IONOS',
	desec: 'deSEC',
	ovh: 'OVH',
	rfc2136: 'RFC 2136',
	strato: 'Strato',
	con10er: 'CON10ER-Zone'
};

export function providerName(p: string | undefined): string {
	return p ? (providerNames[p] ?? p) : '';
}

/** Choices to send back: what the person decided per service. */
export function choicesOf(services: StackDomainService[]): StackDomainChoice[] {
	return services.map((s) => ({
		service: s.service,
		mode: s.mode,
		...(s.mode !== 'internal'
			? {
					port: s.port,
					label: s.label,
					path: s.path,
					...(s.mode === 'path' ? { stripPrefix: !!s.stripPrefix } : {}),
					entryPort: s.entryPort,
					tls: s.tls,
					routeLogin: s.routeLogin,
					ipAllow: s.ipAllow
				}
			: {})
	}));
}

/** Choice after the person picked another mode: the server fills sensible defaults. */
export function withMode(s: StackDomainService, mode: DomainMode): StackDomainChoice {
	return { service: s.service, mode };
}

/** Name of a route as the mockups list it: "shop", "api", "admin" (first label). */
export function shortHost(host: string, domain: string): string {
	if (host === domain) return domain.split('.')[0] ?? domain;
	return host.endsWith(`.${domain}`) ? host.slice(0, -domain.length - 1) : host;
}
