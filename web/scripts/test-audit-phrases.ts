// Tests for src/lib/auditoutcome.ts (run with node; types are stripped):
// refused or failed audit entries get their own wording, and every phrase
// the module can pick exists in de.json and en.json.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
	ACTIVITY_PARTS,
	activityKey,
	activityParts,
	objectKey,
	outcomeKind,
	reasonId,
	TENANT_VERBS,
	tenantVerb
} from '../src/lib/auditoutcome.ts';

const load = (l: string) =>
	JSON.parse(readFileSync(new URL(`../messages/${l}.json`, import.meta.url), 'utf8'));
const de = load('de');
const en = load('en');

assert.equal(outcomeKind('success'), 'ok');
assert.equal(outcomeKind(undefined), 'ok');
assert.equal(outcomeKind('denied'), 'denied');
for (const o of ['failure', 'failed', 'error']) assert.equal(outcomeKind(o), 'failed');

assert.equal(reasonId('tenant_limit'), 'limit');
assert.equal(reasonId('license_required'), 'license');
assert.equal(reasonId('quota'), 'quota');
assert.equal(reasonId('something_else'), undefined);
assert.equal(reasonId(undefined), undefined);

assert.equal(tenantVerb('tenant.create'), 'created');
assert.equal(tenantVerb('user.create'), 'user_created');
assert.equal(tenantVerb('stack.deploy'), 'deployed');
assert.equal(tenantVerb('route.delete'), 'deleted');
assert.equal(tenantVerb('auth.login'), 'did');

assert.equal(activityKey('stack.deploy'), 'dash_act_stack_deploy');
assert.equal(activityKey('container.start'), 'dash_act_start');
assert.equal(activityKey('kubernetes.pod.exec'), 'k8s_act_exec');
assert.equal(activityKey('tenant.create'), undefined);
assert.equal(activityKey('toString'), undefined);

const missing: string[] = [];
const need = (k: string) => {
	for (const [l, msgs] of [
		['de', de],
		['en', en]
	] as const)
		if (!(k in msgs)) missing.push(`${l}: ${k}`);
};
for (const v of TENANT_VERBS) {
	need('ten_audit_' + v);
	need('rel040_inf_' + v);
}
for (const r of ['limit', 'license', 'quota', 'daily_limit', 'internal_target', 'ingress'])
	need('rel040_reason_' + r);
// Every action phrase of the dashboard has an attempt phrase.
const src = readFileSync(new URL('../src/lib/auditoutcome.ts', import.meta.url), 'utf8');
for (const [, k] of src.matchAll(/'((?:dash|k8s)_act_\w+)'/g)) {
	need(k);
	need('rel040_try_' + k);
}
// Every action the server writes to the audit log (src/lib/auditactions.json,
// kept current by the Go test TestAuditActions) has a dashboard phrase.
const actions: string[] = JSON.parse(
	readFileSync(new URL('../src/lib/auditactions.json', import.meta.url), 'utf8')
);
const unphrased = actions.filter((a) => !activityKey(a) && !activityParts(a));
assert.deepEqual(unphrased, [], 'audit actions without a phrase in src/lib/auditoutcome.ts');
for (const a of Object.keys(ACTIVITY_PARTS))
	assert.ok(actions.includes(a), `phrase for unknown audit action ${a}`);
for (const [object, verb] of Object.values(ACTIVITY_PARTS)) {
	need(objectKey(object));
	need('v041_verb_' + verb);
	need('v041_try_' + verb);
}
assert.equal(activityParts('tls.update')?.object, 'tls');
assert.match(de.v041_verb_changed, /\{obj\}/);
assert.deepEqual(missing, [], 'missing messages');
// The German attempt says "wollte", never the past participle of done work.
assert.match(de.rel040_try_dash_act_stack_deploy, /^wollte /);
assert.match(en.rel040_try_dash_act_stack_deploy, /^tried to /);
console.log('audit phrases ok');
