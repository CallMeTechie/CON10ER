/**
 * DNS (M28): zones with a wildcard at the own DNS provider or with CON10ER as the DNS
 * server of a delegated zone. Types, labels and the small helpers shared by the settings
 * card and the wizards.
 */
import { api, call } from '#lib/api/client.ts';
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';

type S = components['schemas'];
export type DnsZone = S['DnsZone'];
export type DnsZoneCheck = S['DnsZoneCheck'];
export type DnsCheckRow = S['DnsCheckRow'];
export type DnsCheckItem = S['DnsCheckItem'];
export type DnsCheckCell = S['DnsCheckCell'];
export type DnsRecord = S['DnsRecord'];
export type DnsRecordList = S['DnsRecordList'];
export type DnsServerStatus = S['DnsServerStatus'];
export type DnsAccessZone = S['DnsAccessZone'];
export type DnsTakeOverZone = S['DnsTakeOverZone'];
export type DnsProvider = S['DnsProvider'];
export type DnsCheckKind = S['DnsCheckRequest']['kind'];

/** Providers in the order of the interface; `api` = CON10ER can set records itself. */
export const PROVIDERS: { id: DnsProvider; api: boolean }[] = [
	{ id: 'cloudflare', api: true },
	{ id: 'hetzner', api: true },
	{ id: 'inwx', api: true },
	{ id: 'ionos', api: true },
	{ id: 'ovh', api: true },
	{ id: 'strato', api: false },
	{ id: 'desec', api: true },
	{ id: 'other', api: false }
];

export function providerLabel(p: DnsProvider | undefined): string {
	switch (p) {
		case 'cloudflare':
			return 'Cloudflare';
		case 'hetzner':
			return 'Hetzner DNS';
		case 'inwx':
			return 'INWX';
		case 'ionos':
			return 'IONOS';
		case 'ovh':
			return 'OVH';
		case 'strato':
			return 'Strato';
		case 'desec':
			return 'deSEC';
		default:
			return m.dns_provider_other();
	}
}

export function hasApi(p: DnsProvider | undefined): boolean {
	return PROVIDERS.some((x) => x.id === p && x.api);
}

/** Guess the provider from the label of a name server (dnscheck.ProviderLabel). */
export function providerFromLabel(label: string): DnsProvider | undefined {
	const l = label.toLowerCase();
	if (l.includes('hetzner')) return 'hetzner';
	if (l.includes('cloudflare')) return 'cloudflare';
	if (l.includes('inwx')) return 'inwx';
	if (l.includes('ionos')) return 'ionos';
	if (l.includes('ovh')) return 'ovh';
	if (l.includes('strato')) return 'strato';
	if (l.includes('desec')) return 'desec';
	return undefined;
}

/** Which provider answers for a domain (from its NS records). */
export async function detectProvider(
	domain: string
): Promise<{ host: string; provider?: DnsProvider } | undefined> {
	const r = await call(api.POST('/dns/lookups', { body: { name: domain, type: 'NS' } })).catch(
		() => undefined
	);
	const host = r?.rows[0]?.cells.find((c) => c.values?.length)?.values?.[0];
	return host ? { host: host.replace(/\.$/, ''), provider: providerFromLabel(host) } : undefined;
}

export function parentOf(zone: string): string {
	const i = zone.indexOf('.');
	return i < 0 ? '' : zone.slice(i + 1);
}

/** Name of `fqdn` relative to `zone` ("@" for the zone itself). */
export function relativeTo(fqdn: string, zone: string): string {
	const f = fqdn.replace(/\.$/, '');
	if (f === zone) return '@';
	return f.endsWith('.' + zone) ? f.slice(0, -zone.length - 1) : f;
}

/** The records to enter at the provider of the parent zone for a delegation. */
export function delegationRecords(z: DnsZone): { type: string; name: string; value: string }[] {
	const parent = z.parentZone ?? parentOf(z.name);
	const rel = (n: string) => relativeTo(n, parent);
	const out = z.nameservers.map((ns) => ({ type: 'NS', name: rel(z.name), value: ns + '.' }));
	const ns1 = z.nameservers[0] ?? 'ns1.' + z.name;
	if (z.targetIpv4) out.push({ type: 'A', name: rel(ns1), value: z.targetIpv4 });
	if (z.targetIpv6) out.push({ type: 'AAAA', name: rel(ns1), value: z.targetIpv6 });
	const ns2 = z.secondaryName;
	if (ns2 && ns2.endsWith('.' + z.name)) {
		for (const ip of z.secondaryIps)
			out.push({ type: ip.includes(':') ? 'AAAA' : 'A', name: rel(ns2), value: ip });
	}
	return out;
}

/** Zone file lines of the delegation, with comments for glue. */
export function delegationText(z: DnsZone, withComments = true): string {
	const parent = z.parentZone ?? parentOf(z.name);
	const rows = delegationRecords(z).map((r) => ({
		name: (r.name === '@' ? parent : `${r.name}.${parent}`) + '.',
		type: r.type,
		value: r.value,
		comment:
			withComments && r.type !== 'NS'
				? r.name.startsWith('ns1.')
					? m.dns_glue_this()
					: m.dns_glue_second()
				: ''
	}));
	const w = Math.max(10, ...rows.map((r) => r.name.length)) + 2;
	return rows
		.map((r) => {
			const line = r.name.padEnd(w) + r.type.padEnd(6) + r.value;
			return r.comment ? `${line.padEnd(w + 24)}; ${r.comment}` : line;
		})
		.join('\n');
}

/** Settings of a BIND secondary for the zone. */
export function bindExample(z: DnsZone, secret?: string): string {
	const primary = z.targetIpv4 ?? z.targetIpv6 ?? '203.0.113.10';
	const key = z.tsigKeyName;
	const lines: string[] = [];
	if (z.transferTsig && secret) {
		lines.push(`key "${key}" {`, '  algorithm hmac-sha256;', `  secret "${secret}";`, '};', '');
	}
	lines.push(`zone "${z.name}" {`, '  type secondary;');
	lines.push(
		z.transferTsig ? `  primaries { ${primary} key ${key}; };` : `  primaries { ${primary}; };`
	);
	lines.push('};');
	return lines.join('\n');
}

export async function runCheck(zoneId: string, kind: DnsCheckKind): Promise<DnsZoneCheck> {
	return call(
		api.POST('/dns/zones/{zoneId}/checks', {
			params: { path: { zoneId } },
			body: { kind }
		})
	);
}

export async function loadZone(zoneId: string): Promise<DnsZone> {
	return call(api.GET('/dns/zones/{zoneId}', { params: { path: { zoneId } } }));
}

export async function patchZone(zoneId: string, body: S['DnsZonePatch']): Promise<DnsZone> {
	return call(api.PATCH('/dns/zones/{zoneId}', { params: { path: { zoneId } }, body }));
}

/** Status of a row of a live check across servers. */
export type RowState = 'done' | 'partial' | 'none';
export function rowState(r: DnsCheckRow): RowState {
	if (r.visible === r.total && r.total > 0) return 'done';
	return r.visible > 0 ? 'partial' : 'none';
}

/** Short time of day for "Spätestens um 18:12". */
export function clock(iso: string | undefined): string {
	if (!iso) return '';
	return new Date(iso).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
}

/** Largest TTL of the stale answers in a row (for the hint under the live check). */
export function staleTTL(r: DnsCheckRow): number {
	return Math.max(0, ...r.cells.map((c) => (c.state !== 'ok' ? (c.ttl ?? 0) : 0)));
}

/** Split a message with placeholders into parts so values can be styled (bold, mono). */
export function richParts(
	render: (marks: Record<string, string>) => string,
	keys: string[]
): { text: string; key?: string }[] {
	const marks: Record<string, string> = {};
	for (const k of keys) marks[k] = `\u0001${k}\u0001`;
	const out: { text: string; key?: string }[] = [];
	const parts = render(marks).split('\u0001');
	parts.forEach((p, i) => {
		if (i % 2 === 1) out.push({ text: '', key: p });
		else if (p) out.push({ text: p });
	});
	return out;
}

/** The most specific zone a host name belongs to (Domains overview, M25 + M28). */
export function zoneForHost(host: string, zones: DnsZone[]): DnsZone | undefined {
	const h = host.toLowerCase().replace(/\.$/, '');
	let best: DnsZone | undefined;
	for (const z of zones) {
		if ((h === z.name || h.endsWith('.' + z.name)) && (!best || z.name.length > best.name.length)) {
			best = z;
		}
	}
	return best;
}
