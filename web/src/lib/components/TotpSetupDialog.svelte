<script lang="ts">
	import { tick } from 'svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import RecoveryCodesView from './RecoveryCodesView.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage, type TotpEnrollment } from '#lib/api/client.ts';
	import { StepUpCancelled, withStepUp } from '#lib/stepup.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { open = $bindable(false), ondone }: { open?: boolean; ondone: () => void } = $props();

	type Step = 'loading' | 'scan' | 'codes' | 'failed';
	let step = $state<Step>('loading');
	let enrollment = $state<TotpEnrollment | undefined>();
	let qr = $state('');
	let code = $state('');
	let codes = $state<string[]>([]);
	let busy = $state(false);
	let failure = $state('');
	let codesHeading: HTMLHeadingElement | undefined = $state();

	const groupedSecret = $derived(enrollment?.secret.replace(/(.{4})/g, '$1 ').trim() ?? '');

	async function begin() {
		step = 'loading';
		failure = '';
		code = '';
		qr = '';
		try {
			enrollment = await withStepUp(() => call(api.POST('/auth/mfa/totp')));
			const QRCode = (await import('qrcode')).default;
			const svg = await QRCode.toString(enrollment.uri, {
				type: 'svg',
				margin: 2,
				errorCorrectionLevel: 'M',
				color: { dark: '#101828', light: '#ffffff' }
			});
			qr = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
			step = 'scan';
		} catch (err) {
			if (err instanceof StepUpCancelled) {
				open = false;
				return;
			}
			failure = errorMessage(err);
			step = 'failed';
		}
	}

	$effect(() => {
		if (open) void begin();
	});

	async function confirm(e: SubmitEvent) {
		e.preventDefault();
		const c = code.replace(/\s+/g, '');
		if (!c) return;
		busy = true;
		failure = '';
		try {
			const res = await call(api.POST('/auth/mfa/totp/confirm', { body: { code: c } }));
			toasts.success(m.totp_enabled_toast());
			ondone();
			if (res.codes.length) {
				codes = res.codes;
				step = 'codes';
				await tick();
				codesHeading?.focus();
			} else {
				open = false;
			}
		} catch (err) {
			failure = errorMessage(err);
			code = '';
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.totp_setup_title()} size="md">
	{#if step === 'loading'}
		<Spinner label={m.common_loading()} />
	{:else if step === 'failed'}
		<Notice kind="error">{failure}</Notice>
	{:else if step === 'scan' && enrollment}
		<form id="totp-form" class="flex flex-col gap-5" onsubmit={confirm}>
			<ol class="flex list-decimal flex-col gap-1 pl-5 text-sm text-ink-muted">
				<li>{m.totp_step_scan()}</li>
				<li>{m.totp_step_confirm()}</li>
			</ol>
			<div class="flex flex-col items-center gap-4 sm:flex-row sm:items-start">
				<img
					src={qr}
					alt={m.totp_qr_alt()}
					width="184"
					height="184"
					class="size-46 shrink-0 rounded-lg border border-line bg-white"
				/>
				<div class="flex min-w-0 flex-col gap-2 text-sm">
					<p class="text-ink-muted">{m.totp_manual()}</p>
					<code
						class="rounded-md border border-line bg-page px-3 py-2 font-mono text-[13px] break-all"
						aria-label={m.totp_secret_label()}
					>
						{groupedSecret}
					</code>
					<div><CopyButton text={enrollment.secret} label={m.totp_copy_secret()} /></div>
					<p class="text-xs text-ink-faint">{m.totp_manual_params()}</p>
				</div>
			</div>
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<Field
				label={m.mfa_totp_code()}
				hint={m.totp_confirm_hint()}
				bind:value={code}
				name="totp"
				inputmode="numeric"
				autocomplete="one-time-code"
				maxlength={9}
				spellcheck={false}
				required
			/>
		</form>
	{:else if step === 'codes'}
		<h3 bind:this={codesHeading} tabindex="-1" class="mb-3 font-semibold">
			{m.totp_done_heading()}
		</h3>
		<RecoveryCodesView {codes} />
	{/if}
	{#snippet footer()}
		{#if step === 'codes'}
			<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
				{m.recovery_saved_close()}
			</button>
		{:else}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			{#if step === 'scan'}
				<button
					type="submit"
					form="totp-form"
					class="btn btn-primary"
					disabled={busy || !code.trim()}
				>
					{m.totp_activate()}
				</button>
			{/if}
		{/if}
	{/snippet}
</Modal>
