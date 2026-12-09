<script lang="ts">
	import { Download, RefreshCw } from '@lucide/svelte';
	import CodeEditor from './CodeEditor.svelte';
	import CopyButton from './CopyButton.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';

	let { envId, containerId, name }: { envId: string; containerId: string; name: string } = $props();

	let text = $state<string | undefined>();
	let failure = $state('');
	let loading = $state(false);
	let version = $state(0);

	async function load() {
		loading = true;
		try {
			const data = await call(
				api.GET('/environments/{envId}/containers/{containerId}/inspect', {
					params: { path: { envId, containerId } }
				})
			);
			text = JSON.stringify(data, null, 2);
			failure = '';
			version++;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		void envId;
		void containerId;
		void load();
	});

	function download() {
		if (text == null) return;
		const url = URL.createObjectURL(new Blob([text], { type: 'application/json' }));
		const a = document.createElement('a');
		a.href = url;
		a.download = `${name.replace(/[^\w.-]+/g, '_')}-inspect.json`;
		document.body.append(a);
		a.click();
		a.remove();
		setTimeout(() => URL.revokeObjectURL(url), 1000);
	}
</script>

<section class="card overflow-hidden" aria-labelledby="ct-inspect-title">
	<div class="flex flex-wrap items-center gap-3 border-b border-line px-5 py-3">
		<div class="min-w-0 flex-1">
			<h2 id="ct-inspect-title" class="font-display text-base font-semibold">
				{m.ctr_inspect_title()}
			</h2>
			<p class="text-xs text-ink-muted">{m.ctr_inspect_hint()}</p>
		</div>
		<button type="button" class="btn btn-secondary btn-sm" disabled={loading} onclick={load}>
			<RefreshCw class="size-3.5" aria-hidden="true" />{m.ctr_inspect_reload()}
		</button>
		{#if text != null}
			<CopyButton {text} />
			<button type="button" class="btn btn-secondary btn-sm" onclick={download}>
				<Download class="size-3.5" aria-hidden="true" />{m.ctr_inspect_download()}
			</button>
		{/if}
	</div>
	{#if failure}
		<div class="p-5">
			<Notice kind="error" title={m.ctr_inspect_failed()}>{failure}</Notice>
		</div>
	{:else if text == null}
		<div class="p-5"><Spinner label={m.common_loading()} /></div>
	{:else}
		{#key version}
			<CodeEditor
				doc={text}
				language="json"
				readOnly
				frameless
				label={m.ctr_inspect_title()}
				onchange={() => {}}
				onsave={() => {}}
			/>
		{/key}
	{/if}
</section>
