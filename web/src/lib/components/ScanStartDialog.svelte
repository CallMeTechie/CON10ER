<script lang="ts">
	import Modal from './Modal.svelte';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { scannerLabel } from '#lib/jobs.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Start a vulnerability scan of one image (0.7.2) with an optional choice of the scanner;
	 * "Standard" keeps the effective setting (host, tenant, server).
	 */
	let {
		open = $bindable(false),
		name,
		defaultScanner,
		onstart
	}: {
		open?: boolean;
		/** Image shown in the title. */
		name: string;
		/** Effective scanner of the host (what "Standard" means). */
		defaultScanner?: string;
		onstart: (scanner: 'grype' | 'trivy' | undefined) => void;
	} = $props();

	const uid = $props.id();
	let scanner = $state<'' | 'grype' | 'trivy'>('');

	onOpen(
		() => open,
		() => (scanner = '')
	);

	function submit(e: SubmitEvent) {
		e.preventDefault();
		open = false;
		onstart(scanner || undefined);
	}
</script>

<Modal bind:open title={m.scanset_dialog_title({ name })} description={m.scanset_dialog_hint()}>
	<form id="{uid}-form" class="flex flex-col gap-1.5" onsubmit={submit}>
		<label for="{uid}-scanner" class="text-sm font-medium">{m.scans_field_scanner()}</label>
		<select id="{uid}-scanner" class="input" bind:value={scanner}>
			<option value="">
				{m.scanset_dialog_default({ scanner: scannerLabel(defaultScanner) })}
			</option>
			<option value="grype">Grype</option>
			<option value="trivy">Trivy</option>
		</select>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary">
			{m.scanset_dialog_start()}
		</button>
	{/snippet}
</Modal>
