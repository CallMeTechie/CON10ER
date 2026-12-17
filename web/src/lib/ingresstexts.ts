// Texts that name GateControl, with the message used instead while CON10ER
// Edge is the entrance (`edge`) or no entrance is set up (`none`, else the
// Edge text). Pure data, so scripts/test-ingress-texts.ts can check that the
// domain views show no GateControl text with Edge (0.4.1).

export type IngressModeName = 'gatecontrol' | 'edge' | 'none';

export const INGRESS_TEXTS: Record<string, { edge: string; none?: string }> = {
	gc_rd_conflict: { edge: 'v041_ie_gc_rd_conflict' },
	gc_rd_sync_error: { edge: 'v041_ie_gc_rd_sync_error', none: 'v041_in_gc_rd_sync_error' },
	gc_rd_synced: { edge: 'v041_ie_gc_rd_synced', none: 'v041_in_gc_rd_synced' },
	gc_rd_not_synced: { edge: 'v041_ie_gc_rd_not_synced', none: 'v041_in_gc_rd_not_synced' },
	px_route_host: { edge: 'v041_ie_px_route_host' },
	gc_rd_tls_auto: { edge: 'v041_ie_gc_rd_tls_auto', none: 'v041_in_gc_rd_tls_auto' },
	gc_rd_tls_tcp_auto: { edge: 'v041_ie_gc_rd_tls_tcp_auto', none: 'v041_in_gc_rd_tls_tcp_auto' },
	gc_rd_tls_tcp_hint: { edge: 'v041_ie_gc_rd_tls_tcp_hint', none: 'v041_in_gc_rd_tls_tcp_hint' },
	gc_rd_tls_tcp_old: { edge: 'v041_ie_gc_rd_tls_tcp_old' },
	gcb_route_login: { edge: 'v041_ie_gcb_route_login' },
	gc_rd_no_gateway_note: {
		edge: 'v041_ie_gc_rd_no_gateway_note',
		none: 'v041_in_gc_rd_no_gateway_note'
	},
	dom_proxy_host: { edge: 'v041_ie_dom_proxy_host' },
	dom_wz_cert_single: { edge: 'v041_ie_dom_wz_cert_single', none: 'v041_in_dom_wz_cert_single' },
	dom_wz_routes: { edge: 'v041_ie_dom_wz_routes', none: 'v041_in_dom_wz_routes' },
	dom_wz_routes_http: { edge: 'v041_ie_dom_wz_routes_http', none: 'v041_in_dom_wz_routes_http' },
	dom_wz_routes_tcp: { edge: 'v041_ie_dom_wz_routes_tcp', none: 'v041_in_dom_wz_routes_tcp' },
	dom_wz_sub1: { edge: 'v041_ie_dom_wz_sub1', none: 'v041_in_dom_wz_sub1' },
	gc_wz_cert_one: { edge: 'v041_ie_gc_wz_cert_one', none: 'v041_in_gc_wz_cert_one' },
	gc_wz_certs: { edge: 'v041_ie_gc_wz_certs', none: 'v041_in_gc_wz_certs' },
	gc_wz_dns_target: { edge: 'v041_ie_gc_wz_dns_target' },
	gcb_cert_by_gc: { edge: 'v041_ie_gcb_cert_by_gc', none: 'v041_in_gcb_cert_by_gc' },
	gcb_wz_route_login: { edge: 'v041_ie_gcb_wz_route_login', none: 'v041_in_gcb_wz_route_login' },
	par3_wz_dns_set: { edge: 'v041_ie_par3_wz_dns_set', none: 'v041_in_par3_wz_dns_set' },
	dom_cert_single: { edge: 'v041_ie_dom_cert_single', none: 'v041_in_dom_cert_single' },
	dom_entry_for: { edge: 'v041_ie_dom_entry_for' },
	dom_flow_proxy: { edge: 'v041_ie_dom_flow_proxy' },
	dom_proxy_host_hint: { edge: 'v041_ie_dom_proxy_host_hint', none: 'v041_in_dom_proxy_host_hint' },
	dom_pv_cert: { edge: 'v041_ie_dom_pv_cert', none: 'v041_in_dom_pv_cert' },
	dom_pv_http: { edge: 'v041_ie_dom_pv_http', none: 'v041_in_dom_pv_http' },
	dom_pv_http_one: { edge: 'v041_ie_dom_pv_http_one', none: 'v041_in_dom_pv_http_one' },
	dom_pv_network_pre: { edge: 'v041_ie_dom_pv_network_pre', none: 'v041_in_dom_pv_network_pre' },
	dom_pv_network_post: { edge: 'v041_ie_dom_pv_network_post' },
	gc_sd_certs: { edge: 'v041_ie_gc_sd_certs', none: 'v041_in_gc_sd_certs' },
	gc_sd_no_gateway: { edge: 'v041_ie_gc_sd_no_gateway', none: 'v041_in_gc_sd_no_gateway' },
	gc_sd_not_connected: { edge: 'v041_ie_gc_sd_not_connected', none: 'v041_in_gc_sd_not_connected' },
	gc_cert_pending_detail: {
		edge: 'v041_ie_gc_cert_pending_detail',
		none: 'v041_in_gc_cert_pending_detail'
	},
	gc_cert_until: { edge: 'v041_ie_gc_cert_until', none: 'v041_in_gc_cert_until' },
	gc_hint_conflict_domain: { edge: 'v041_ie_gc_hint_conflict_domain' },
	gc_hint_conflict_port: { edge: 'v041_ie_gc_hint_conflict_port' },
	gc_hint_internal: { edge: 'v041_ie_gc_hint_internal', none: 'v041_in_gc_hint_internal' },
	gc_hint_no_gateway: { edge: 'v041_ie_gc_hint_no_gateway', none: 'v041_in_gc_hint_no_gateway' },
	gc_hint_offline: { edge: 'v041_ie_gc_hint_offline' },
	gc_hint_offline_since: { edge: 'v041_ie_gc_hint_offline_since' },
	dom_cert_after_apply: {
		edge: 'v041_ie_dom_cert_after_apply',
		none: 'v041_in_dom_cert_after_apply'
	},
	dom_cert_issuing: { edge: 'v041_ie_dom_cert_issuing', none: 'v041_in_dom_cert_issuing' },
	dom_reason_host_network: {
		edge: 'v041_ie_dom_reason_host_network',
		none: 'v041_in_dom_reason_host_network'
	},
	dom_reason_mqtt_passthrough: {
		edge: 'v041_ie_dom_reason_mqtt_passthrough',
		none: 'v041_in_dom_reason_mqtt_passthrough'
	},
	dom_reason_mqtt_tls: { edge: 'v041_ie_dom_reason_mqtt_tls', none: 'v041_in_dom_reason_mqtt_tls' },
	dom_reason_tcp_port: { edge: 'v041_ie_dom_reason_tcp_port', none: 'v041_in_dom_reason_tcp_port' },
	dom_reason_udp: { edge: 'v041_ie_dom_reason_udp', none: 'v041_in_dom_reason_udp' },
	dom_rec_ok: { edge: 'v041_ie_dom_rec_ok', none: 'v041_in_dom_rec_ok' },
	dom_short_admin: { edge: 'v041_ie_dom_short_admin' },
	dom_short_admin_ip: { edge: 'v041_ie_dom_short_admin_ip' },
	gc_sd_cert_valid: { edge: 'v041_ie_gc_sd_cert_valid', none: 'v041_in_gc_sd_cert_valid' },
	gc_ov_subtitle: { edge: 'v041_ie_gc_ov_subtitle', none: 'v041_in_gc_ov_subtitle' },
	gc_stat_certs_ok: { edge: 'v041_ie_gc_stat_certs_ok', none: 'v041_in_gc_stat_certs_ok' },
	gc_stat_no_gc: { edge: 'v041_ie_gc_stat_no_gc', none: 'v041_in_gc_stat_no_gc' },
	gc_col_gateway: { edge: 'v041_ie_gc_col_gateway' },
	px_routes_caption: { edge: 'v041_ie_px_routes_caption' },
	gc_stat_gateways: { edge: 'v041_ie_gc_stat_gateways' },
	gcb_certs_text: { edge: 'v041_ie_gcb_certs_text', none: 'v041_in_gcb_certs_text' },
	gc_dns_cert_note: { edge: 'v041_ie_gc_dns_cert_note', none: 'v041_in_gc_dns_cert_note' },
	dns_wildcard_head: { edge: 'v041_ie_dns_wildcard_head', none: 'v041_in_dns_wildcard_head' },
	dns_toggle_dyndns: { edge: 'v041_ie_dns_toggle_dyndns' },
	dns_toggle_dyndns_hint: { edge: 'v041_ie_dns_toggle_dyndns_hint' }
};

/** Message key of `key` for the entrance `mode` (unknown mode: as for GateControl). */
export function ingressKey(key: string, mode: string | undefined): string {
	const alt = Object.hasOwn(INGRESS_TEXTS, key) ? INGRESS_TEXTS[key] : undefined;
	if (!alt) return key;
	if (mode === 'edge') return alt.edge;
	if (mode === 'none') return alt.none ?? alt.edge;
	return key;
}

/**
 * Texts of GateControl that the domain views show only while GateControl is
 * the entrance (in branches for GateControl): exempt from the check.
 */
export const GATECONTROL_ONLY = [
	'gc_conflict_view',
	'gc_def_waf_license',
	'gc_def_waf_old',
	'gc_rd_waf',
	'gc_rd_protection_hint',
	'gc_rd_protection_link',
	'gc_wz_conflicts',
	'gc_wz_no_conflicts',
	'gcb_wz_no_gc',
	'gc_ov_subtitle_none'
];
