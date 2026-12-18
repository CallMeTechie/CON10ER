<script lang="ts">
	import { tick } from 'svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import RecoveryCodesView from './RecoveryCodesView.svelte';
	import { api, call, errorMessage, type WebAuthnCredential } from '#lib/api/client.ts';
	import { StepUpCancelled, withStepUp } from '#lib/stepup.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { createCredential, webauthnErrorMessage, webauthnSupported } from '#lib/webauthn.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		credential,
		ondone
	}: {
		open?: boolean;
		/** Credential to rename; undefined registers a new one. */
		credential?: WebAuthnCredential;
		ondone: () => void;
	} = $props();

	let name = $state('');
	let busy = $state(false);
	let failure = $state('');
	let codes = $state<string[]>([]);
	let codesHeading: HTMLHeadingElement | undefined = $state();
	const id = $props.id();
	const supported = webauthnSupported();

	onOpen(
		() => open,
		() => {
			name = credential?.name ?? '';
			failure = '';
			codes = [];
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		try {
			if (credential) {
				await call(
					api.PATCH('/auth/webauthn/credentials/{credentialId}', {
						params: { path: { credentialId: credential.id } },
						body: { name: name.trim() }
					})
				);
				toasts.success(m.passkey_renamed());
				open = false;
				ondone();
				return;
			}
			const options = await withStepUp(() => call(api.POST('/auth/webauthn/credentials/options')));
			const cred = await createCredential(options.publicKey);
			const res = await call(
				api.POST('/auth/webauthn/credentials', {
					body: { name: name.trim() || undefined, credential: cred }
				})
			);
			toasts.success(m.passkey_added({ name: res.credential.name }));
			ondone();
			if (res.recoveryCodes?.length) {
				codes = res.recoveryCodes;
				await tick();
				codesHeading?.focus();
			} else {
				open = false;
			}
		} catch (err) {
			if (err instanceof StepUpCancelled) return;
			failure = webauthnErrorMessage(err) ?? errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={credential ? m.passkey_rename_title() : m.passkey_add_title()}
	description={credential ? undefined : m.passkey_add_description()}
	size={codes.length ? 'md' : 'sm'}
>
	{#if codes.length}
		<h3 bind:this={codesHeading} tabindex="-1" class="mb-3 font-semibold">
			{m.passkey_done_heading()}
		</h3>
		<RecoveryCodesView {codes} />
	{:else}
		<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit}>
			{#if !credential && !supported}<Notice kind="warning">{m.webauthn_unsupported()}</Notice>{/if}
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<Field
				label={m.passkey_name()}
				hint={credential ? undefined : m.passkey_name_hint()}
				bind:value={name}
				maxlength={64}
				autocomplete="off"
				required={!!credential}
			/>
		</form>
	{/if}
	{#snippet footer()}
		{#if codes.length}
			<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
				{m.recovery_saved_close()}
			</button>
		{:else}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			<button
				type="submit"
				form="{id}-form"
				class="btn btn-primary"
				disabled={busy || (credential ? !name.trim() : !supported)}
			>
				{credential ? m.common_save() : busy ? m.passkey_waiting() : m.passkey_register()}
			</button>
		{/if}
	{/snippet}
</Modal>
