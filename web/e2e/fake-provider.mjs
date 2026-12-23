// A scripted stand-in for the language model of the assistant (Messages API),
// for the browser tests of the assistant dock (0.8.0). It answers by the last
// message of the person and walks through tool calls like a model would:
//
//   "Speicherlimit … auf N GB"  get_stack → propose_plan (compose memory → N G, deploy)
//   "Mailversand"    vault_read → propose_plan (stack_secret_set from the Tresor)
//   "Tresor löschen" vault_entry_delete (refused by CON10ER)
//   "Räum auf"       propose_plan (stack_delete with volumes)
//   "Starte worker"  container_start (runs at once at the level "Selbständig")
//   "Stoppe web"     container_stop (always a plan with an approval)
//   the message CON10ER writes when a plan ended: list_environments → a short report
//
// Usage: node e2e/fake-provider.mjs <port>
import http from 'node:http';

const port = Number(process.argv[2] ?? 18432);

const text = (t) => ({ stop_reason: 'end_turn', content: [{ type: 'text', text: t }] });
let n = 0;
const call = (name, input, say) => ({
	stop_reason: 'tool_use',
	content: [
		...(say ? [{ type: 'text', text: say }] : []),
		{ type: 'tool_use', id: `tu_${Date.now()}_${n++}`, name, input }
	]
});

/** The id of the stack the page shows (from the context in the system prompt). */
function stackId(system) {
	const m = /stack: [^\n]*\(id ([^,)\s]+)/.exec(system);
	return m ? m[1] : '';
}

function textOf(content) {
	if (typeof content === 'string') return content;
	return content
		.filter((b) => b.type === 'text')
		.map((b) => b.text)
		.join('\n');
}

function respond(body) {
	const sys = typeof body.system === 'string' ? body.system : JSON.stringify(body.system ?? '');
	const msgs = body.messages ?? [];
	const last = msgs.at(-1);
	const results = Array.isArray(last?.content)
		? last.content.filter((b) => b.type === 'tool_result')
		: [];
	if (results.length) {
		const prev = msgs.at(-2);
		const use = (prev?.content ?? []).find((b) => b.type === 'tool_use');
		const out =
			typeof results[0].content === 'string' ? results[0].content : textOf(results[0].content);
		switch (use?.name) {
			case 'get_stack': {
				const d = JSON.parse(out);
				const gb = /auf (\d+) GB/.exec(textOf(msgs.at(-3)?.content ?? ''))?.[1] ?? '2';
				const compose = d.draft.compose.replace(/memory: \d+G/, `memory: ${gb}G`);
				return call(
					'propose_plan',
					{
						title: `Speicherlimit ${d.name} auf ${gb} GB`,
						steps: [
							{ tool: 'stack_update_draft', arguments: { stackId: d.id, compose } },
							{ tool: 'stack_deploy', arguments: { stackId: d.id } }
						]
					},
					`**app** ist knapp bemessen – ich erhöhe das Limit auf ${gb} GB.`
				);
			}
			case 'vault_read': {
				const e = JSON.parse(out);
				const id = stackId(sys);
				return call(
					'propose_plan',
					{
						title: 'Mailversand einrichten',
						steps: [
							{
								tool: 'stack_secret_set',
								arguments: { stackId: id, name: 'SMTP_PASSWORD', vaultEntryId: e.id }
							}
						]
					},
					'Das Passwort liegt schon im Tresor – ich übernehme es.'
				);
			}
			case 'vault_entry_delete': {
				// The reason CON10ER gives (also in remote support), in the model's words.
				let why = out;
				try {
					const e = JSON.parse(out);
					why = e.message ?? e.error?.message ?? out;
				} catch {
					// plain text
				}
				return text(results[0].is_error ? `Das darf ich nicht: ${why}` : 'Erledigt.');
			}
			case 'list_environments':
				return text('Geprüft: Es ist alles, wie es sein soll.');
			case 'container_start':
				return text(
					/"autonomous":\s*true/.test(out)
						? '**worker** läuft wieder.'
						: 'Der Plan liegt bereit – du entscheidest.'
				);
			default:
				return text(
					results[0].is_error ? `Fehler: ${out}` : 'Der Plan liegt bereit – du entscheidest.'
				);
		}
	}
	const said = textOf(last?.content ?? '');
	const id = stackId(sys);
	if (said.startsWith('[Meldung von CON10ER')) return call('list_environments', {});
	const env = /Umgebung (\S+)/.exec(said)?.[1] ?? '';
	if (/Starte worker/i.test(said))
		return call('container_start', { environmentId: env, containerId: 'worker' });
	if (/Stoppe web/i.test(said))
		return call('container_stop', { environmentId: env, containerId: 'web' });
	if (/Speicherlimit/i.test(said)) return call('get_stack', { stackId: id });
	if (/Mailversand/i.test(said)) return call('vault_read', { entry: 'smtp/kanzlei-weber' });
	if (/Tresor.*löschen/i.test(said))
		return call('vault_entry_delete', { entryId: 'smtp/kanzlei-weber' });
	if (/Räum auf/i.test(said))
		return call(
			'propose_plan',
			{
				title: 'Teststack mit Daten löschen',
				steps: [{ tool: 'stack_delete', arguments: { stackId: id, volumes: true } }]
			},
			'Löschen mit Daten lässt sich nicht rückgängig machen – deshalb bestätigst du das selbst, mit dem Namen.'
		);
	if (/Tabelle/i.test(said))
		return text(
			[
				'### Einträge im Tresor',
				'',
				'| Typ | Name | Wert |',
				'|---|:---|---:|',
				'| Registry | ghcr.io | `gesetzt` |',
				'| Geheimnis | smtp/kanzlei-weber | **gesetzt** |',
				'| Git | git.example.com/infra/sehr-langer-repository-name-zum-testen | – |',
				'',
				'- [x] Ablaufdatum geprüft',
				'- [ ] Erinnerung einrichten',
				'',
				'```yaml',
				'services:',
				'  app:',
				'    image: ghcr.io/example/app:1.2.3',
				'```',
				'',
				'<b>kein HTML</b> bleibt Text.'
			].join('\n')
		);
	return text('Ich sehe die Seite. Was soll ich tun?');
}

http
	.createServer((req, res) => {
		// The model list for the dropdown of the connection forms (0.8.1).
		if (req.method === 'GET' && req.url?.startsWith('/v1/models')) {
			res.writeHead(200, { 'content-type': 'application/json' });
			res.end(
				JSON.stringify({
					data: [
						{ id: 'assist-standard', display_name: 'Standard' },
						{ id: 'assist-fast', display_name: 'Schnell' }
					],
					has_more: false
				})
			);
			return;
		}
		if (req.method !== 'POST' || !req.url?.startsWith('/v1/messages')) {
			res.writeHead(404).end();
			return;
		}
		let raw = '';
		req.on('data', (c) => (raw += c));
		req.on('end', () => {
			const body = JSON.parse(raw);
			const r = respond(body);
			res.writeHead(200, { 'content-type': 'application/json' });
			res.end(
				JSON.stringify({ id: `m${n++}`, type: 'message', role: 'assistant', model: 'fake', ...r })
			);
		});
	})
	.listen(port, '127.0.0.1', () => console.log(`fake provider on ${port}`));
