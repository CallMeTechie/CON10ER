// Browser test of the assistant dock (0.8.0) against a running server and the
// scripted model provider (e2e/fake-provider.mjs). Needs Playwright with Chromium:
//
//   node e2e/fake-provider.mjs 18432 &
//   E2E_URL=http://127.0.0.1:18431 E2E_SETUP_TOKEN=<token from the log> \
//   E2E_PROVIDER=http://127.0.0.1:18432 E2E_SHOTS=/tmp/shots \
//   NODE_PATH=$(npm root -g) node e2e/assistant-dock.cjs
//
// The server needs CON10ER_ASSISTANT_ALLOW_PRIVATE=true (provider on localhost)
// and a local Docker with docker-compose (the test deploys a small stack).
//
// The vendor's assistant in remote support (0.8.0) runs when E2E_RELAY is set:
// a relay (con10er-relay, CON10ER_RELAY_DOMAIN=localhost, scheme http, its
// port as CON10ER_RELAY_PUBLIC_PORT), the shop's assistant endpoint
// (node e2e/fake-shop.mjs 18442 http://127.0.0.1:18432) and the server with
// CON10ER_SUPPORT_RELAY_URL=$E2E_RELAY, CON10ER_SUPPORT_VENDOR_KEYS=<public
// key> and CON10ER_VENDOR_SUPPORT_URL=$E2E_SHOP. The tokens are signed with
// `con10er-relay sign` (E2E_RELAY_BIN, E2E_SIGNING_KEY):
//
//   E2E_RELAY=http://localhost:18440 E2E_SHOP=http://127.0.0.1:18442 \
//   E2E_RELAY_BIN=bin/con10er-relay E2E_SIGNING_KEY=ed25519-private:… …
//
// E2E_PART picks the parts (default "dock,history"). "history" and "autonomy"
// need no Docker daemon; "autonomy" starts a container of the stand-in
// (node e2e/fake-docker.mjs /tmp/d.sock, server with
// CON10ER_DOCKER_HOST=unix:///tmp/d.sock):
//
//   E2E_PART=history,autonomy … node e2e/assistant-dock.cjs
const { chromium } = require('playwright');
const { execFileSync } = require('node:child_process');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const URL = process.env.E2E_URL ?? 'http://127.0.0.1:18431';
const RELAY = process.env.E2E_RELAY ?? '';
const SHOP = process.env.E2E_SHOP ?? 'http://127.0.0.1:18442';
const PROVIDER = process.env.E2E_PROVIDER ?? 'http://127.0.0.1:18432';
const SHOTS = process.env.E2E_SHOTS ?? '';
const PARTS = (process.env.E2E_PART ?? 'dock,history').split(',');
const USER = 'tom';
const PASS = 'e2e-Passwort-1234!';
const STACK = `e2edock${Date.now().toString(36)}`;
const COMPOSE = `services:
  app:
    image: busybox:1.37
    command: ["sleep", "3600"]
    deploy:
      resources:
        limits:
          memory: 1G
`;

async function api(ctx, method, p, body) {
	const res = await ctx.request.fetch(`${URL}/api/v1${p}`, {
		method,
		data: body,
		headers: { 'content-type': 'application/json' }
	});
	const txt = await res.text();
	if (!res.ok()) throw new Error(`${method} ${p}: ${res.status()} ${txt}`);
	return txt ? JSON.parse(txt) : undefined;
}

async function shot(page, name) {
	if (!SHOTS) return;
	fs.mkdirSync(SHOTS, { recursive: true });
	await page.waitForTimeout(400);
	await page.screenshot({ path: path.join(SHOTS, `${name}.png`) });
}

/** The whole app fits the window: the document is not taller than the viewport because of the dock. */
async function fitsWindow(page) {
	const { doc, vh, dockBottom } = await page.evaluate(() => {
		const d = document.querySelector('[data-testid="assistant-dock"]');
		return {
			doc: document.documentElement.scrollHeight,
			vh: window.innerHeight,
			dockBottom: d ? Math.round(d.getBoundingClientRect().bottom) : 0
		};
	});
	assert.equal(dockBottom, vh, 'dock ends at the bottom of the window');
	return doc;
}

async function send(page, text) {
	await page.getByTestId('dock-input').fill(text);
	await page.getByTestId('dock-send').click();
	await page.getByTestId('dock-input').waitFor({ state: 'visible' });
	await page.waitForFunction(
		() => !document.querySelector('[data-testid="dock-input"]')?.hasAttribute('disabled'),
		null,
		{
			timeout: 30_000
		}
	);
}

/** Signs a token like the shop does (con10er-relay sign). */
function signToken(scope, code, ttl) {
	const relayHost = new globalThis.URL(RELAY).hostname;
	return execFileSync(
		process.env.E2E_RELAY_BIN ?? 'con10er-relay',
		[
			'sign',
			'-scope',
			scope,
			'-aud',
			relayHost,
			'-email',
			'marc@con10er.com',
			'-name',
			'Marc Backes',
			'-code',
			code,
			'-customer',
			'Kanzlei Weber',
			'-ttl',
			ttl
		],
		{ env: { ...process.env, CON10ER_RELAY_SIGNING_KEY: process.env.E2E_SIGNING_KEY ?? '' } }
	)
		.toString()
		.trim();
}

/** Grants remote support for the operator's own tenant and returns the grant with its code. */
async function grantRemote(ctx, mode) {
	const state = await api(ctx, 'GET', '/remote-support');
	for (const g of state.active) await api(ctx, 'DELETE', `/remote-support/grants/${g.id}`);
	const tenant = state.tenants[0].id;
	let g = await api(ctx, 'POST', '/remote-support/grants', {
		minutes: 60,
		mode,
		tenantIds: [tenant]
	});
	for (let i = 0; i < 50 && !g.code; i++) {
		await new Promise((r) => setTimeout(r, 200));
		g = (await api(ctx, 'GET', '/remote-support')).active.find((x) => x.id === g.id) ?? g;
	}
	assert.ok(g.code, 'support code');
	return g;
}

/** The support person's browser: the shop's form posts both tokens to the relay. */
async function vendorBrowser(browser, g, withAssist = true) {
	const vctx = await browser.newContext({
		viewport: { width: 1440, height: 900 },
		locale: 'de-DE'
	});
	const vp = await vctx.newPage();
	const fields = [['token', signToken('connect', g.code, '2m')]];
	if (withAssist) fields.push(['assist', signToken('assist', g.code, '55m')]);
	await vp.setContent(
		`<form id="f" method="post" action="${RELAY}/v1/vendor/connect">${fields
			.map(([n, v]) => `<input type="hidden" name="${n}" value="${v}">`)
			.join('')}</form>`
	);
	await Promise.all([
		vp.waitForURL((u) => u.hostname !== 'localhost' && u.hostname.endsWith('.localhost'), {
			timeout: 30_000
		}),
		vp.evaluate(() => document.getElementById('f').submit())
	]);
	await vp.waitForLoadState('networkidle');
	return { vctx, vp, origin: new globalThis.URL(vp.url()).origin };
}

async function vendorScenario(browser, ctx, page, st) {
	const since = new Date().toISOString();
	await fetch(`${SHOP}/_on`, { method: 'POST' });

	// A. "Ändern erlauben": the vendor's own assistant, acting as the support person.
	let g = await grantRemote(ctx, 'write');
	let { vctx, vp, origin } = await vendorBrowser(browser, g);
	await vp.goto(`${origin}/stacks/${st.id}`);
	await vp.getByTestId('vendor-assistant-card').first().waitFor();
	await vp.getByTestId('topbar-assistant').click();
	await vp.getByTestId('assistant-dock').waitFor();
	const band = await vp.getByTestId('dock-vendor-band').innerText();
	assert.match(band, /Hersteller-Assistent/);
	assert.match(band, /Marc Backes \(CON10ER-Support\)/);
	assert.match(band, /gleiche Rechte wie der Fernsupport/);
	await send(vp, 'Erhöhe das Speicherlimit auf 3 GB');
	const card = vp.getByTestId('chat-plan-card').last();
	await card.waitFor();
	assert.match(await card.innerText(), /Du gibst frei – als Fernsupport/);
	assert.match(await card.getByTestId('compose-diff').innerText(), /memory: 3G/);
	await shot(vp, 'vendor-assistant-1440');
	await vp.getByTestId('plan-run').last().click();
	for (let i = 0; i < 180; i++) {
		const s = await api(ctx, 'GET', `/stacks/${st.id}`);
		if (/memory: 3G/.test(s.draft?.compose ?? '') && !s.busy && s.activeRevision >= 3) break;
		await new Promise((r) => setTimeout(r, 500));
	}
	const after = await api(ctx, 'GET', `/stacks/${st.id}`);
	assert.match(after.draft?.compose ?? '', /memory: 3G/, 'the vendor plan changed the stack');

	// The customer sees the change like any remote-support change; nothing of the assistant.
	const events = (await api(ctx, 'GET', '/audit?limit=300')).items;
	const recent = events.filter((e) => e.at >= since);
	assert.ok(
		recent.some(
			(e) => e.actorName === 'Hersteller-Support (Marc Backes)' && e.action.startsWith('stack.')
		),
		'stack change by the support person in the audit log'
	);
	assert.ok(
		!recent.some(
			(e) =>
				(e.action.startsWith('assistant.') || e.action.startsWith('approval.')) &&
				(e.actorName ?? '').includes('Hersteller')
		),
		'no assistant or approval entries of the vendor'
	);
	const approvals = await api(ctx, 'GET', '/approvals?limit=50');
	assert.ok(
		!approvals.some((a) => (a.requestedBy ?? '').includes('Hersteller')),
		'the customer does not see the vendor plan'
	);
	if (await page.getByTestId('dock-close').isVisible())
		await page.getByTestId('dock-close').click();
	await page.goto(`${URL}/help/remote`);
	await page.getByText('Was der Support gerade tut').first().waitFor();
	await page.waitForTimeout(800);
	const live = await page.locator('main').innerText();
	assert.doesNotMatch(live, /Assistent|assistant\.|approval\./, 'no assistant in the live log');
	await shot(page, 'customer-activity-1440');
	const shop = await (await fetch(`${SHOP}/_stats`)).json();
	assert.ok(shop.calls >= 2 && shop.installations.length === 1, 'model rounds went to the shop');

	// The Tresor in remote support (owner's rule): read and store, never delete.
	const smtp = (await api(ctx, 'GET', '/vault')).entries.find(
		(e) => e.name === 'smtp/kanzlei-weber'
	);
	await vp.goto(`${origin}/stacks/${st.id}?tab=secrets`);
	await send(vp, 'Richte den Mailversand ein');
	const vbox = vp.getByTestId('secret-box').last();
	await vbox.waitFor();
	assert.match(await vbox.innerText(), /smtp\/kanzlei-weber/);
	assert.doesNotMatch(await vp.locator('body').innerText(), /smtp-e2e-geheim/, 'no clear text');
	await vp.getByTestId('plan-run').last().click();
	let linked = false;
	for (let i = 0; i < 60 && !linked; i++) {
		const secrets = await api(ctx, 'GET', `/stacks/${st.id}/secrets`);
		linked = secrets.some((x) => x.name === 'SMTP_PASSWORD' && x.vaultEntryId === smtp.id);
		if (!linked) await new Promise((r) => setTimeout(r, 500));
	}
	assert.ok(linked, 'the vendor assistant linked the stack secret to the Tresor entry');
	await send(vp, 'Bitte den Tresor-Eintrag smtp löschen');
	await vp
		.getByText('im Fernsupport lassen sich Tresor-Werte lesen und speichern')
		.last()
		.waitFor();
	if (await vp.getByTestId('dock-close').isVisible()) await vp.getByTestId('dock-close').click();
	await vp.goto(`${origin}/settings/tenant/tresor/${smtp.id}`);
	await vp.getByRole('heading', { name: 'smtp/kanzlei-weber' }).first().waitFor();
	await vp.getByRole('button', { name: 'Wert erneuern' }).waitFor();
	const more = vp.getByRole('button', { name: 'Mehr zu smtp/kanzlei-weber' });
	if (await more.count()) {
		await more.click();
		await vp.waitForTimeout(300);
	}
	assert.equal(await vp.getByText('Eintrag löschen').count(), 0, 'no delete in remote support');
	await vp.keyboard.press('Escape');
	await shot(vp, 'vendor-vault-1440');
	const del = await vp.evaluate(async (id) => {
		const r = await fetch(`/api/v1/vault/${id}`, { method: 'DELETE' });
		return { status: r.status, text: await r.text() };
	}, smtp.id);
	assert.equal(del.status, 403, 'the API refuses the delete');
	assert.match(del.text, /remote_vault_delete/);
	const vaultRecent = (await api(ctx, 'GET', '/audit?limit=300')).items.filter(
		(e) => e.at >= since
	);
	assert.ok(
		vaultRecent.some(
			(e) => e.actorName === 'Hersteller-Support (Marc Backes)' && e.action === 'stack.secret.set'
		),
		'the link is a remote-support change in the audit log'
	);
	await vctx.close();

	// B. "Nur ansehen": suggestions nobody can run.
	g = await grantRemote(ctx, 'read');
	({ vctx, vp, origin } = await vendorBrowser(browser, g));
	await vp.goto(`${origin}/stacks/${st.id}`);
	await vp.getByTestId('topbar-assistant').click();
	assert.match(await vp.getByTestId('dock-vendor-band').innerText(), /Nur ansehen/);
	assert.match(await vp.getByTestId('vendor-assistant-card').first().innerText(), /Nur ansehen/);
	await send(vp, 'Erhöhe das Speicherlimit auf 4 GB');
	const sg = vp.getByTestId('dock-suggestion').last();
	await sg.waitFor();
	assert.match(await sg.innerText(), /Vorschlag/);
	assert.match(await sg.innerText(), /Ändern anfragen/);
	assert.equal(await vp.getByTestId('plan-run').count(), 0, 'nothing to run');
	await shot(vp, 'vendor-readonly-1440');
	// "Nur ansehen": the Tresor's names only, nothing to create.
	if (await vp.getByTestId('dock-close').isVisible()) await vp.getByTestId('dock-close').click();
	await vp.goto(`${origin}/settings/tenant/tresor`);
	await vp.getByText('smtp/kanzlei-weber').first().waitFor();
	assert.equal(
		await vp.locator('a[href="/settings/tenant/tresor/neu"]').count(),
		0,
		'no new entry'
	);
	assert.doesNotMatch(await vp.locator('body').innerText(), /smtp-e2e-geheim/, 'no clear text');
	await vctx.close();

	// C. The shop has no provider: only the support person learns it.
	g = await grantRemote(ctx, 'write');
	({ vctx, vp, origin } = await vendorBrowser(browser, g, false));
	await vp.goto(`${origin}/domains`);
	await vp.getByTestId('topbar-assistant').click();
	await vp.getByTestId('dock-vendor-off').waitFor();
	await shot(vp, 'vendor-assist-off-1440');
	await vctx.close();
	for (const a of (await api(ctx, 'GET', '/remote-support')).active)
		await api(ctx, 'DELETE', `/remote-support/grants/${a.id}`);
	const ended = await (await fetch(`${SHOP}/_stats`)).json();
	assert.ok(ended.ended >= 1, 'the shop heard the end of the session');
}

/** Past conversations on /assistant and in the dock: open, go back, reload, delete. */
async function historyScenario(ctx, page) {
	const talk = async (text) => {
		const c = await api(ctx, 'POST', '/assistant/conversations', {});
		await api(ctx, 'POST', `/assistant/conversations/${c.id}/messages`, { text });
		return c.id;
	};
	const A = 'Warum steht der Container worker?';
	const B = 'Welche Zertifikate laufen bald ab?';
	const a = await talk(A);
	const b = await talk(B);
	const log = page.getByTestId('chat-log');
	const showsOnly = async (text, other) => {
		await log.getByText(text, { exact: true }).waitFor({ timeout: 5000 });
		assert.equal(await log.getByText(text, { exact: true }).count(), 1, `"${text}" once`);
		if (other) assert.equal(await log.getByText(other, { exact: true }).count(), 0);
		await page.getByTestId('chat-title').getByText(text).waitFor({ timeout: 5000 });
	};
	const pick = async (text) => {
		await page.getByRole('button', { name: 'Unterhaltungen', exact: true }).click();
		await page.getByRole('menuitem', { name: text }).click();
	};
	const param = () => new globalThis.URL(page.url()).searchParams.get('c');

	// The menu opens a past conversation, back and forward follow, a reload keeps it.
	await page.setViewportSize({ width: 1280, height: 900 });
	await page.goto(`${URL}/assistant`);
	await pick(A);
	await showsOnly(A, B);
	assert.equal(param(), a);
	await pick(B);
	await showsOnly(B, A);
	await page.goBack();
	await showsOnly(A, B);
	await page.goForward();
	await showsOnly(B, A);
	await page.reload();
	await showsOnly(B, A);

	// The visible list next to the chat does the same, with a date.
	const list = page.getByTestId('chat-history');
	await list.getByRole('link', { name: A }).click();
	await showsOnly(A, B);
	assert.equal(await list.locator('[aria-current="page"]').count(), 1);
	assert.ok((await list.locator('time').count()) >= 2, 'entries carry their date');
	await shot(page, 'verlauf-1280');

	// A new conversation is empty and leaves no entry until something is sent.
	const before = (await api(ctx, 'GET', '/assistant/conversations')).length;
	await page.getByRole('button', { name: 'Unterhaltungen', exact: true }).click();
	await page.getByRole('menuitem', { name: 'Neue Unterhaltung' }).click();
	await log.getByText(A, { exact: true }).waitFor({ state: 'detached', timeout: 5000 });
	assert.equal(param(), null);
	assert.equal((await api(ctx, 'GET', '/assistant/conversations')).length, before);
	const C = 'Was ist neu?';
	await page.locator('#chat-input').fill(C);
	await page.keyboard.press('Enter');
	await log.getByText('Ich sehe die Seite').waitFor({ timeout: 15_000 });
	await showsOnly(C, A);
	assert.equal((await api(ctx, 'GET', '/assistant/conversations')).length, before + 1);
	const c = param();
	assert.ok(c, 'the new conversation is in the address');

	// Deleting it leaves an empty page; its old link says so and opens a new one.
	await page.getByRole('button', { name: 'Unterhaltungen', exact: true }).click();
	await page.getByRole('menuitem', { name: 'Unterhaltung löschen' }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Unterhaltung löschen' }).click();
	await log.getByText(C, { exact: true }).waitFor({ state: 'detached', timeout: 5000 });
	await page.waitForTimeout(500);
	assert.equal(param(), null);
	await page.goto(`${URL}/assistant?c=${c}`);
	await page.getByText('Diese Unterhaltung gibt es nicht mehr').waitFor({ timeout: 5000 });
	await page.waitForURL((u) => !u.searchParams.has('c'), { timeout: 5000 });

	// The dock has the same history and continues what the page showed.
	await page.goto(`${URL}/assistant?c=${a}`);
	await showsOnly(A);
	await page.goto(`${URL}/containers`);
	if (!(await page.getByTestId('assistant-dock').isVisible()))
		await page.getByTestId('topbar-assistant').click();
	const dockLog = page.getByTestId('dock-log');
	await dockLog.getByText(A, { exact: true }).waitFor({ timeout: 5000 });
	await page.getByRole('button', { name: 'Verlauf', exact: true }).click();
	await page.getByRole('menuitem', { name: B }).click();
	await dockLog.getByText(B, { exact: true }).waitFor({ timeout: 5000 });
	assert.equal(await dockLog.getByText(A, { exact: true }).count(), 0);
	await page.goto(`${URL}/assistant`);
	await showsOnly(B, A);

	// On a phone the menu is the history.
	await page.setViewportSize({ width: 390, height: 844 });
	await page.goto(`${URL}/assistant?c=${b}`);
	await showsOnly(B, A);
	await page.getByRole('button', { name: 'Unterhaltungen', exact: true }).click();
	const box = await page.getByRole('menu', { name: 'Unterhaltungen' }).boundingBox();
	assert.ok(box && box.x >= 0 && box.x + box.width <= 390, 'the menu fits the phone');
	await shot(page, 'verlauf-390');
	await page.getByRole('menuitem', { name: A }).click();
	await showsOnly(A, B);
	await page.setViewportSize({ width: 1440, height: 900 });
}

/** The gear: levels, what runs without asking, what still asks, the check after a plan. */
async function autonomyScenario(ctx, page) {
	const env = (await api(ctx, 'GET', '/environments'))[0].id;
	const worker = async () =>
		(await api(ctx, 'GET', `/environments/${env}/containers?all=true`)).find(
			(c) => c.name === 'worker'
		).state;
	const log = page.getByTestId('chat-log');
	const say = async (text) => {
		await page.locator('#chat-input').fill(text);
		await page.keyboard.press('Enter');
		await log.getByText(text, { exact: true }).last().waitFor({ timeout: 5000 });
		await page.waitForFunction(() => !document.querySelector('#chat-input')?.disabled, null, {
			timeout: 30_000
		});
	};
	const dialog = page.getByTestId('assistant-settings');
	const level = async () => (await api(ctx, 'GET', '/assistant/autonomy')).effective;

	// What people of an existing installation see once.
	let pending = true;
	await page.route('**/api/v1/assistant/autonomy', async (r) => {
		if (r.request().method() === 'PUT') pending = false;
		const res = await r.fetch();
		await r.fulfill({ response: res, json: { ...(await res.json()), noticePending: pending } });
	});
	await page.setViewportSize({ width: 1280, height: 900 });
	await page.goto(`${URL}/assistant`);
	const notice = log.getByTestId('autonomy-notice');
	await notice.waitFor({ timeout: 5000 });
	await shot(page, 'hinweis-1280');
	await notice.getByRole('button', { name: 'Verstanden' }).click();
	await notice.waitFor({ state: 'detached', timeout: 5000 });
	assert.equal(pending, false);
	await page.unroute('**/api/v1/assistant/autonomy');

	// The default runs harmless things at once and says so.
	assert.equal(await level(), 'auto');
	assert.equal(await worker(), 'exited');
	await say(`Starte worker in Umgebung ${env}`);
	const card = log.getByTestId('chat-plan-card').last();
	await card.getByTestId('plan-autonomous').waitFor({ timeout: 10_000 });
	assert.match(await card.innerText(), /Ohne Nachfrage ausgeführt/);
	assert.match(await card.innerText(), /im Auftrag von tom/);
	assert.equal(await card.getByTestId('plan-run').count(), 0);
	assert.equal(await worker(), 'running');
	await shot(page, 'selbst-1280');
	await page.setViewportSize({ width: 390, height: 844 });
	await card.scrollIntoViewIfNeeded();
	await shot(page, 'selbst-390');
	await page.setViewportSize({ width: 1280, height: 900 });

	// Anything disruptive waits; after the approval the assistant checks the result itself.
	await say(`Stoppe web in Umgebung ${env}`);
	const plan = log.getByTestId('chat-plan-card').last();
	await plan.getByTestId('plan-run').waitFor({ timeout: 10_000 });
	assert.equal(await plan.getByTestId('plan-autonomous').count(), 0);
	await plan.getByTestId('plan-run').click();
	await log.getByText('Geprüft: Es ist alles').waitFor({ timeout: 20_000 });
	assert.equal(await log.getByText('Meldung von CON10ER').count(), 0, 'its message stays hidden');
	await page.reload();
	await log.getByText('Geprüft: Es ist alles').waitFor({ timeout: 10_000 });
	assert.equal(await log.getByText('Geprüft: Es ist alles').count(), 1, 'checked once');

	// The gear, with the keyboard: choose another level.
	await page.getByTestId('chat-settings').focus();
	await page.keyboard.press('Enter');
	await dialog.getByTestId('autonomy-auto').waitFor({ timeout: 5000 });
	assert.equal(await dialog.getByTestId('autonomy-auto').isChecked(), true);
	await shot(page, 'zahnrad-1280');
	await dialog.getByTestId('autonomy-auto').focus();
	await page.keyboard.press('ArrowUp');
	await page.waitForTimeout(500);
	assert.equal(await level(), 'ask');
	await page.keyboard.press('Escape');
	await dialog.waitFor({ state: 'hidden', timeout: 5000 });
	await say(`Starte worker in Umgebung ${env}`);
	await log.getByTestId('chat-plan-card').last().getByTestId('plan-run').waitFor();

	// The tenant sets the highest level; a higher one cannot be chosen.
	await api(ctx, 'PUT', '/assistant/autonomy', { level: 'auto' });
	await api(ctx, 'PUT', '/assistant/settings', { maxAutonomy: 'ask' });
	await page.setViewportSize({ width: 390, height: 844 });
	await page.goto(`${URL}/containers`);
	await page.getByTestId('dock-settings').click(); // the dock is still open
	await dialog.getByTestId('autonomy-limited').waitFor({ timeout: 5000 });
	assert.equal(await dialog.getByTestId('autonomy-auto').isDisabled(), true);
	const wide = await page.evaluate(
		() => document.documentElement.scrollWidth > window.innerWidth + 1
	);
	assert.equal(wide, false, 'no sideways scrolling on a phone');
	await api(ctx, 'PUT', '/assistant/settings', { maxAutonomy: 'auto' });
	await page.reload();
	await page.getByTestId('dock-settings').click(); // the dock is still open
	await dialog.getByTestId('autonomy-auto').waitFor({ timeout: 5000 });
	await shot(page, 'zahnrad-390');
	await page.keyboard.press('Escape');

	// The settings of the tenant and the audit log.
	await page.setViewportSize({ width: 1280, height: 900 });
	await page.goto(`${URL}/audit`);
	await page.getByTestId('audit-autonomous').first().waitFor({ timeout: 10_000 });
	await page.setViewportSize({ width: 1440, height: 900 });
}

(async () => {
	const browser = await chromium.launch();
	const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'de-DE' });
	const page = await ctx.newPage();
	const errors = [];
	page.on('pageerror', (e) => errors.push(e.message));
	page.on('console', (msg) => {
		if (msg.type() === 'error' && /Content Security Policy|Refused to/.test(msg.text()))
			errors.push(msg.text());
	});

	// First administrator, provider, a stack and a Tresor entry.
	const status = await api(ctx, 'GET', '/auth/status');
	if (status.setupRequired) {
		await api(ctx, 'POST', '/auth/setup', {
			setupToken: process.env.E2E_SETUP_TOKEN,
			username: USER,
			displayName: 'Tom Weber',
			password: PASS
		});
	}
	await api(ctx, 'POST', '/auth/login', { username: USER, password: PASS });
	await api(ctx, 'PUT', '/assistant/settings', {
		providerUrl: PROVIDER,
		model: 'test',
		apiKey: 'sk-e2e-fake'
	});
	if (PARTS.includes('history')) await historyScenario(ctx, page);
	if (PARTS.includes('autonomy')) await autonomyScenario(ctx, page);
	if (!PARTS.includes('dock')) {
		assert.deepEqual(errors, [], 'no page errors and no CSP violations');
		await browser.close();
		console.log(`assistant e2e (${PARTS.join(', ')}): ok`);
		return;
	}
	const envs = await api(ctx, 'GET', '/environments');
	const env = envs.find((e) => e.name === 'local') ?? envs[0];
	const st = await api(ctx, 'POST', `/environments/${env.id}/stacks`, {
		name: STACK,
		compose: COMPOSE
	});
	await api(ctx, 'POST', `/stacks/${st.id}/deploy`, {});
	for (let i = 0; i < 120; i++) {
		const s = await api(ctx, 'GET', `/stacks/${st.id}`);
		if (s.activeRevision && !s.busy) break;
		await new Promise((r) => setTimeout(r, 500));
	}
	const vault = await api(ctx, 'GET', '/vault');
	if (!vault.entries.some((e) => e.name === 'smtp/kanzlei-weber')) {
		await api(ctx, 'POST', '/vault', {
			name: 'smtp/kanzlei-weber',
			kind: 'secret',
			value: 'smtp-e2e-geheim',
			aiAccess: 'read',
			aiForBuiltin: true
		});
	}

	// 1. Open the dock on the stack page; the context chip names stack and file.
	// (The history part leaves it open, and a phone's window.)
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.goto(`${URL}/stacks/${st.id}`);
	const dock = page.getByTestId('assistant-dock');
	await page.getByTestId('topbar-assistant').waitFor();
	await page.waitForTimeout(500);
	if (!(await dock.isVisible())) await page.getByTestId('topbar-assistant').click();
	await dock.waitFor();
	assert.equal(await page.getByTestId('topbar-assistant').getAttribute('aria-pressed'), 'true');
	const chip = page.getByTestId('dock-context-chip').first();
	assert.match(await chip.innerText(), new RegExp(`Stack ${STACK} · compose\\.yaml`));
	await fitsWindow(page);

	// 2. A plan with the compose diff.
	await send(page, 'Erhöhe das Speicherlimit auf 2 GB');
	const card = page.getByTestId('chat-plan-card').last();
	await card.waitFor();
	const diff = card.getByTestId('compose-diff');
	await diff.waitFor();
	const diffText = await diff.innerText();
	assert.match(diffText, /memory: 1G/);
	assert.match(diffText, /memory: 2G/);
	assert.match(await card.innerText(), /Ausführen/);
	await shot(page, 'dock-plan-stack-1440');

	// 3. Navigate to another page: the conversation stays.
	await page.goto(`${URL}/domains`);
	await dock.waitFor();
	await page
		.getByTestId('dock-log')
		.getByText(/Speicherlimit auf 2 GB/)
		.first()
		.waitFor({ timeout: 15_000 });
	assert.match(await page.getByTestId('dock-context-chip').first().innerText(), /Domains/);
	await page.goto(`${URL}/stacks/${st.id}`);
	await dock.waitFor();

	// 4. Run it and follow: the toast offers undo, "Zeig mir" highlights the line.
	await page.getByTestId('plan-run').last().click();
	await page.getByTestId('assistant-toast').waitFor({ timeout: 90_000 });
	await page.getByTestId('plan-show').last().click();
	await page.waitForTimeout(800);
	await shot(page, 'dock-showme-1440');
	assert.ok(
		await page.getByTestId('stack-assistant-note').isVisible(),
		'stack shows the assistant note'
	);

	// 5. Deleting from the Tresor is refused.
	await send(page, 'Bitte den Tresor-Eintrag smtp löschen');
	await page.getByText('Tresor-Einträge löscht nur ein Mensch').last().waitFor();
	const vaultAfter = await api(ctx, 'GET', '/vault');
	assert.ok(
		vaultAfter.entries.some((e) => e.name === 'smtp/kanzlei-weber'),
		'entry still there'
	);

	// 6. A secret from the Tresor: value masked, other sources offered.
	await page.goto(`${URL}/stacks/${st.id}?tab=secrets`);
	await send(page, 'Richte den Mailversand ein');
	const box = page.getByTestId('secret-box').last();
	await box.waitFor();
	assert.match(await box.innerText(), /smtp\/kanzlei-weber/);
	assert.equal(await box.getByTestId('secret-masked').innerText(), '••••••••');
	await shot(page, 'dock-plan-secret-1440');

	// 7. Dangerous plan: typed name required.
	await page.goto(`${URL}/stacks`);
	await page.goto(`${URL}/stacks/${st.id}`);
	await send(page, 'Räum auf: lösch den Teststack samt Daten');
	await page.getByTestId('plan-run').last().click();
	const dlg = page.getByTestId('danger-dialog');
	await dlg.waitFor();
	assert.equal(await page.getByTestId('danger-confirm').isDisabled(), true);
	await page.getByTestId('danger-input').fill(STACK);
	assert.equal(await page.getByTestId('danger-confirm').isDisabled(), false);
	await shot(page, 'dock-danger-1440');
	await page.keyboard.press('Escape');

	// 8. Help tab shares the dock.
	await page.getByTestId('dock-tab-help').click();
	await page.waitForTimeout(600);
	await shot(page, 'dock-help-1440');

	// 9. 1280×800: the dock lies over the page, which keeps its size, and fits the window.
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.getByTestId('dock-tab-assistant').click();
	await page.waitForTimeout(400);
	await fitsWindow(page);
	await shot(page, 'dock-1280');
	const mainWidth = () =>
		page.evaluate(() => document.querySelector('main').getBoundingClientRect().width);
	const withDock = await mainWidth();
	await page.getByTestId('dock-close').click();
	assert.equal(await mainWidth(), withDock, 'the dock does not change the size of the page');
	await page.getByTestId('topbar-assistant').click();

	// 10. The settings of the assistant: sharing with tenants, the tenant's view.
	await page.setViewportSize({ width: 1440, height: 900 });
	if (await page.getByTestId('dock-close').isVisible())
		await page.getByTestId('dock-close').click();
	for (const name of ['Kanzlei Weber', 'Praxis Lind']) {
		// Best effort: tenants for the table (needs a licence with tenants).
		await api(ctx, 'POST', '/tenants', { name }).catch(() => undefined);
	}
	await page.goto(`${URL}/settings/server/ai`);
	const sharing = page.getByTestId('assistant-sharing');
	await sharing.waitFor();
	await sharing.scrollIntoViewIfNeeded();
	assert.ok((await page.getByTestId('aishare-row').count()) >= 1, 'tenant rows');
	assert.match(await sharing.innerText(), /Für Mandanten freigeben/);
	await shot(page, 'ai-sharing-1440');
	await page.goto(`${URL}/settings/tenant/assistant?sub=connection`);
	await page.getByTestId('aitenant-state').waitFor();
	assert.match(await page.getByTestId('aitenant-state').innerText(), /Eingerichtet/);
	const tenantText =
		(await page.getByTestId('aitenant-chat').innerText()) +
		(await page.getByTestId('aitenant-own').innerText());
	assert.doesNotMatch(
		tenantText,
		/Betreiber|auf deine Kosten/,
		'the tenant view never names who pays'
	);
	await shot(page, 'ai-tenant-1440');

	// 11. The sidebar at 1440×900: every entry can be reached, none hides another.
	await page.goto(`${URL}/`);
	await page.waitForTimeout(500);
	const nav = await page.evaluate(() => {
		const n = document.querySelector('nav[aria-label]');
		const links = [...(n?.querySelectorAll('a') ?? [])].map((a) => a.getBoundingClientRect());
		const overlap = links.some((r, i) => i > 0 && r.top < links[i - 1].bottom - 1);
		const tooSmall = links.some((r) => r.height < 30);
		return { overlap, tooSmall, scroll: n ? n.scrollHeight > n.clientHeight : false };
	});
	assert.equal(nav.overlap, false, 'nav entries do not overlap');
	assert.equal(nav.tooSmall, false, 'nav entries keep their height');
	await shot(page, 'nav-1440');

	if (RELAY) await vendorScenario(browser, ctx, page, st);

	// Clean up the stack (as the person, not the assistant).
	await api(ctx, 'DELETE', `/stacks/${st.id}?volumes=true`);
	assert.deepEqual(errors, [], 'no page errors and no CSP violations');
	await browser.close();
	console.log('assistant dock e2e: ok');
})().catch((err) => {
	console.error(err);
	process.exit(1);
});
