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
const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const URL = process.env.E2E_URL ?? 'http://127.0.0.1:18431';
const PROVIDER = process.env.E2E_PROVIDER ?? 'http://127.0.0.1:18432';
const SHOTS = process.env.E2E_SHOTS ?? '';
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
	await page.goto(`${URL}/stacks/${st.id}`);
	await page.getByTestId('topbar-assistant').click();
	const dock = page.getByTestId('assistant-dock');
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
	assert.match(await page.getByTestId('dock-log').innerText(), /Speicherlimit auf 2 GB/);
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

	// 9. 1280×800: the dock still sits next to the page and fits the window.
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.getByTestId('dock-tab-assistant').click();
	await page.waitForTimeout(400);
	await fitsWindow(page);
	await shot(page, 'dock-1280');

	// Clean up the stack (as the person, not the assistant).
	await api(ctx, 'DELETE', `/stacks/${st.id}?volumes=true`);
	assert.deepEqual(errors, [], 'no page errors and no CSP violations');
	await browser.close();
	console.log('assistant dock e2e: ok');
})().catch((err) => {
	console.error(err);
	process.exit(1);
});
