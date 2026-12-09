<script lang="ts">
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { open = $bindable(false), ondone }: { open?: boolean; ondone: () => void } = $props();

	let mode = $state<'password' | 'code'>('password');
	let secret = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	$effect(() => {
		if (!open) return;
		mode = 'password';
		secret = '';
		failure = '';
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!secret) return;
		busy = true;
		failure = '';
		try {
			const body =
				mode === 'password' ? { password: secret } : { code: secret.replace(/\s+/g, '') };
			await call(api.POST('/auth/mfa/totp/disable', { body }));
			toasts.success(m.totp_disabled_toast());
			open = false;
			ondone();
		} catch (err) {
			failure = errorMessage(err);
			secret = '';
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.totp_disable_title()}
	description={m.totp_disable_description()}
	size="sm"
>
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit}>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<fieldset class="flex flex-wrap gap-4 text-sm">
			<legend class="mb-2 font-medium">{m.totp_disable_with()}</legend>
			<label class="flex items-center gap-2">
				<input
					type="radio"
					class="size-4 accent-brand-blue"
					bind:group={mode}
					value="password"
					onchange={() => (secret = '')}
				/>
				{m.field_password()}
			</label>
			<label class="flex items-center gap-2">
				<input
					type="radio"
					class="size-4 accent-brand-blue"
					bind:group={mode}
					value="code"
					onchange={() => (secret = '')}
				/>
				{m.mfa_totp_code()}
			</label>
		</fieldset>
		{#if mode === 'password'}
			<input type="text" class="hidden" autocomplete="username" readonly />
			<Field
				label={m.account_current_password()}
				type="password"
				autocomplete="current-password"
				bind:value={secret}
				required
			/>
		{:else}
			<Field
				label={m.mfa_totp_code()}
				inputmode="numeric"
				autocomplete="one-time-code"
				bind:value={secret}
				required
			/>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{id}-form" class="btn btn-danger" disabled={busy || !secret}>
			{m.totp_disable()}
		</button>
	{/snippet}
</Modal>
