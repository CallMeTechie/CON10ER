<script lang="ts">
	import { Link2, RefreshCw, Rocket, Unplug } from '@lucide/svelte';
	import ConfirmDialog from '../ConfirmDialog.svelte';
	import Field from '../Field.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import StackDeployDialog from '../StackDeployDialog.svelte';
	import StatusChip from '../StatusChip.svelte';
	import { api, ApiFailure, call, errorMessage, type StackDetail } from '#lib/api/client.ts';
	import type { CloudShopLink } from '#lib/cloud.svelte.ts';
	import { formatDate, formatDateTime, formatRelative, m } from '#lib/i18n.ts';
	import { StepUpCancelled, withStepUp } from '#lib/stepup.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * "Shop verbinden" (0.11.0): one click gives the shop its service account and writes the token
	 * into the secret of its stack. The value never reaches the browser.
	 */
	let {
		link,
		failure,
		onchange
	}: {
		link?: CloudShopLink;
		failure: string;
		onchange: (l?: CloudShopLink) => void;
	} = $props();

	let stackId = $state('');
	$effect(() => {
		if (link?.stacks && !link.stacks.some((s) => s.id === stackId))
			stackId = link.stacks.find((s) => s.suggested)?.id ?? '';
	});
	const chosen = $derived(link?.stacks?.find((s) => s.id === stackId));

	type Action = 'connect' | 'rotate' | 'disconnect';
	let busy = $state(false);
	let problem = $state('');
	let disconnectOpen = $state(false);

	// Without a second factor the server asks for the password.
	let passwordOpen = $state(false);
	let password = $state('');
	let passwordFailure = $state('');
	let pending = $state<Action>('connect');

	async function send(action: Action, pw?: string): Promise<CloudShopLink | undefined> {
		const body = { password: pw };
		switch (action) {
			case 'connect':
				return call(api.POST('/cloud/shop-link', { body: { ...body, stackId } }));
			case 'rotate':
				return call(api.POST('/cloud/shop-link/rotate', { body }));
			case 'disconnect':
				await call(api.POST('/cloud/shop-link/disconnect', { body }));
				return undefined;
		}
	}

	async function run(action: Action, pw?: string) {
		busy = true;
		problem = passwordFailure = '';
		try {
			const next = await withStepUp(() => send(action, pw), m.cloud_shop_stepup());
			passwordOpen = disconnectOpen = false;
			toasts.success(
				action === 'connect'
					? m.cloud_shop_connected({ secret: next?.secretName ?? '' })
					: action === 'rotate'
						? m.cloud_shop_rotated()
						: m.cloud_shop_disconnected()
			);
			onchange(next);
		} catch (err) {
			if (err instanceof StepUpCancelled) return;
			if (err instanceof ApiFailure && err.code === 'password_required') {
				pending = action;
				password = '';
				disconnectOpen = false;
				passwordOpen = true;
			} else if (passwordOpen) passwordFailure = errorMessage(err);
			else problem = errorMessage(err);
			if (!passwordOpen) disconnectOpen = false;
		} finally {
			busy = false;
		}
	}

	function confirmPassword(e: SubmitEvent) {
		e.preventDefault();
		if (password) void run(pending, password);
	}

	// Redeploy through the normal deploy dialog: scan policy and four eyes apply as always.
	let deployOpen = $state(false);
	let stack = $state<StackDetail | undefined>();
	async function openDeploy() {
		if (!link?.stackId) return;
		busy = true;
		problem = '';
		try {
			stack = await call(
				api.GET('/stacks/{stackId}', { params: { path: { stackId: link.stackId } } })
			);
			deployOpen = true;
		} catch (err) {
			problem = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	const envLine = $derived(`${link?.secretName ?? ''}: \${${link?.secretName ?? ''}}`);
	const id = $props.id();
</script>

{#snippet fact(label: string, value: string, mono = false, title = '')}
	<div class="flex min-w-0 flex-col gap-0.5">
		<dt class="text-xs text-ink-faint">{label}</dt>
		<dd
			class="text-[13px] font-semibold break-words {mono ? 'font-mono' : ''}"
			title={title || undefined}
		>
			{value}
		</dd>
	</div>
{/snippet}

{#snippet unused()}
	<Notice kind="warning" title={m.cloud_shop_unused_title({ secret: link?.secretName ?? '' })}>
		{m.cloud_shop_unused_text()}
		<code class="mt-1 block w-fit rounded bg-white/70 px-2 py-1 font-mono text-xs">{envLine}</code>
	</Notice>
{/snippet}

<section class="card flex flex-col gap-4 p-[18px]" aria-labelledby="{id}-title">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0 flex-1 basis-80">
			<h2 id="{id}-title" class="flex items-center gap-2.5 font-display text-base font-bold">
				{m.cloud_shop_title()}
				{#if link}
					<StatusChip
						small
						tone={link.connected ? 'ok' : 'neutral'}
						label={link.connected ? m.cloud_shop_on() : m.cloud_shop_off()}
					/>
				{/if}
			</h2>
			<p class="mt-1.5 max-w-3xl text-[13px] leading-relaxed text-ink-muted">
				{m.cloud_shop_text()}
			</p>
		</div>
		{#if link?.connected}
			<div class="flex flex-wrap gap-2">
				<button
					type="button"
					class="btn btn-secondary btn-sm"
					disabled={busy || link.stackMissing}
					onclick={() => run('rotate')}
				>
					<RefreshCw class="size-3.5" aria-hidden="true" />{m.cloud_shop_rotate()}
				</button>
				<button
					type="button"
					class="btn btn-secondary btn-sm text-danger-ink"
					disabled={busy}
					onclick={() => (disconnectOpen = true)}
				>
					<Unplug class="size-3.5" aria-hidden="true" />{m.cloud_shop_disconnect()}
				</button>
			</div>
		{/if}
	</div>

	{#if failure}<Notice kind="error" title={m.cloud_shop_failed()}>{failure}</Notice>{/if}
	{#if problem}<Notice kind="error" title={m.cloud_op_action_failed()}>{problem}</Notice>{/if}

	{#if !link}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else if link.connected}
		<dl class="grid grid-cols-2 gap-x-6 gap-y-3.5 @main-lg:grid-cols-5">
			{@render fact(
				m.cloud_shop_stack(),
				[link.stackName, link.environmentName].filter(Boolean).join(' · ')
			)}
			{@render fact(
				m.cloud_shop_since(),
				m.cloud_shop_since_by({
					date: formatDate(link.connectedAt),
					name: link.connectedBy ?? ''
				})
			)}
			{@render fact(
				m.cloud_shop_last(),
				link.lastUsedAt ? formatRelative(link.lastUsedAt) : m.cloud_shop_last_never(),
				false,
				link.lastUsedAt ? formatDateTime(link.lastUsedAt) : ''
			)}
			{@render fact(m.cloud_shop_token_at(), formatDate(link.tokenCreatedAt))}
			{@render fact(
				m.cloud_shop_account(),
				m.cloud_shop_account_rights({ name: link.accountName })
			)}
		</dl>
		{#if link.stackMissing}
			<Notice kind="error">{m.cloud_shop_missing({ stack: link.stackName ?? '' })}</Notice>
		{:else}
			{#if link.secretChanged}
				<Notice kind="warning">{m.cloud_shop_changed({ secret: link.secretName })}</Notice>
			{/if}
			{#if !link.secretUsed}{@render unused()}{/if}
			{#if link.deployNeeded && link.secretUsed && !link.secretChanged}
				<div
					class="flex flex-wrap items-center gap-3 rounded-lg border border-chip-info-line bg-chip-info px-4 py-3 text-[13px]"
				>
					<Rocket class="size-4 shrink-0 text-brand-blue" aria-hidden="true" />
					<p class="min-w-0 flex-1 basis-72">
						<b>{m.cloud_shop_deploy_title()}</b>
						{#if link.previousTokenUntil}
							{m.cloud_shop_deploy_prev({ date: formatDateTime(link.previousTokenUntil) })}
						{/if}
						{#if link.draftChanged}{m.cloud_shop_deploy_draft()}{/if}
					</p>
					{#if link.draftChanged}
						<a class="btn btn-primary btn-sm" href="/stacks/{link.stackId}">
							{m.cloud_shop_open_stack()}
						</a>
					{:else}
						<button
							type="button"
							class="btn btn-primary btn-sm"
							disabled={busy}
							onclick={openDeploy}
						>
							{m.cloud_shop_deploy()}
						</button>
					{/if}
				</div>
			{/if}
		{/if}
	{:else if link.stacks?.length}
		<div class="flex flex-wrap items-end gap-2.5">
			<label class="flex min-w-0 flex-1 basis-64 flex-col gap-1.5 text-sm sm:max-w-md">
				<span class="font-medium">{m.cloud_shop_stack()}</span>
				<select class="input" bind:value={stackId}>
					<option value="" disabled>{m.cloud_shop_choose()}</option>
					{#each link.stacks as s (s.id)}
						<option value={s.id}>
							{s.suggested
								? m.cloud_shop_stack_option({ stack: s.name, host: s.environmentName })
								: m.cloud_shop_stack_option_tenant({
										stack: s.name,
										host: s.environmentName,
										tenant: s.tenantName
									})}
						</option>
					{/each}
				</select>
			</label>
			<button
				type="button"
				class="btn btn-primary"
				disabled={busy || !stackId}
				onclick={() => run('connect')}
			>
				<Link2 class="size-4" aria-hidden="true" />{m.cloud_shop_connect()}
			</button>
		</div>
		{#if chosen && !chosen.secretUsed}{@render unused()}{/if}
	{:else}
		<p class="text-[13px] text-ink-muted">{m.cloud_shop_no_stacks()}</p>
	{/if}
</section>

<ConfirmDialog
	bind:open={disconnectOpen}
	title={m.cloud_shop_dis_title()}
	description={m.cloud_shop_dis_text()}
	confirmLabel={m.cloud_shop_dis_do()}
	danger
	{busy}
	onconfirm={() => run('disconnect')}
/>

<Modal
	bind:open={passwordOpen}
	title={m.cloud_shop_pw_title()}
	description={m.cloud_shop_pw_text()}
	size="sm"
>
	<form id="{id}-pw" class="flex flex-col gap-4" onsubmit={confirmPassword} novalidate>
		{#if passwordFailure}<Notice kind="error">{passwordFailure}</Notice>{/if}
		<Field
			label={m.field_password()}
			type="password"
			autocomplete="current-password"
			bind:value={password}
		/>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (passwordOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{id}-pw" class="btn btn-primary" disabled={busy || !password}>
			{m.cloud_shop_confirm()}
		</button>
	{/snippet}
</Modal>

{#if stack}
	<StackDeployDialog
		bind:open={deployOpen}
		{stack}
		dirty={false}
		{busy}
		onsave={async () => true}
		onstarted={() => {
			toasts.success(m.cloud_shop_deploying({ stack: stack?.name ?? '' }));
			setTimeout(() => onchange(), 4000);
		}}
	/>
{/if}
