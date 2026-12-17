// With CON10ER Edge or no entrance, the domain views must not name
// GateControl (0.4.1): every text of GateControl they show goes through
// itext() with an alternative in src/lib/ingresstexts.ts, or is listed as
// shown only while GateControl is the entrance.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { GATECONTROL_ONLY, INGRESS_TEXTS, ingressKey } from '../src/lib/ingresstexts.ts';

const load = (l: string) =>
	JSON.parse(readFileSync(new URL(`../messages/${l}.json`, import.meta.url), 'utf8'));
const msgs: Record<string, Record<string, string>> = { de: load('de'), en: load('en') };
const GC = /GateControl|gateway/i;
const args = (t: string) => [...t.matchAll(/\{(\w+)\}/g)].map((x) => x[1]).sort();

const files = [
	'src/lib/proxy.ts',
	'src/lib/stack-domains.ts',
	'src/lib/components/domains/RouteDialog.svelte',
	'src/lib/components/domains/DomainWizard.svelte',
	'src/lib/components/domains/StackDomainsPanel.svelte',
	'src/routes/(app)/domains/+page.svelte',
	'src/lib/components/dns/DnsWizard.svelte',
	'src/lib/components/dns/DnsZoneCard.svelte'
];
const problems: string[] = [];
for (const f of files) {
	const src = readFileSync(new URL('../' + f, import.meta.url), 'utf8');
	for (const [, k] of src.matchAll(/\bm\.([a-z0-9_]+)\(/g)) {
		if (
			GC.test(msgs.de[k!] ?? '') &&
			!GATECONTROL_ONLY.includes(k!) &&
			!Object.hasOwn(INGRESS_TEXTS, k!)
		)
			problems.push(`${f}: m.${k} names GateControl; use itext('${k}') with an Edge text`);
		if (Object.hasOwn(INGRESS_TEXTS, k!)) problems.push(`${f}: m.${k} bypasses itext()`);
	}
	for (const [, k] of src.matchAll(/\bitext\('([a-z0-9_]+)'/g))
		if (!Object.hasOwn(INGRESS_TEXTS, k!)) problems.push(`${f}: itext('${k}') has no alternative`);
}
for (const [key, alt] of Object.entries(INGRESS_TEXTS)) {
	for (const mode of ['edge', 'none']) {
		const k = ingressKey(key, mode);
		for (const l of ['de', 'en']) {
			const t = msgs[l]![k];
			if (t === undefined) problems.push(`${l}: ${k} missing`);
			else {
				if (GC.test(t)) problems.push(`${l}: ${k} names GateControl`);
				const extra = args(t).filter((a) => !args(msgs[l]![key] ?? '').includes(a));
				if (extra.length) problems.push(`${l}: ${k} uses ${extra} that ${key} lacks`);
			}
		}
	}
	assert.equal(ingressKey(key, 'gatecontrol'), key);
	assert.ok(alt.edge.startsWith('v041_'));
}
assert.deepEqual(problems, []);
assert.equal(ingressKey('gc_rd_tls_auto', 'edge'), 'v041_ie_gc_rd_tls_auto');
assert.match(msgs.de!.v041_ie_dom_wz_cert_single!, /CON10ER Edge/);
console.log('ingress texts ok');
