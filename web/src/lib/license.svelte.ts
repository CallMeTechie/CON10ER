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

/** Plans as sold (prices from the concept, Stripe prices are set up by the vendor). */
export const plans = {
	community: { hosts: 3 },
	pro: { hosts: 20, month: 9.9, year: 99, lifetime: 299, trialDays: 14 },
	provider: { tenants: 25, year: 790 },
	providerUnlimited: { year: 1990 }
} as const;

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

/** Shop link for a plan (the shop may use the parameters to preselect it). */
export function shopLink(shopUrl: string, plan: string, trial = false): string {
	try {
		const u = new URL(shopUrl);
		u.searchParams.set('product', 'con10er');
		u.searchParams.set('plan', plan);
		if (trial) u.searchParams.set('trial', '1');
		return u.toString();
	} catch {
		return shopUrl;
	}
}
