<script lang="ts">
	import CopyButton from '#lib/components/CopyButton.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';
	import type { PrometheusSettings } from '#lib/monitoring.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	/** Prometheus export (optional, off by default): /metrics with a bearer token. */
	let { open = $bindable(false) }: { open?: boolean } = $props();

	let settings = $state<PrometheusSettings | undefined>();
	let token = $state('');
	let failure = $state('');
	let busy = $state(false);

	onOpen(
		() => open,
		() => {
			token = '';
			call(api.GET('/monitoring/prometheus'))
				.then((s) => (settings = s))
				.catch((err) => (failure = errorMessage(err)));
		}
	);

	async function save(enabled: boolean, rotateToken = false) {
		busy = true;
		try {
			settings = await call(api.PUT('/monitoring/prometheus', { body: { enabled, rotateToken } }));
			if (settings.token) token = settings.token;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const url = $derived(typeof location === 'undefined' ? '/metrics' : `${location.origin}/metrics`);
	const scrape = $derived(
		`scrape_configs:\n  - job_name: con10er\n    scheme: ${url.startsWith('https') ? 'https' : 'http'}\n    authorization:\n      credentials: ${token || '<TOKEN>'}\n    static_configs:\n      - targets: ['${url.replace(/^https?:\/\//, '').replace(/\/metrics$/, '')}']`
	);
</script>

<Modal bind:open title={m.mon_prom_title()} description={m.mon_prom_desc()} size="lg">
	<div class="flex flex-col gap-4">
		{#if failure}<Notice kind="error" title={m.mon_prom_failed()}>{failure}</Notice>{/if}
		{#if settings}
			<Toggle
				checked={settings.enabled}
				label={m.mon_prom_enable()}
				showLabel
				disabled={busy}
				onchange={(on) => save(on)}
			/>
			<p class="text-sm text-ink-muted">
				{m.mon_prom_url()} <span class="font-mono text-ink">{url}</span>
			</p>
			{#if token}
				<Notice kind="warning" title={m.mon_prom_token_once()}>
					<span class="flex flex-wrap items-center gap-2">
						<code class="font-mono text-xs break-all">{token}</code>
						<CopyButton text={token} />
					</span>
				</Notice>
			{:else if settings.hasToken}
				<p class="text-sm text-ink-muted">
					{m.mon_prom_token_since({ at: formatDateTime(settings.tokenCreatedAt) })}
				</p>
			{/if}
			{#if settings.enabled}
				<pre
					class="overflow-x-auto rounded-lg bg-term p-3 font-mono text-xs text-term-ink">{scrape}</pre>
				<div>
					<button
						type="button"
						class="btn btn-neutral btn-sm"
						disabled={busy}
						onclick={() => save(true, true)}
					>
						{m.mon_prom_rotate()}
					</button>
				</div>
			{/if}
		{/if}
	</div>
</Modal>
