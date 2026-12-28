// Tests for src/lib/assistantaccess.ts (run with node; types are stripped).
import assert from 'node:assert/strict';
import { planAccess, stepStackId } from '../src/lib/assistantaccess.ts';

const step = (tool: string, args: object, result?: unknown, status = 'succeeded') =>
	({ tool, status, arguments: args, result }) as Parameters<typeof planAccess>[0][number];

// A new app under a domain: one stack although two steps name it.
assert.deepEqual(
	planAccess([
		step(
			'app_publish_dns',
			{},
			{ set: ['a.example.net A 203.0.113.10', 'a.example.net AAAA 2001:db8::10'] }
		),
		step('app_install', { appId: 'grafana' }, { stackId: 's1', id: 's1' }),
		step('app_publish_verify', { stackId: '$ref:x' }, { stackId: 's1' })
	]),
	{
		stacks: ['s1'],
		dns: [
			{ name: 'a.example.net', type: 'A', value: '203.0.113.10' },
			{ name: 'a.example.net', type: 'AAAA', value: '2001:db8::10' }
		]
	}
);
// An own stack: the id comes from the result when the plan created the stack itself.
assert.deepEqual(
	planAccess([
		step('stack_deploy', { stackId: '$ref:x' }, { id: 'op', stackId: 's2' }),
		step(
			'domains_dns',
			{ stackId: 's2' },
			{
				records: [{ name: 'b.example.net', type: 'A', value: '203.0.113.10', status: 'ok' }]
			}
		)
	]),
	{ stacks: ['s2'], dns: [{ name: 'b.example.net', type: 'A', value: '203.0.113.10' }] }
);
// Failed steps, other tools and results of another shape give nothing.
assert.deepEqual(
	planAccess([
		step('stack_deploy', { stackId: 's3' }, undefined, 'failed'),
		step('stack_update_draft', { stackId: 's3' }),
		step('stack_deploy', { stackId: '$ref:x' }),
		step('app_publish_dns', {}, { set: null }),
		step('domains_dns', {}, { records: [null, { name: 'x' }] })
	]),
	{ stacks: [], dns: [] }
);
assert.equal(stepStackId(step('domains_routes', { stackId: 's4' })), 's4');
console.log('assistant access: ok');
