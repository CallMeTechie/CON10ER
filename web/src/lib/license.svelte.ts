/** Editions and licence (M34): types, the shared summary for badges and the banner, the plan catalog. */
import { api, call } from '#lib/api/client.ts';
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';

type Schemas = components['schemas'];
export type LicenseStatus = Schemas['LicenseStatus'];
export type LicenseSummary = Schemas['LicenseSummary'];
export type LicenseFeature = Schemas['LicenseFeature'];
export type Edition = Schemas['LicenseEdition'];
export type FeatureKey = LicenseFeature['key'];

/** Boolean features in the order of the licence page. */
export const featureRows: FeatureKey[] = [
	'sso',
	'four_eyes',
	'monitoring_alerts',
	'app_catalog_git',
	'wildcard_certs',
	'custom_branding',
	'priority_support',
	'tenant_ips'
];

export function featureLabel(key: FeatureKey): string {
	switch (key) {
		case 'sso':
			return m.lic_f_sso();
		case 'four_eyes':
			return m.lic_f_four_eyes();
		case 'monitoring_alerts':
			return m.lic_f_monitoring_alerts();
		case 'app_catalog_git':
			return m.lic_f_app_catalog_git();
		case 'wildcard_certs':
			return m.lic_f_wildcard_certs();
		case 'custom_branding':
			return m.lic_f_custom_branding();
		case 'priority_support':
			return m.lic_f_priority_support();
		case 'tenant_ips':
			return m.lic_f_tenant_ips();
		case 'max_hosts':
			return m.lic_f_hosts();
		case 'max_tenants':
			return m.lic_f_tenants();
		case 'scan_secrets':
			return m.sm_mod_secrets();
		case 'scan_config':
			return m.sm_mod_config();
		case 'scan_host_cis':
			return m.sm_mod_host();
		case 'scan_sbom':
			return m.sm_mod_sbom();
		case 'scan_k8s':
			return m.sm_mod_kubernetes();
		case 'scan_external':
			return m.sm_mod_external();
		case 'scan_secrets_quota':
		case 'scan_config_quota':
		case 'scan_host_cis_quota':
		case 'scan_sbom_quota':
		case 'scan_k8s_quota':
		case 'scan_external_quota':
			return m.lic_f_scan_quota({ module: featureLabel(key.replace('_quota', '') as FeatureKey) });
	}
}

export function editionName(e: Edition | undefined): string {
	switch (e) {
		case 'pro':
			return m.lic_ed_pro();
		case 'provider':
			return m.lic_ed_provider();
		case 'operator':
			return m.lic_ed_operator();
		default:
			return m.lic_ed_community();
	}
}

/** The effective edition for every signed-in account (badges, banner, locks). */
class LicenseInfo {
	summary = $state<LicenseSummary | undefined>();
	#loading = false;

	get edition(): Edition {
		return this.summary?.edition ?? 'community';
	}

	/** Whether a boolean feature is on (unknown while loading: treated as on, the server decides). */
	has(key: FeatureKey): boolean {
		const v = this.summary?.values[key];
		return v === undefined ? true : v !== 0;
	}

	limit(key: FeatureKey): number {
		return this.summary?.values[key] ?? -1;
	}

	async refresh() {
		if (this.#loading || !session.user) return;
		this.#loading = true;
		try {
			this.summary = await call(api.GET('/license/summary'));
		} catch {
			// keep the last state
		} finally {
			this.#loading = false;
		}
	}
}

export const licenseInfo = new LicenseInfo();

/** Plans as sold (prices of the shop; Pro incl. VAT, Provider net). */
export const plans = {
	community: { hosts: 3 },
	pro: { hosts: 20, month: 9.9, year: 99, lifetime: 299 },
	provider: { tenants: 25, year: 790 },
	providerUnlimited: { year: 1990 }
} as const;

export type Offer = Schemas['LicenseOffer'];
export type Interval = Offer['interval'];
/** The plan cards of the licence page (the internal operator plan has none). */
export type PlanCard = 'community' | 'pro' | 'provider' | 'unlimited';

/** "9,90 €", "1.990 €" (de) or "€9.90", "€1,990" (en). */
export function formatPrice(value: number, locale: string): string {
	const digits = Number.isInteger(value) ? 0 : 2;
	return new Intl.NumberFormat(locale.startsWith('en') ? 'en-US' : 'de-DE', {
		style: 'currency',
		currency: 'EUR',
		minimumFractionDigits: digits,
		maximumFractionDigits: digits
	}).format(value);
}

/** Interval of a plan slug of ACTIV.8 (con10er-pro-monthly → month). */
export function planInterval(plan: string | undefined): Interval | undefined {
	const p = plan ?? '';
	if (p.includes('monthly')) return 'month';
	if (p.includes('yearly')) return 'year';
	if (p.includes('lifetime')) return 'lifetime';
	return undefined;
}

/** The plan card of the stored licence (undefined: operator, no card). */
export function planCard(st: LicenseStatus): PlanCard | undefined {
	if (st.state === 'none') return 'community';
	switch (st.licensedEdition) {
		case 'pro':
			return 'pro';
		case 'provider':
			return (st.plan ?? '').includes('unlimited') ? 'unlimited' : 'provider';
		case 'operator':
			return undefined;
		default:
			return 'community';
	}
}

/** Order of the plan cards: lower cards are a change, higher ones an upgrade. */
export const cardRank: Record<PlanCard, number> = {
	community: 0,
	pro: 1,
	provider: 2,
	unlimited: 3
};

/** Upgrade link into the shop (plan preselected, return link to this page). */
export function offerUrl(st: LicenseStatus, plan: Offer['plan'], interval: Interval): string {
	return (
		st.offers.find((o) => o.plan === plan && o.interval === interval)?.url ??
		st.offers.find((o) => o.plan === plan)?.url ??
		st.shopUrl
	);
}
