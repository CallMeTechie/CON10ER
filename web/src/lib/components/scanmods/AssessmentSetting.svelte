<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Whether the AI assesses the scan results of the active tenant by itself.
	let data = $state<components['schemas']['AssessmentSettings'] | undefined>();
	let failure = $state('');
	let busy = $state(false);

	$effect(() => {
		call(api.GET('/settings/scanning/assessment'))
			.then((d) => (data = d))
			.catch((err) => (failure = errorMessage(err)));
	});

	async function set(auto: boolean) {
		busy = true;
		try {
			data = await call(api.PUT('/settings/scanning/assessment', { body: { auto } }));
			toasts.success(m.assess_set_saved());
		} catch (err) {
			toasts.error(m.scanset_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<section class="card flex max-w-3xl flex-col gap-3 p-5" aria-labelledby="assess-set">
	<h2 id="assess-set" class="text-sm font-semibold">{m.assess_set_title()}</h2>
	{#if failure}
		<Notice kind="error" title={m.scanset_load_failed()}>{failure}</Notice>
	{:else if !data}
		<Spinner label={m.common_loading()} />
	{:else}
		<Toggle
			checked={data.auto}
			label={m.assess_set_toggle()}
			showLabel
			disabled={busy || !data.canEdit}
			onchange={(on) => void set(on)}
		/>
		<p class="text-sm">{m.assess_set_text()}</p>
		<p class="text-xs text-ink-muted">{m.assess_set_data()}</p>
		<p class="text-xs text-ink-muted">{m.assess_set_off()}</p>
		{#if !data.canEdit}<p class="text-xs text-ink-muted">{m.assess_set_readonly()}</p>{/if}
	{/if}
</section>
