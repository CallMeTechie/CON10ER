// Tests for src/lib/stackvars.ts (run with node; types are stripped).
import assert from 'node:assert/strict';
import {
	envUpsert,
	envValue,
	missingVariables,
	placeOf,
	type StackVariable
} from '../src/lib/stackvars.ts';

assert.equal(envValue('abc-123'), 'abc-123');
assert.equal(envValue('with space'), "'with space'");
assert.equal(envValue("it's #1"), '"it\'s #1"');
assert.equal(envValue('a$b'), "'a$b'");

assert.equal(envUpsert('', 'A', '1'), 'A=1\n');
assert.equal(envUpsert('X=1', 'A', '2'), 'X=1\nA=2\n');
assert.equal(envUpsert('X=1\n', 'A', '2'), 'X=1\nA=2\n');
// An existing (empty) line is replaced, nothing is appended.
assert.equal(envUpsert('A=\nB=2\n', 'A', 'x'), 'A=x\nB=2\n');
assert.equal(envUpsert('AB=1\n', 'A', 'x'), 'AB=1\nA=x\n');

const v = (name: string, status: StackVariable['status'], suggest: StackVariable['suggest']) =>
	({ name, status, suggest, required: true, hasDefault: false, line: 1 }) as StackVariable;
const vars = [
	v('DB_PASSWORD', 'missing', 'secret'),
	v('TAG', 'default', 'env'),
	v('URL', 'missing', 'env')
];
assert.deepEqual(
	missingVariables(vars).map((x) => x.name),
	['DB_PASSWORD', 'URL']
);
assert.equal(placeOf(vars[0]!, {}), 'secret');
assert.equal(placeOf(vars[0]!, { DB_PASSWORD: 'env' }), 'env');
console.log('stack variables ok');
