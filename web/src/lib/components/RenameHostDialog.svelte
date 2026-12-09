<script lang="ts">
	import { untrack } from 'svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		env,
		onsaved
	}: { open?: boolean; env?: Environment; onsaved: () => void } = $props();

	let name = $state('');
	let scanner = $state<'' | 'grype' | 'trivy'>('');
	let scanAfterDeploy = $state(false);
	// The environment reports the effective scanner (an explicit choice cannot be told apart
	// from the server default), so the setting is only sent when the user changes the field.
	let scannerTouched = $state(false);
	const uid = $props.id();
	let busy = $state(false);
	let failure = $state('');

	$effect(() => {
		if (!open) return;
		const current = untrack(() => env);
		name = current?.name ?? '';
		scanner = current?.scanner ?? '';
		scannerTouched = false;
		scanAfterDeploy = current?.scanAfterDeploy ?? false;
		failure = '';
	});

	const nameError = $derived(name.trim().length > 64 ? m.hosts_name_too_long() : undefined);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!env || !name.trim() || nameError) return;
		busy = true;
		failure = '';
		try {
			const body: { name?: string; scanner?: '' | 'grype' | 'trivy'; scanAfterDeploy?: boolean } =
				{};
			if (name.trim() !== env.name) body.name = name.trim();
			if (scannerTouched) body.scanner = scanner;
			if (scanAfterDeploy !== !!env.scanAfterDeploy) body.scanAfterDeploy = scanAfterDeploy;
			if (Object.keys(body).length) {
				await call(
					api.PATCH('/environments/{envId}', { params: { path: { envId: env.id } }, body })
				);
			}
			toasts.success(
				body.name ? m.hosts_renamed({ name: name.trim() }) : m.scans_host_saved({ name: env.name })
			);
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.scans_host_edit_title({ name: env?.name ?? '' })} size="md">
	<form id="rename-host-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field
			label={m.hosts_field_name()}
			error={nameError}
			bind:value={name}
			maxlength={64}
			autocomplete="off"
			required
		/>
		<fieldset class="flex flex-col gap-4 rounded-lg border border-line p-4">
			<legend class="px-1 text-sm font-semibold">{m.scans_host_section()}</legend>
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-scanner" class="text-sm font-medium">{m.scans_field_scanner()}</label>
				<select
					id="{uid}-scanner"
					class="input"
					bind:value={scanner}
					onchange={() => (scannerTouched = true)}
					aria-describedby="{uid}-scanner-hint"
				>
					<option value="">{m.scans_scanner_server_default()}</option>
					<option value="grype">Grype</option>
					<option value="trivy">Trivy</option>
				</select>
				<p id="{uid}-scanner-hint" class="text-xs text-ink-faint">
					{m.scans_scanner_hint()}
				</p>
			</div>
			<label class="flex items-start gap-3 text-sm">
				<input
					type="checkbox"
					class="mt-0.5 size-4 accent-brand-blue"
					bind:checked={scanAfterDeploy}
				/>
				<span>
					<span class="font-medium">{m.scans_after_deploy()}</span>
					<span class="block text-ink-muted">{m.scans_after_deploy_hint()}</span>
				</span>
			</label>
		</fieldset>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="rename-host-form"
			class="btn btn-primary"
			disabled={busy || !name.trim() || !!nameError}
		>
			{m.common_save()}
		</button>
	{/snippet}
</Modal>
