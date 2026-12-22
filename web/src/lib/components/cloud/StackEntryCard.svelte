<script lang="ts">
	import { ExternalLink, ShieldCheck, TriangleAlert } from '@lucide/svelte';
	import ConfirmDialog from '../ConfirmDialog.svelte';
	import { ApiFailure, api, call, errorMessage, type StackEntry } from '#lib/api/client.ts';
	import { cloudHeld } from '#lib/cloud.svelte.ts';
	import { canInEnvironment } from '#lib/git.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';
	import { stackHref } from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * The web address of a stack: opens the app as soon as it answers and leads through the first
	 * setup of apps that belong to whoever visits them first. `page` is the overview of a stack,
	 * `setup` shows only the first setup (start page, stacks outside CON10ER Cloud).
	 */
	let {
		stackId,
		stackName,
		environmentId,
		look = 'page',
		reload,
		ondomains,
		onedit,
		ondecided,
		link = false
	}: {
		stackId: string;
		stackName: string;
		environmentId: string;
		look?: 'page' | 'setup';
		/** Asked again whenever this changes (state of the stack, last operation). */
		reload?: unknown;
		ondomains?: () => void;
		onedit?: () => void;
		ondecided?: () => void;
		/** Leads to the stack (from other pages). */
		link?: boolean;
	} = $props();
	const id = $props.id();

	let entry = $state<StackEntry | undefined>();
	let failure = $state('');
	let deciding = $state(false);
	let openAsk = $state(false);

	const name = $derived(entry?.appName || stackName);
	const ready = $derived(entry?.state === 'ready');
	const pending = $derived(entry?.setup === 'pending');
	const canDecide = $derived(canInEnvironment('proxy:manage', environmentId) && !cloudHeld());
	const shown = $derived(look === 'page' || pending);

	$effect(() => {
		void reload;
		const path = { stackId };
		let gone = false;
		let timer: ReturnType<typeof setTimeout> | undefined;
		async function ask() {
			let wait = 3000;
			if (document.visibilityState === 'visible') {
				try {
					const e = await call(api.GET('/stacks/{stackId}/entry', { params: { path } }));
					if (gone) return;
					entry = e;
					failure = '';
					// Waiting for the app is worth asking often, the rest changes with the stack.
					if (e.state !== 'starting' && e.state !== 'certificate') wait = 30_000;
				} catch (err) {
					if (gone) return;
					failure = errorMessage(err);
					if (err instanceof ApiFailure && err.status < 500) return;
					wait = 15_000;
				}
			}
			if (!gone) timer = setTimeout(ask, wait);
		}
		void ask();
		return () => {
			gone = true;
			clearTimeout(timer);
		};
	});

	async function decide(open: boolean) {
		openAsk = false;
		deciding = true;
		try {
			entry = await call(
				api.POST('/stacks/{stackId}/entry/setup', {
					params: { path: { stackId } },
					body: { open }
				})
			);
			toasts.success(open ? m.appsetup_opened({ name }) : m.appsetup_kept({ name }));
			ondecided?.();
		} catch (err) {
			toasts.error(m.appsetup_failed({ name }), errorMessage(err));
		} finally {
			deciding = false;
		}
	}

	const address = $derived(entry?.url?.replace(/^https?:\/\//, '') ?? '');
	const line = $derived.by(() => {
		switch (entry?.state) {
			case 'starting':
				return m.entry_starting_text();
			case 'certificate':
				return m.entry_certificate_text();
			case 'stopped':
				return m.entry_stopped_text();
			case 'none':
				return m.entry_none_text();
			default:
				return '';
		}
	});
</script>

{#if entry && shown}
	<section
		class="card flex flex-col gap-4 p-5 sm:p-6 {pending ? 'border-status-warning' : ''}"
		aria-labelledby="{id}-h"
		data-testid="stack-entry"
	>
		<div class="flex flex-wrap items-center justify-between gap-x-6 gap-y-3.5">
			<div class="min-w-0">
				<h2 id="{id}-h" class="font-display text-lg leading-snug font-bold break-words">
					{#if ready}
						{m.entry_ready({ name })}
					{:else if entry.state === 'starting' || entry.state === 'certificate'}
						{m.entry_starting({ name })}
					{:else if entry.state === 'stopped'}
						{m.entry_stopped({ name })}
					{:else}
						{m.entry_none({ name })}
					{/if}
				</h2>
				<p class="mt-0.5 text-sm break-all text-ink-muted" role="status">
					{#if ready && entry.url}
						<a
							href={entry.url}
							target="_blank"
							rel="noopener"
							class="text-brand-blue hover:underline"
						>
							{address}
						</a>
					{:else}
						{address}
					{/if}
				</p>
				{#if line}<p class="mt-1 text-[13px] text-ink-muted">{line}</p>{/if}
			</div>
			{#if ready && entry.url}
				<a
					href={entry.url}
					target="_blank"
					rel="noopener"
					class="btn btn-primary h-12 px-6 text-base max-sm:w-full"
				>
					<ExternalLink class="size-[18px]" aria-hidden="true" />{m.entry_open()}
					<span class="sr-only">: {name}</span>
				</a>
			{:else if entry.state === 'starting' || entry.state === 'certificate'}
				<span
					class="btn btn-secondary pointer-events-none h-12 px-6 text-base text-ink-muted max-sm:w-full"
				>
					<span class="size-2.5 animate-pulse rounded-full bg-brand-cyan" aria-hidden="true"
					></span>{m.entry_wait()}
				</span>
			{:else if entry.state === 'none' && ondomains}
				<button type="button" class="btn btn-primary max-sm:w-full" onclick={ondomains}>
					{m.entry_add_address()}
				</button>
			{/if}
		</div>

		{#if pending}
			<div class="flex gap-3 rounded-lg border border-status-warning/50 bg-chip-warn px-4 py-3.5">
				<TriangleAlert class="mt-0.5 size-4 shrink-0 text-warning-ink" aria-hidden="true" />
				<div class="flex min-w-0 flex-col gap-2 text-sm text-ink">
					<p class="font-semibold">
						{entry.firstLogin ? m.appsetup_title_login({ name }) : m.appsetup_title({ name })}
					</p>
					<p>{entry.firstLogin ? m.appsetup_text_login({ name }) : m.appsetup_text({ name })}</p>
					{#if entry.firstLogin}
						<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-[13px]">
							<dt>{m.appsetup_user()}</dt>
							<dd class="font-mono break-all select-all">{entry.firstLogin.user}</dd>
							<dt>{m.appsetup_password()}</dt>
							<dd class="font-mono break-all select-all">{entry.firstLogin.password}</dd>
						</dl>
					{/if}
					{#if entry.state === 'starting'}
						<!-- Nothing to set up yet. -->
					{:else if canDecide}
						<p>{m.appsetup_after()}</p>
						<div class="flex flex-wrap gap-2 pt-0.5">
							<button
								type="button"
								class="btn btn-secondary btn-sm text-ink"
								disabled={deciding}
								onclick={() => (openAsk = true)}
							>
								{m.appsetup_open()}
							</button>
							<button
								type="button"
								class="btn btn-ghost btn-sm text-ink"
								disabled={deciding}
								onclick={() => decide(false)}
							>
								{m.appsetup_keep()}
							</button>
						</div>
					{:else}
						<p>{m.appsetup_not_you()}</p>
					{/if}
					<a
						href={handbookHref('erste-schritte/cloud#ersteinrichtung')}
						class="self-start text-[13px] font-semibold text-brand-blue underline"
					>
						{m.appsetup_more()}
					</a>
				</div>
			</div>
		{:else if entry.setup === 'kept' && entry.protected}
			<div class="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm text-ink-muted">
				<ShieldCheck class="size-4 shrink-0 text-success-ink" aria-hidden="true" />
				<span class="min-w-0 flex-1">{m.appsetup_is_kept()}</span>
				{#if canDecide}
					<button
						type="button"
						class="btn btn-secondary btn-sm text-ink"
						disabled={deciding}
						onclick={() => (openAsk = true)}
					>
						{m.appsetup_open_now()}
					</button>
				{/if}
			</div>
		{:else if entry.protected}
			<p class="flex items-center gap-2 text-sm text-ink-muted">
				<ShieldCheck class="size-4 shrink-0 text-success-ink" aria-hidden="true" />
				{m.entry_protected()}
			</p>
		{/if}

		{#if look === 'page'}
			{#if ondomains || onedit}
				<div class="flex flex-wrap gap-x-5 gap-y-1.5 border-t border-line pt-3.5 text-[13px]">
					{#if ondomains && entry.url}
						<button
							type="button"
							class="font-semibold text-brand-blue hover:underline"
							onclick={ondomains}
						>
							{m.entry_change_address()}
						</button>
					{/if}
					{#if onedit}
						<button
							type="button"
							class="font-semibold text-brand-blue hover:underline"
							onclick={onedit}
						>
							{m.entry_edit()}
						</button>
					{/if}
				</div>
			{/if}
		{:else if link}
			<a
				href={stackHref(stackId)}
				class="self-start text-[13px] font-semibold text-brand-blue hover:underline"
			>
				{m.cloud_notice_open()}
			</a>
		{/if}
	</section>

	<ConfirmDialog
		bind:open={openAsk}
		title={m.appsetup_ask_title({ name })}
		description={entry.firstLogin
			? m.appsetup_ask_text_login({ name })
			: m.appsetup_ask_text({ name })}
		confirmLabel={m.appsetup_open_now()}
		onconfirm={() => decide(true)}
	/>
{:else if failure && look === 'page'}
	<p class="text-sm text-ink-muted" role="status">{failure}</p>
{/if}
