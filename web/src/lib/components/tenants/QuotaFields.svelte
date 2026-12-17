<script lang="ts">
	import Field from '../Field.svelte';
	import { m } from '#lib/i18n.ts';

	/** Quota inputs: hosts, stacks and storage in GB; empty or 0 means unlimited. */
	let {
		hosts = $bindable(''),
		stacks = $bindable(''),
		storageGb = $bindable('')
	}: { hosts?: string; stacks?: string; storageGb?: string } = $props();
</script>

<fieldset class="grid gap-3 sm:grid-cols-3">
	<legend class="mb-1.5 text-sm font-medium">{m.ten_quota_legend()}</legend>
	<Field label={m.ten_hosts()} type="number" min="0" inputmode="numeric" bind:value={hosts} />
	<Field label={m.ten_stacks()} type="number" min="0" inputmode="numeric" bind:value={stacks} />
	<Field
		label={m.ten_storage_gb()}
		type="number"
		min="0"
		inputmode="numeric"
		bind:value={storageGb}
	/>
	<p class="text-xs text-ink-faint sm:col-span-3">{m.ten_quota_hint()}</p>
</fieldset>
