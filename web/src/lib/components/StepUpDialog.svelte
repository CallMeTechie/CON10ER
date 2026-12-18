<script lang="ts">
	import { untrack } from 'svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import SecondFactorForm from './SecondFactorForm.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type MfaStatus,
		type SecondFactorMethod
	} from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { stepUp } from '#lib/stepup.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let open = $state(false);
	let status = $state<MfaStatus | undefined>();
	let failure = $state('');
	let handled = 0;

	const methods = $derived.by(() => {
		const list: SecondFactorMethod[] = [];
		if (!status) return list;
		if (status.webauthnCredentials > 0) list.push('webauthn');
		if (status.totpEnabled) list.push('totp');
		if (status.recoveryCodesRemaining > 0) list.push('recovery');
		return list;
	});

	async function load() {
		status = undefined;
		failure = '';
		try {
			status = await call(api.GET('/auth/mfa'));
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	// Open once per request and load the user's second factors each time.
	$effect(() => {
		const seq = stepUp.seq;
		if (seq === handled) return;
		handled = seq;
		untrack(() => {
			open = true;
			void load();
		});
	});

	// Closed without confirming (Escape, close button, cancel): the request fails.
	function onclose() {
		stepUp.finish(false);
	}

	async function verify(body: {
		method: SecondFactorMethod;
		code?: string;
		credential?: Record<string, unknown>;
	}) {
		const res = await call(api.POST('/auth/mfa/verify', { body }));
		session.markVerified(res.verifiedAt);
		stepUp.finish(true);
		open = false;
	}

	async function getOptions() {
		const res = await call(api.POST('/auth/mfa/webauthn/options'));
		return res.publicKey;
	}
</script>

<Modal bind:open title={m.stepup_title()} description={m.stepup_description()} size="sm" {onclose}>
	<div class="flex flex-col gap-4">
		{#if stepUp.reason}<p class="text-sm font-medium">{stepUp.reason}</p>{/if}
		{#if failure}
			<Notice kind="error">{failure}</Notice>
		{:else if !status}
			<Spinner label={m.common_loading()} />
		{:else if methods.length === 0}
			<Notice kind="warning" title={m.stepup_no_factor_title()}>
				{m.stepup_no_factor()}
				<a
					href="/settings/security"
					class="font-semibold text-brand-blue underline"
					onclick={() => (open = false)}
				>
					{m.stepup_no_factor_link()}
				</a>
			</Notice>
		{:else}
			<SecondFactorForm {methods} {getOptions} {verify} submitLabel={m.stepup_submit()} />
		{/if}
	</div>
</Modal>
