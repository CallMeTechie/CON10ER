/**
 * Scanner modules (0.9.0): the image scan is the base module; secret scan,
 * configuration check, host check (CIS), SBOM with licences, the Kubernetes check and
 * the external scan of domains are add-ons the
 * licence enables, the operator offers to tenants and tenants book.
 */
import type { Component } from 'svelte';
import { Globe, KeyRound, Package, Scale, Server, Ship, SlidersHorizontal } from '@lucide/svelte';
import {
	api,
	call,
	type ModuleSeverity,
	type ScanModuleInfo,
	type ScanModuleKey
} from '#lib/api/client.ts';
import { attachmentName } from '#lib/scanexport.ts';
import { downloadBlob } from '#lib/download.ts';
import { formatEuro, getLocale, m } from '#lib/i18n.ts';

export type PaidModule = 'secrets' | 'config' | 'host' | 'sbom' | 'kubernetes' | 'external';

/** Modules with a tab of their own, in display order. */
export const MODULE_TABS = [
	'images',
	'secrets',
	'config',
	'host',
	'sbom',
	'kubernetes',
	'external'
] as const;
export const PAID_MODULES: PaidModule[] = [
	'secrets',
	'config',
	'host',
	'sbom',
	'kubernetes',
	'external'
];

export function isPaid(k: string): k is PaidModule {
	return (PAID_MODULES as string[]).includes(k);
}

export function moduleName(k: ScanModuleKey | string): string {
	switch (k) {
		case 'images':
			return m.sm_mod_images();
		case 'secrets':
			return m.sm_mod_secrets();
		case 'config':
			return m.sm_mod_config();
		case 'host':
			return m.sm_mod_host();
		case 'sbom':
			return m.sm_mod_sbom();
		case 'kubernetes':
			return m.sm_mod_kubernetes();
		case 'external':
			return m.sm_mod_external();
	}
	return k;
}

/** Short name of a module (tab, chip). */
export function moduleShort(k: ScanModuleKey | string): string {
	switch (k) {
		case 'images':
			return m.sm_tab_images();
		case 'secrets':
			return m.sm_tab_secrets();
		case 'config':
			return m.sm_tab_config();
		case 'host':
			return m.sm_tab_host();
		case 'sbom':
			return m.sm_tab_sbom();
		case 'kubernetes':
			return m.sm_short_kubernetes();
		case 'external':
			return m.sm_short_external();
	}
	return k;
}

export const MODULE_ICONS: Record<string, Component> = {
	images: Package,
	secrets: KeyRound,
	config: SlidersHorizontal,
	host: Server,
	sbom: Scale,
	kubernetes: Ship,
	external: Globe
};

/** Short euro amount: "29 €" for whole euros, else "0,40 €". */
export function euroShort(cents: number): string {
	if (cents % 100 === 0) return formatEuro(cents / 100).replace(/[,.]00(?=\s?€|$)/, '');
	return euro(cents);
}

/** Euro amount of cents, e.g. "0,40 €". */
export function euro(cents: number): string {
	return formatEuro(cents / 100);
}

export const SEVERITIES: ModuleSeverity[] = ['critical', 'high', 'medium', 'low', 'info'];

export function sevLabel(s: string): string {
	switch (s) {
		case 'critical':
			return m.sm_sev_critical();
		case 'high':
			return m.sm_sev_high();
		case 'medium':
			return m.sm_sev_medium();
		case 'low':
			return m.sm_sev_low();
		default:
			return m.sm_sev_info();
	}
}

export function sevRank(s: string): number {
	return { critical: 5, high: 4, medium: 3, low: 2, info: 1, negligible: 1 }[s] ?? 0;
}

/** How the tenant pays a module ("Pauschale · 9,00 € / Monat"). */
export function accessText(info: ScanModuleInfo): string {
	const a = info.access;
	switch (a.mode) {
		case 'included':
			return m.sm_mode_included();
		case 'free':
			return a.alwaysFree ? m.sm_mode_always() : m.sm_mode_free();
		case 'flat':
			return m.sm_mode_flat_price({ price: euro(a.priceCents) });
		case 'per_scan':
			return m.sm_mode_per_scan_price({ price: euro(a.priceCents) });
		default:
			return m.sm_mode_none();
	}
}

/** Unit of a price ("pro Monat", "pro Scan"). */
export function priceUnit(mode: string, module: string): string {
	if (mode === 'flat') return m.sm_unit_month();
	if (mode === 'per_scan') {
		if (module === 'external') return m.ext_unit_domain();
		return module === 'host' || module === 'kubernetes' ? m.sm_unit_check() : m.sm_unit_scan();
	}
	return '';
}

export function resultLabel(r: string | undefined): string {
	switch (r) {
		case 'pass':
			return m.sm_res_pass();
		case 'warn':
			return m.sm_res_warn();
		case 'fail':
			return m.sm_res_fail();
		case 'na':
			return m.sm_res_na();
		default:
			return m.sm_res_info();
	}
}

/** Title of a section of the CIS Docker Benchmark. */
export function hostSection(id: string): string {
	return (
		{
			'1': m.sm_hsec_1(),
			'2': m.sm_hsec_2(),
			'3': m.sm_hsec_3(),
			'4': m.sm_hsec_4(),
			'5': m.sm_hsec_5(),
			'6': m.sm_hsec_6(),
			'7': m.sm_hsec_7()
		}[id] ?? id
	);
}

/** Effect of a finding on deploys. */
export function effectLabel(a: string | undefined): string {
	switch (a) {
		case 'block':
			return m.sm_eff_block();
		case 'warn':
			return m.sm_eff_warn();
		default:
			return m.sm_eff_show();
	}
}

export type ModuleExportFormat = 'md' | 'json' | 'csv' | 'sarif' | 'spdx' | 'cyclonedx';

/** Fetches the export of a module run and offers it as a download. */
export async function downloadModuleExport(
	runId: string,
	format: ModuleExportFormat
): Promise<string> {
	let name = `scan-${runId}.${format}`;
	const blob = await call(
		api
			.GET('/scan-modules/runs/{runId}/export', {
				params: {
					path: { runId },
					query: { format, lang: getLocale() === 'en' ? 'en' : 'de' }
				},
				parseAs: 'blob'
			})
			.then((r) => {
				name = attachmentName(r.response.headers.get('Content-Disposition'), name);
				return r;
			})
	);
	downloadBlob(name, blob as Blob);
	return name;
}

/** Label of an export format. */
export function formatLabel(f: ModuleExportFormat): string {
	return {
		md: 'Markdown',
		json: 'JSON',
		csv: 'CSV',
		sarif: 'SARIF 2.1.0',
		spdx: 'SPDX 2.3',
		cyclonedx: 'CycloneDX 1.6'
	}[f];
}

/** Month name of a date ("Dezember"). */
export function monthName(d = new Date()): string {
	return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		month: 'long'
	}).format(d);
}

/** Address of a tab of the vulnerability page. */
export function vulnTabHref(tab: string, extra: Record<string, string> = {}): string {
	const q = new URLSearchParams();
	if (tab !== 'overview') q.set('tab', tab);
	for (const [k, v] of Object.entries(extra)) if (v) q.set(k, v);
	const s = q.toString();
	return '/scans' + (s ? '?' + s : '');
}
