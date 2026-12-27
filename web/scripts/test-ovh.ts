// Tests for src/lib/ovh.ts (run with node; types are stripped): the link to the token page asks
// for the rights the server checks, for one zone only.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
	OVH_ACTIONS,
	ovhAccount,
	ovhRegionOf,
	ovhRights,
	ovhToken,
	ovhTokenUrl
} from '../src/lib/ovh.ts';

assert.equal(
	ovhTokenUrl('eu', ' Example.com. '),
	'https://auth.eu.ovhcloud.com/api/createToken?GET=/domain/zone/example.com/record' +
		'&GET=/domain/zone/example.com/record/*&POST=/domain/zone/example.com/record' +
		'&DELETE=/domain/zone/example.com/record/*&POST=/domain/zone/example.com/refresh'
);
assert.match(ovhTokenUrl('us', 'example.com'), /^https:\/\/auth\.us\.ovhcloud\.com\//);
for (const bad of ['', 'example', '*', 'a.de&GET=/me', 'a.de/x', '*.example.com', '../me.de'])
	assert.equal(ovhTokenUrl('eu', bad), '', bad);
assert.equal(ovhToken('ca', ' k ', 's', 'c'), 'ca:k:s:c');
assert.equal(ovhToken('eu', 'k', '', 'c'), '');

assert.equal(ovhAccount('eu', ' EU.0123 ', 's '), 'eu:EU.0123:s');
assert.equal(ovhAccount('eu', 'EU.0123', ' '), '');
assert.equal(ovhRegionOf(' CA.0123456789abcdef'), 'ca');
assert.equal(ovhRegionOf('eu'), undefined);
assert.equal(ovhRegionOf('XX.0123'), undefined);

// The same rights as in the server.
const go = readFileSync(
	new URL('../../internal/dnsprovider/ovh.go', import.meta.url),
	'utf8'
).split('func ovhRights')[1];
const server = [...go.split('\n}\n')[0].matchAll(/http\.Method(\w+), p \+ "([^"]+)"/g)].map(
	(x) => ({
		method: x[1].toUpperCase(),
		path: '/domain/zone/example.com' + x[2]
	})
);
assert.deepEqual(ovhRights('example.com'), server);
const account = readFileSync(
	new URL('../../internal/dnsprovider/ovh_account.go', import.meta.url),
	'utf8'
);
assert.deepEqual(
	OVH_ACTIONS,
	[...account.matchAll(/ovhAction\w+\s*= "([^"]+)"/g)].map((x) => x[1])
);
console.log('ovh: ok');
