/**
 * Access to the OVHcloud API. OVH has no simple tokens: an application key and secret and a
 * consumer key, per region. CON10ER keeps them as one value, region:key:secret:consumer
 * (internal/dnsprovider/ovh.go).
 */
export type OvhRegion = 'eu' | 'ca' | 'us';
export const OVH_REGIONS: OvhRegion[] = ['eu', 'ca', 'us'];

/** The rights CON10ER needs for one zone, nothing more (ovhRights in ovh.go). */
export function ovhRights(zone: string): { method: string; path: string }[] {
	const p = `/domain/zone/${zone}`;
	return [
		{ method: 'GET', path: `${p}/record` },
		{ method: 'GET', path: `${p}/record/*` },
		{ method: 'POST', path: `${p}/record` },
		{ method: 'DELETE', path: `${p}/record/*` },
		{ method: 'POST', path: `${p}/refresh` }
	];
}

/** A domain name that may go into the link: nothing that could add rights. */
const ZONE = /^(?=.{1,253}$)([a-z0-9_]([a-z0-9_-]*[a-z0-9_])?\.)+[a-z0-9-]*[a-z0-9]$/;

/** OVH page "create token" with exactly these rights filled in, '' without a valid zone. */
export function ovhTokenUrl(region: OvhRegion, zone: string): string {
	const z = zone.trim().toLowerCase().replace(/\.$/, '');
	if (!ZONE.test(z)) return '';
	const q = ovhRights(z).map((r) => `${r.method}=${r.path}`);
	return `https://auth.${region}.ovhcloud.com/api/createToken?${q.join('&')}`;
}

/** One value of the four parts, '' while one is missing. */
export function ovhToken(region: OvhRegion, key: string, secret: string, consumer: string): string {
	const parts = [key, secret, consumer].map((s) => s.trim());
	return parts.every(Boolean) ? [region, ...parts].join(':') : '';
}
