<script lang="ts">
	import { Bell } from '@lucide/svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import { api, call } from '#lib/api/client.ts';
	import {
		approvalHref,
		approvalSummary,
		levelLabel,
		type ApprovalRequest
	} from '#lib/approvals.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	usePolling(() => approvalSummary.refresh(), 20000);

	const id = $props.id();
	const count = $derived(approvalSummary.summary?.pendingForMe ?? 0);
	const mine = $derived(approvalSummary.summary?.myPending ?? 0);
	const label = $derived(count > 0 ? m.shell_bell_label({ count }) : m.shell_bell_label_none());
	const canSeeApprovals = $derived(
		session.canAny(['assistant:use', 'assistant:manage']) || canAnywhere('approval:decide')
	);

	let button: HTMLButtonElement | undefined = $state();
	let popup: HTMLDivElement | undefined = $state();
	let expanded = $state(false);
	let position = $state('');
	let items = $state<ApprovalRequest[] | undefined>();
	let failed = $state(false);

	async function load() {
		failed = false;
		try {
			const list = await call(
				api.GET('/approvals', { params: { query: { status: 'pending', limit: 50 } } })
			);
			items = list.filter((a) => a.canDecide);
		} catch {
			failed = true;
		}
		void approvalSummary.refresh();
	}

	function onBeforeToggle(e: ToggleEvent) {
		if (e.newState !== 'open' || !button) return;
		const r = button.getBoundingClientRect();
		position = `inset:auto;top:${r.bottom + 6}px;right:${Math.max(8, window.innerWidth - r.right)}px`;
		void load();
	}

	function onToggle(e: ToggleEvent) {
		expanded = e.newState === 'open';
		if (expanded) requestAnimationFrame(() => popup?.focus());
		else if (popup?.contains(document.activeElement)) button?.focus();
	}

	function close() {
		popup?.hidePopover();
	}

	$effect(() => {
		if (!expanded) return;
		window.addEventListener('resize', close);
		return () => window.removeEventListener('resize', close);
	});
</script>

<button
	bind:this={button}
	type="button"
	class="relative grid size-[38px] shrink-0 place-items-center rounded-lg border border-line bg-card text-ink-muted hover:bg-line-soft hover:text-ink"
	aria-label={label}
	title={label}
	aria-haspopup="dialog"
	aria-expanded={expanded}
	aria-controls="{id}-bell"
	popovertarget="{id}-bell"
	data-testid="notification-bell"
>
	<Bell class="size-[18px]" strokeWidth={1.8} />
	{#if count > 0}
		<span
			class="absolute top-[7px] right-2 size-3 rounded-full border-2 border-card bg-status-danger"
			aria-hidden="true"
		></span>
	{/if}
</button>

<div
	bind:this={popup}
	id="{id}-bell"
	popover="auto"
	role="dialog"
	aria-label={m.shell_bell_title()}
	tabindex="-1"
	class="fixed m-0 w-[360px] max-w-[calc(100vw-16px)] rounded-xl border border-line bg-card p-0 text-ink shadow-lg"
	style={position}
	onbeforetoggle={onBeforeToggle}
	ontoggle={onToggle}
>
	<div class="flex items-center justify-between border-b border-line px-4 py-3">
		<h2 class="text-sm font-semibold">{m.shell_bell_title()}</h2>
		{#if count > 0}
			<span
				class="rounded-full bg-danger-strong px-[7px] py-px text-[11px] leading-4 font-semibold text-white"
			>
				{count}
			</span>
		{/if}
	</div>
	<div class="max-h-[360px] overflow-y-auto p-1.5">
		{#if failed}
			<p class="px-3 py-4 text-sm text-danger-ink">{m.shell_bell_failed()}</p>
		{:else if !items}
			<div class="grid place-items-center py-6"><Spinner /></div>
		{:else if items.length === 0}
			<p class="px-3 py-4 text-sm text-ink-muted">{m.shell_bell_empty()}</p>
		{:else}
			<ul>
				{#each items.slice(0, 8) as a (a.id)}
					<li>
						<a
							href={approvalHref(a.id)}
							class="flex items-start gap-3 rounded-lg px-3 py-2.5 hover:bg-line-soft focus:bg-line-soft"
							onclick={close}
						>
							<span
								class="mt-1.5 size-2 shrink-0 rounded-full {a.level === 'critical'
									? 'bg-status-danger'
									: 'bg-status-warning'}"
								aria-hidden="true"
							></span>
							<span class="flex min-w-0 flex-1 flex-col gap-0.5">
								<span class="truncate text-sm font-medium">{a.title}</span>
								<span class="truncate text-xs text-ink-faint">
									{m.shell_bell_meta({ user: a.requestedBy, when: formatRelative(a.createdAt) })}
								</span>
							</span>
							{#if a.level === 'critical'}
								<StatusChip tone="error" label={levelLabel(a.level)} small />
							{/if}
						</a>
					</li>
				{/each}
			</ul>
		{/if}
	</div>
	{#if mine > 0 || canSeeApprovals}
		<div class="flex flex-col gap-1 border-t border-line px-4 py-3 text-sm">
			{#if mine > 0}
				<p class="text-xs text-ink-muted">{m.shell_bell_mine({ count: mine })}</p>
			{/if}
			{#if canSeeApprovals}
				<a href="/approvals" class="font-semibold text-brand-blue hover:underline" onclick={close}>
					{m.shell_bell_all()}
				</a>
			{/if}
		</div>
	{/if}
</div>
