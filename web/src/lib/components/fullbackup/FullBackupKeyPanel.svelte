<script lang="ts">
	import { secretField } from '#lib/autofill.ts';
	import { Fingerprint, Info, KeyRound, Printer, ScrollText } from '@lucide/svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		passphraseStrength,
		suggestPassphrase,
		type FullBackupKey,
		type Scope
	} from '#lib/fullbackup.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let {
		key,
		scope,
		canManage,
		onchange
	}: { key: FullBackupKey; scope: Scope; canManage: boolean; onchange: () => void } = $props();

	const date = (v: string | undefined): string =>
		v ? (formatDateTime(v).split(',')[0] ?? '–') : '–';

	// Setting up the key.
	let pass = $state('');
	let repeat = $state('');
	let busy = $state(false);
	let failure = $state('');
	let code = $state('');
	let codeOpen = $state(false);
	let stored = $state(false);
	let showPass = $state(false);
	const strength = $derived(passphraseStrength(pass));

	async function setup(e: SubmitEvent) {
		e.preventDefault();
		if (pass.length < 12 || pass !== repeat) return;
		busy = true;
		failure = '';
		try {
			const r = await call(
				api.PUT('/full-backups/key', { params: { query: { scope } }, body: { passphrase: pass } })
			);
			code = r.recoveryCode;
			stored = false;
			codeOpen = true;
			pass = repeat = '';
			onchange();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	// Changing the passphrase.
	let changeOpen = $state(false);
	let current = $state('');
	let next = $state('');
	let nextRepeat = $state('');
	let changeError = $state('');
	async function change(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		changeError = '';
		try {
			await call(
				api.POST('/full-backups/key/passphrase', {
					params: { query: { scope } },
					body: { secret: current, newPassphrase: next }
				})
			);
			changeOpen = false;
			current = next = nextRepeat = '';
			toasts.success(m.fb_key_changed());
			onchange();
		} catch (err) {
			changeError = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	// A new recovery code.
	let renewOpen = $state(false);
	let renewSecret = $state('');
	let renewError = $state('');
	async function renew(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		renewError = '';
		try {
			const r = await call(
				api.POST('/full-backups/key/recovery-code', {
					params: { query: { scope } },
					body: { secret: renewSecret }
				})
			);
			renewOpen = false;
			renewSecret = '';
			code = r.recoveryCode;
			stored = false;
			codeOpen = true;
			onchange();
		} catch (err) {
			renewError = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<section
	id="fb-key"
	class="card flex flex-col gap-4 border-t-[3px] border-t-brand-blue p-5"
	aria-labelledby="fb-key-title"
>
	<div class="flex items-center justify-between gap-3">
		<h3 id="fb-key-title" class="font-display text-base font-bold">{m.fb_key_title()}</h3>
		<span
			class="rounded-full px-2 py-0.5 text-[11px] font-bold tracking-wide uppercase {key.configured
				? 'bg-chip-ok text-success-ink'
				: 'bg-chip-warn text-warning-ink'}"
		>
			{key.configured ? m.fb_key_configured() : m.fb_key_not_configured()}
		</span>
	</div>
	<p class="text-sm leading-relaxed text-ink-muted">
		{scope === 'server'
			? m.fb_key_intro_server()
			: meCloud()
				? m.cloud_fb_key_intro()
				: m.fb_key_intro()}
	</p>

	{#if !key.configured}
		{#if canManage}
			<form class="grid gap-4 sm:grid-cols-2" onsubmit={setup}>
				{#if failure}<div class="sm:col-span-2"><Notice kind="error">{failure}</Notice></div>{/if}
				<label class="flex flex-col gap-1.5 text-sm font-semibold">
					{m.fb_passphrase()}
					<input
						class="input font-mono font-normal"
						{...secretField('fullbackup-key-new')}
						type={showPass ? 'text' : 'password'}
						bind:value={pass}
					/>
					<span class="text-xs font-normal text-ink-muted">
						{pass
							? m.fb_strength({
									level:
										strength.score >= 4
											? m.fb_strong()
											: strength.score >= 2
												? m.fb_medium()
												: m.fb_weak(),
									words: strength.words
								})
							: m.fb_min_chars()}
						·
						<button
							type="button"
							class="font-semibold text-brand-blue hover:underline"
							onclick={() => {
								pass = repeat = suggestPassphrase();
								showPass = true;
							}}
						>
							{m.fb_suggest()}
						</button>
					</span>
				</label>
				<label class="flex flex-col gap-1.5 text-sm font-semibold">
					{m.fb_repeat()}
					<input
						class="input font-mono font-normal"
						{...secretField('fullbackup-key-repeat')}
						type={showPass ? 'text' : 'password'}
						bind:value={repeat}
						aria-invalid={repeat.length > 0 && repeat !== pass}
					/>
					<span class="text-xs font-normal text-ink-muted">
						{repeat ? (repeat === pass ? m.fb_match() : m.fb_no_match()) : ''}
					</span>
				</label>
				<div class="sm:col-span-2">
					<button
						type="submit"
						class="btn btn-primary"
						disabled={busy || pass.length < 12 || pass !== repeat}
					>
						<KeyRound class="size-4" aria-hidden="true" />{m.fb_key_setup()}
					</button>
				</div>
			</form>
		{:else}
			<Notice kind="info">{m.fb_key_ask_admin()}</Notice>
		{/if}
	{:else}
		<div class="grid gap-3 md:grid-cols-3">
			<div class="flex flex-col gap-1.5 rounded-lg border border-line p-3.5">
				<span class="flex items-center gap-2 text-sm font-bold">
					<KeyRound class="size-4 text-success-ink" aria-hidden="true" />{m.fb_passphrase()}
				</span>
				<span class="text-xs text-ink-muted">
					{m.fb_set_on_by({ date: date(key.passphraseSetAt), by: key.passphraseSetBy ?? '' })}
				</span>
				<span class="grid grid-cols-5 gap-1" aria-hidden="true">
					{#each [0, 1, 2, 3, 4] as i (i)}<span class="h-1 rounded-full bg-success-ink"
						></span>{/each}
				</span>
				{#if canManage}
					<button
						type="button"
						class="btn btn-neutral btn-sm mt-1 self-start"
						onclick={() => (changeOpen = true)}
					>
						{m.fb_change()}
					</button>
				{/if}
			</div>
			<div class="flex flex-col gap-1.5 rounded-lg border border-line p-3.5">
				<span class="flex items-center gap-2 text-sm font-bold">
					<ScrollText class="size-4 text-brand-blue" aria-hidden="true" />{m.fb_recovery_code()}
				</span>
				<span class="text-xs text-ink-muted">
					{m.fb_printed_on({ date: date(key.recoverySetAt) })}
				</span>
				<code class="font-mono text-xs">{key.recoveryMask}</code>
				{#if canManage}
					<button
						type="button"
						class="btn btn-neutral btn-sm mt-1 self-start"
						onclick={() => (renewOpen = true)}
					>
						{m.fb_reprint()}
					</button>
				{/if}
			</div>
			<div class="flex flex-col gap-1.5 rounded-lg border border-line p-3.5">
				<span class="flex items-center gap-2 text-sm font-bold">
					<Fingerprint class="size-4 text-ink-muted" aria-hidden="true" />{m.fb_fingerprint()}
				</span>
				<span class="text-xs text-ink-muted">{m.fb_in_every_file()}</span>
				<code class="font-mono text-xs">{key.fingerprint}</code>
				<span class="text-xs text-ink-muted">{m.fb_compare_on_import()}</span>
			</div>
		</div>
		<div class="flex gap-3 rounded-lg border border-chip-info-line bg-chip-info p-3 text-[13px]">
			<Info class="mt-0.5 size-4 flex-none text-brand-blue" aria-hidden="true" />
			<span>{meCloud() ? m.cloud_fb_key_change_note() : m.fb_key_change_note()}</span>
		</div>
	{/if}
</section>

<Modal bind:open={codeOpen} title={m.fb_code_title()} size="dialog" onbeforeclose={() => stored}>
	<div class="fb-print flex flex-col gap-4">
		<p class="text-sm text-ink-muted">{meCloud() ? m.cloud_fb_code_text() : m.fb_code_text()}</p>
		<div
			class="flex items-center justify-between gap-3 rounded-lg border-2 border-dashed border-line-strong bg-brand-light p-4"
		>
			<code class="font-mono text-xl font-bold tracking-wider">{code}</code>
			<CopyButton text={code} label={m.fb_copy_code()} />
		</div>
		<p class="hidden text-sm print:block">
			{m.fb_code_print_note({ scope: scope === 'server' ? m.fb_the_server() : m.fb_the_tenant() })}
		</p>
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" class="size-4" bind:checked={stored} />
			{m.fb_code_stored()}
		</label>
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-neutral" onclick={() => window.print()}>
			<Printer class="size-4" aria-hidden="true" />{m.fb_print()}
		</button>
		<button
			type="button"
			class="btn btn-primary"
			disabled={!stored}
			onclick={() => (codeOpen = false)}
		>
			{m.fb_done()}
		</button>
	{/snippet}
</Modal>

<Modal bind:open={changeOpen} title={m.fb_change_pass_title()} size="dialog">
	<form id="fb-change-form" class="flex flex-col gap-3" onsubmit={change}>
		<p class="text-sm text-ink-muted">{m.fb_change_pass_text()}</p>
		{#if changeError}<Notice kind="error">{changeError}</Notice>{/if}
		<label class="flex flex-col gap-1.5 text-sm font-semibold">
			{m.fb_current_or_code()}
			<input
				class="input font-mono font-normal"
				{...secretField('fullbackup-key-current')}
				bind:value={current}
				required
			/>
		</label>
		<label class="flex flex-col gap-1.5 text-sm font-semibold">
			{m.fb_new_passphrase()}
			<input
				class="input font-mono font-normal"
				{...secretField('fullbackup-key-next')}
				bind:value={next}
				required
			/>
		</label>
		<label class="flex flex-col gap-1.5 text-sm font-semibold">
			{m.fb_repeat()}
			<input
				class="input font-mono font-normal"
				{...secretField('fullbackup-key-next-repeat')}
				bind:value={nextRepeat}
				aria-invalid={nextRepeat.length > 0 && nextRepeat !== next}
				required
			/>
		</label>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-neutral" onclick={() => (changeOpen = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="fb-change-form"
			class="btn btn-primary"
			disabled={busy || next.length < 12 || next !== nextRepeat || !current}
		>
			{m.fb_change_pass()}
		</button>
	{/snippet}
</Modal>

<Modal bind:open={renewOpen} title={m.fb_renew_title()} size="dialog">
	<form id="fb-renew-form" class="flex flex-col gap-3" onsubmit={renew}>
		<p class="text-sm text-ink-muted">{m.fb_renew_text()}</p>
		{#if renewError}<Notice kind="error">{renewError}</Notice>{/if}
		<label class="flex flex-col gap-1.5 text-sm font-semibold">
			{m.fb_passphrase()}
			<input
				class="input font-mono font-normal"
				{...secretField('fullbackup-key-renew')}
				bind:value={renewSecret}
				required
			/>
		</label>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-neutral" onclick={() => (renewOpen = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="fb-renew-form"
			class="btn btn-primary"
			disabled={busy || !renewSecret}
		>
			{m.fb_renew()}
		</button>
	{/snippet}
</Modal>
