<script lang="ts">
	import { KeyRound, ShieldCheck, Smartphone } from '@lucide/svelte';
	import { tick } from 'svelte';
	import Field from './Field.svelte';
	import Notice from './Notice.svelte';
	import { errorMessage, type SecondFactorMethod } from '#lib/api/client.ts';
	import { getAssertion, webauthnErrorMessage, webauthnSupported } from '#lib/webauthn.ts';
	import { m } from '#lib/i18n.ts';

	type Request = {
		method: SecondFactorMethod;
		code?: string;
		credential?: Record<string, unknown>;
	};

	let {
		methods,
		getOptions,
		verify,
		submitLabel = m.login_mfa_submit()
	}: {
		/** Second factors the user has set up. */
		methods: SecondFactorMethod[];
		/** Fetches WebAuthn request options (the `publicKey` object). */
		getOptions: () => Promise<Record<string, unknown>>;
		/** Sends the second factor; throws when it was not accepted. */
		verify: (req: Request) => Promise<void>;
		submitLabel?: string;
	} = $props();

	const id = $props.id();
	const order: SecondFactorMethod[] = ['webauthn', 'totp', 'recovery'];
	const available = $derived(order.filter((x) => methods.includes(x)));
	const keyUsable = webauthnSupported();

	function initial(): SecondFactorMethod {
		if (methods.includes('webauthn') && keyUsable) return 'webauthn';
		if (methods.includes('totp')) return 'totp';
		return methods[0] ?? 'totp';
	}

	let method = $state<SecondFactorMethod>(initial());
	let code = $state('');
	let busy = $state(false);
	let failure = $state('');
	let panel: HTMLDivElement | undefined = $state();

	const labels: Record<SecondFactorMethod, () => string> = {
		webauthn: m.mfa_method_webauthn,
		totp: m.mfa_method_totp,
		recovery: m.mfa_method_recovery
	};
	const icons = { webauthn: KeyRound, totp: Smartphone, recovery: ShieldCheck };

	async function choose(next: SecondFactorMethod) {
		method = next;
		failure = '';
		code = '';
		await tick();
		panel?.querySelector<HTMLElement>('input, button')?.focus();
	}

	async function run(req: Request) {
		busy = true;
		failure = '';
		try {
			await verify(req);
		} catch (err) {
			failure = webauthnErrorMessage(err) ?? errorMessage(err);
			code = '';
		} finally {
			busy = false;
		}
	}

	function submitCode(e: SubmitEvent) {
		e.preventDefault();
		const c = method === 'totp' ? code.replace(/\s+/g, '') : code.trim();
		if (!c) return;
		void run({ method, code: c });
	}

	async function useKey() {
		busy = true;
		failure = '';
		try {
			const options = await getOptions();
			const credential = await getAssertion(options);
			await verify({ method: 'webauthn', credential });
		} catch (err) {
			failure = webauthnErrorMessage(err) ?? errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<div class="flex flex-col gap-5">
	{#if available.length > 1}
		<fieldset>
			<legend class="mb-2 text-sm font-medium">{m.mfa_method_choose()}</legend>
			<!-- One option per row: the labels are long ("Wiederherstellungscode") and the
			     login card is narrow, so side-by-side buttons overflowed. -->
			<div class="grid gap-2">
				{#each available as x (x)}
					{@const Icon = icons[x]}
					<label
						class="flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-sm has-focus-visible:ring-2 has-focus-visible:ring-brand-blue
							{method === x
							? 'border-brand-blue bg-select font-semibold text-brand-blue'
							: 'border-line hover:bg-line-soft'}"
					>
						<input
							type="radio"
							class="sr-only"
							name="{id}-method"
							value={x}
							checked={method === x}
							onchange={() => choose(x)}
						/>
						<Icon class="size-4 shrink-0" aria-hidden="true" />
						<span class="min-w-0 break-words">{labels[x]()}</span>
					</label>
				{/each}
			</div>
		</fieldset>
	{/if}

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	<div bind:this={panel}>
		{#if method === 'webauthn'}
			<p class="text-sm text-ink-muted">{m.mfa_webauthn_hint()}</p>
			{#if !keyUsable}
				<div class="mt-3"><Notice kind="warning">{m.webauthn_unsupported()}</Notice></div>
			{/if}
			<button
				type="button"
				class="btn btn-primary mt-4 w-full"
				disabled={busy || !keyUsable}
				onclick={useKey}
			>
				<KeyRound class="size-4" aria-hidden="true" />
				{busy ? m.mfa_webauthn_waiting() : m.mfa_webauthn_use()}
			</button>
		{:else}
			<form class="flex flex-col gap-4" onsubmit={submitCode}>
				{#if method === 'totp'}
					<Field
						label={m.mfa_totp_code()}
						hint={m.mfa_totp_code_hint()}
						bind:value={code}
						name="code"
						inputmode="numeric"
						autocomplete="one-time-code"
						maxlength={9}
						spellcheck={false}
						required
					/>
				{:else}
					<Field
						label={m.mfa_recovery_code()}
						hint={m.mfa_recovery_code_hint()}
						bind:value={code}
						name="recovery"
						autocomplete="off"
						autocapitalize="none"
						spellcheck={false}
						required
					/>
				{/if}
				<button type="submit" class="btn btn-primary w-full" disabled={busy || !code.trim()}>
					{busy ? m.login_busy() : submitLabel}
				</button>
			</form>
		{/if}
	</div>
</div>
