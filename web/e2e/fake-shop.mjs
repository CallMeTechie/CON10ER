// A stand-in for the shop's assistant endpoint of remote support (0.8.0), for
// the browser test of the vendor's assistant: it takes the installation's
// model rounds with the assist token and forwards them to the scripted
// provider (e2e/fake-provider.mjs) like the shop forwards them to the vendor's
// provider. It does not check the signature (the installation did that); it
// checks that the bearer is an assist token that has not expired.
//
//   POST /api/remote-assist/v1/messages   one model round
//   POST /api/remote-assist/v1/end        the support person's view ended
//   GET  /_stats                          calls, ends and installations seen
//   POST /_off, /_on                      no provider configured (404) / again
//
// Usage: node e2e/fake-shop.mjs <port> <provider URL>
import http from 'node:http';

const port = Number(process.argv[2] ?? 18442);
const provider = (process.argv[3] ?? 'http://127.0.0.1:18432').replace(/\/$/, '');
const stats = { calls: 0, ended: 0, installations: [], tokens: [] };
let off = false;

function claims(auth) {
	const tok = /^Bearer (.+)$/.exec(auth ?? '')?.[1] ?? '';
	const part = tok.split('.')[1];
	if (!part) return undefined;
	try {
		const c = JSON.parse(Buffer.from(part, 'base64url').toString('utf8'));
		return c.scope === 'assist' && c.exp * 1000 > Date.now() ? { ...c, tok } : undefined;
	} catch {
		return undefined;
	}
}

function json(res, status, body) {
	res.writeHead(status, { 'content-type': 'application/json' });
	res.end(JSON.stringify(body));
}

http
	.createServer((req, res) => {
		let raw = '';
		req.on('data', (c) => (raw += c));
		req.on('end', async () => {
			if (req.url === '/_stats') return json(res, 200, stats);
			if (req.url === '/_off' || req.url === '/_on') {
				off = req.url === '/_off';
				return json(res, 200, { off });
			}
			if (off) return json(res, 404, { error: 'assist_off', message: 'not configured' });
			const c = claims(req.headers.authorization);
			if (!c) return json(res, 401, { error: 'token', message: 'invalid assist token' });
			const inst = String(req.headers['x-c10-installation'] ?? '');
			if (!stats.installations.includes(inst)) stats.installations.push(inst);
			if (!stats.tokens.includes(c.jti)) stats.tokens.push(c.jti);
			if (req.url === '/api/remote-assist/v1/end') {
				stats.ended++;
				res.writeHead(204).end();
				return;
			}
			if (req.url !== '/api/remote-assist/v1/messages' || req.method !== 'POST') {
				return json(res, 404, { error: 'not_found', message: 'not found' });
			}
			stats.calls++;
			const body = JSON.parse(raw);
			const up = await fetch(`${provider}/v1/messages`, {
				method: 'POST',
				headers: { 'content-type': 'application/json', 'x-api-key': 'sk-vendor-fake' },
				body: JSON.stringify({
					model: 'assist-standard',
					max_tokens: 4096,
					system: body.system,
					messages: body.messages,
					tools: body.tools
				})
			});
			if (!up.ok) return json(res, 502, { error: 'provider', message: `HTTP ${up.status}` });
			const r = await up.json();
			json(res, 200, {
				content: r.content,
				stop_reason: r.stop_reason,
				usage: r.usage ?? { input_tokens: 0, output_tokens: 0 }
			});
		});
	})
	.listen(port, '127.0.0.1', () => console.log(`fake shop on ${port}`));
