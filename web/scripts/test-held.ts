// Tests for src/lib/held.ts (run with node; types are stripped).
import assert from 'node:assert/strict';
import { heldBy } from '../src/lib/held.ts';

const held = heldBy([{ name: 'tresor', hold: 'cancelled' }, { name: 'laden' }]);
assert.equal(held({ stack: 'tresor', state: 'exited' }), true, 'stopped by CON10ER');
assert.equal(held({ stack: 'tresor', state: 'running' }), false, 'runs');
assert.equal(held({ stack: 'laden', state: 'exited' }), false, 'a crash of another stack');
assert.equal(held({ state: 'exited' }), false, 'no stack');
assert.equal(heldBy(undefined)({ stack: 'tresor', state: 'exited' }), false, 'stacks unknown');
console.log('held: ok');
