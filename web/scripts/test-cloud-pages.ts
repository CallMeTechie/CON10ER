// Pages a customer of CON10ER Cloud never lands on, whatever address they type.
import assert from 'node:assert/strict';
import { cloudDetour, cloudDetourNeedsHosts } from '../src/lib/cloudpages.ts';

for (const [path, to] of [
	['/domains/gatecontrol', '/'],
	['/domains/gatecontrol/gateway', '/'],
	['/swarm/nodes', '/'],
	['/kubernetes/pods', '/'],
	['/kubernetes/pods/e/ns/p', '/'],
	['/scans', '/'],
	['/scans/1', '/'],
	['/help/status', '/help'],
	['/help', undefined],
	['/domains', undefined],
	['/swarming', undefined],
	['/stacks', undefined]
] as const) {
	assert.equal(cloudDetour(path), to, path);
	if (to === '/') assert.ok(cloudDetourNeedsHosts(path), path);
}
// Own hosts bring back what they need, and only that.
const docker = [{ runtime: 'docker' as const }];
assert.equal(cloudDetour('/domains/gatecontrol', docker), undefined);
assert.equal(cloudDetour('/scans', docker), undefined);
assert.equal(cloudDetour('/swarm/nodes', docker), '/');
assert.equal(cloudDetour('/swarm/nodes', [{ runtime: 'swarm' }]), undefined);
assert.equal(cloudDetour('/kubernetes/pods', [{ runtime: 'swarm' }]), '/');
assert.equal(cloudDetour('/kubernetes/pods', [{ runtime: 'kubernetes' }]), undefined);
assert.equal(cloudDetour('/help/status', docker), '/help');
console.log('cloud-pages: ok');
