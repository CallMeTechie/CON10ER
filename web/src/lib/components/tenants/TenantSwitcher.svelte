<script lang="ts">
	import { Check, ChevronsUpDown, Lock } from '@lucide/svelte';
	import TenantBadge from './TenantBadge.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { planShort } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { isPlatformAdmin, meTenant, switchTenant } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { LEVELS } from '#lib/settings-nav.ts';
	import { viewLevel } from '#lib/viewas.svelte.ts';

	/**
	 * "Mandant" at the top of the sidebar (SidebarV4). Platform administrators switch the
	 * active tenant here, including the platform view "Alle Mandanten"; everybody else
	 * sees the tenant they work in.
	 */
	let { onnavigate }: { onnavigate?: () => void } = $props();

	const t = $derived(meTenant());
	const view = $derived(session.view);
	// Provider administrators (and a provider view) switch within their provider's tree (0.6.0).
	const providerId = $derived(t?.providerId);
	const tree = $derived(providerId ? (t?.tenants ?? []) : []);
	const provider = $derived(tree.find((x) => x.id === providerId));
	const subs = $derived(tree.filter((x) => x.id !== providerId));
	const platform = $derived(isPlatformAdmin() && !view);
	// In any other borrowed view the tenant is fixed.
	const locked = $derived(!!view && !providerId);
	// "Cloud · Start" for tenants with a CON10ER Cloud subscription (0.11.0).
	const kind = $derived(
		t?.activeProvider
			? m.vb06_kind_provider()
			: t?.cloud
				? m.cloud_switch_kind({ plan: planShort(t.cloud.plan) })
				: m.ten_label()
	);
	const all = $derived(platform && t?.activeId === '');
	const name = $derived(all ? m.ten_all() : t?.activeName || m.ten_default_name());
	let open = $state(false);
	let root: HTMLDivElement | undefined = $state();
	const id = $props.id();

	async function pick(tenantId: string) {
		open = false;
		if (tenantId === t?.activeId) return;
		try {
			await switchTenant(tenantId);
			onnavigate?.();
		} catch (err) {
			toasts.error(m.ten_switch_failed(), errorMessage(err));
		}
	}

	function onWindowClick(e: MouseEvent) {
		if (open && root && !root.contains(e.target as Node)) open = false;
	}
	function onKey(e: KeyboardEvent) {
		if (open && e.key === 'Escape') {
			e.preventDefault();
			open = false;
			root?.querySelector<HTMLButtonElement>('button')?.focus();
		}
	}
</script>

<svelte:window onclick={onWindowClick} onkeydown={onKey} />

{#if t}
	<div class="relative mb-2" bind:this={root}>
		{#if platform}
			<button
				type="button"
				class="flex w-full items-center gap-2.5 rounded-[10px] border border-nav-accent-line bg-[#1a2b4a] px-2.5 py-2 text-left text-[13px] font-medium text-brand-light"
				aria-haspopup="listbox"
				aria-expanded={open}
				aria-controls="{id}-list"
				aria-label={m.ten_switch_label({ name })}
				onclick={() => (open = !open)}
			>
				<TenantBadge id={t.activeId} {name} {all} />
				<span class="flex min-w-0 flex-1 flex-col gap-px">
					<span class="text-[10.5px] tracking-[0.06em] text-nav-muted uppercase">{kind}</span>
					<span class="truncate">{name}</span>
				</span>
				<ChevronsUpDown class="size-4 shrink-0 text-nav-muted" aria-hidden="true" />
			</button>
			{#if open}
				<div
					id="{id}-list"
					role="listbox"
					aria-label={m.ten_choose()}
					class="absolute top-[calc(100%+4px)] left-0 z-30 flex w-[220px] flex-col gap-0.5 rounded-xl border border-line bg-white p-1.5 text-ink shadow-[0_16px_40px_rgba(16,24,40,.18)]"
				>
					<button
						type="button"
						role="option"
						aria-selected={all}
						class="flex items-center gap-2.5 rounded-lg px-2.5 py-2 text-left hover:bg-select {all
							? 'bg-select'
							: ''}"
						onclick={() => pick('')}
					>
						<TenantBadge id="" name="" all size="sm" />
						<span class="flex flex-col">
							<b class="text-[13px]">{m.ten_all()}</b>
							<span class="text-[11.5px] text-ink-muted">{m.ten_platform_view()}</span>
						</span>
					</button>
					{#each t.tenants ?? [] as x (x.id)}
						<button
							type="button"
							role="option"
							aria-selected={x.id === t.activeId}
							class="flex items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-[13px] hover:bg-select {x.id ===
							t.activeId
								? 'bg-select font-semibold'
								: ''}"
							onclick={() => pick(x.id)}
						>
							<TenantBadge id={x.id} name={x.name} size="sm" />
							<span class="truncate">{x.name}</span>
							{#if x.status === 'suspended'}
								<span class="ml-auto text-[11px] text-warning-ink">{m.ten_status_suspended()}</span>
							{/if}
						</button>
					{/each}
					<div class="mt-1 border-t border-line-soft px-2.5 pt-2 pb-1 text-[13px]">
						<a
							href="/settings/server/tenants"
							class="font-semibold text-brand-blue"
							onclick={() => {
								open = false;
								onnavigate?.();
							}}
						>
							{m.ten_manage()}
						</a>
					</div>
				</div>
			{/if}
		{:else if providerId}
			<button
				type="button"
				class="flex w-full items-center gap-2.5 rounded-[10px] border bg-[#1a2b4a] px-2.5 py-2 text-left text-[13px] font-medium text-brand-light {view
					? LEVELS[viewLevel(view)].frame
					: 'border-nav-accent-line'}"
				aria-haspopup="listbox"
				aria-expanded={open}
				aria-controls="{id}-list"
				aria-label={m.ten_switch_label({ name })}
				onclick={() => (open = !open)}
			>
				<TenantBadge id={t.activeId} {name} />
				<span class="flex min-w-0 flex-1 flex-col gap-px">
					<span class="text-[10.5px] tracking-[0.06em] text-nav-muted uppercase">{kind}</span>
					<span class="truncate">{name}</span>
				</span>
				{#if view}
					<Lock class="size-[15px] shrink-0 text-nav-muted" aria-label={m.vb06_locked()} />
				{:else}
					<ChevronsUpDown class="size-4 shrink-0 text-nav-muted" aria-hidden="true" />
				{/if}
			</button>
			{#if open}
				<div
					id="{id}-list"
					role="listbox"
					aria-label={m.ten_choose()}
					class="absolute top-[calc(100%+6px)] left-0 z-30 flex w-[322px] flex-col overflow-hidden rounded-xl border-2 border-lv-provider bg-white text-ink shadow-[0_16px_40px_rgba(16,24,40,.18)]"
				>
					<p
						class="px-3.5 pt-3 pb-2 text-[11px] font-bold tracking-[.06em] text-ink-muted uppercase"
					>
						{m.vb06_switch_within({ name: provider?.name ?? '' })}
					</p>
					{#if provider}
						<button
							type="button"
							role="option"
							aria-selected={provider.id === t.activeId}
							class="flex items-center gap-2.5 px-3.5 py-2 text-left hover:bg-select {provider.id ===
							t.activeId
								? 'bg-lv-provider-bg'
								: ''}"
							onclick={() => pick(provider.id)}
						>
							<span
								class="grid size-7 shrink-0 place-items-center rounded-[7px] bg-lv-provider text-[11px] font-bold text-white"
								aria-hidden="true"
							>
								{provider.name.slice(0, 2).toUpperCase()}
							</span>
							<span class="flex min-w-0 flex-1 flex-col">
								<b class="truncate text-[13px]">{provider.name}</b>
								<span class="text-[11.5px] text-ink-muted">{m.vb06_provider_overview()}</span>
							</span>
							{#if provider.id === t.activeId}<Check
									class="size-4 text-lv-provider"
									aria-hidden="true"
								/>{/if}
						</button>
					{/if}
					<p
						class="border-t border-line-soft px-3.5 pt-2.5 pb-1.5 text-[11px] font-bold tracking-[.06em] text-ink-muted uppercase"
					>
						{m.vb06_sub_tenants()}
					</p>
					{#each subs as x (x.id)}
						<button
							type="button"
							role="option"
							aria-selected={x.id === t.activeId}
							class="flex items-center gap-2.5 px-3.5 py-2 text-left text-[13px] font-semibold hover:bg-select {x.id ===
							t.activeId
								? 'bg-lv-provider-bg'
								: ''}"
							onclick={() => pick(x.id)}
						>
							<TenantBadge id={x.id} name={x.name} size="sm" />
							<span class="truncate">{x.name}</span>
							{#if x.status === 'suspended'}
								<span class="ml-auto text-[11px] text-warning-ink">{m.ten_status_suspended()}</span>
							{:else if x.id === t.activeId}
								<Check class="ml-auto size-4 text-lv-provider" aria-hidden="true" />
							{/if}
						</button>
					{:else}
						<p class="px-3.5 pb-2 text-[12.5px] text-ink-muted">{m.vb06_no_sub_tenants()}</p>
					{/each}
					<p
						class="mt-1 flex items-start gap-2 border-t border-line-soft bg-page px-3.5 py-2.5 text-[12px] text-ink-muted"
					>
						<Lock class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
						{m.vb06_switch_others_hidden({ name: provider?.name ?? '' })}
					</p>
				</div>
			{/if}
		{:else}
			<div
				class="flex w-full items-center gap-2.5 rounded-[10px] border bg-[#1a2b4a] px-2.5 py-2 text-[13px] font-medium text-brand-light {locked &&
				view
					? LEVELS[viewLevel(view)].frame
					: 'border-nav-accent-line'}"
			>
				<TenantBadge id={t.activeId} {name} />
				<span class="flex min-w-0 flex-1 flex-col gap-px">
					<span class="text-[10.5px] tracking-[0.06em] text-nav-muted uppercase">{kind}</span>
					<span class="truncate">{name}</span>
				</span>
				{#if locked}
					<Lock class="size-[15px] shrink-0 text-nav-muted" aria-label={m.vb06_locked()} />
				{/if}
			</div>
		{/if}
	</div>
{/if}
