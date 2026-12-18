<script lang="ts">
	import { ChevronsUpDown } from '@lucide/svelte';
	import TenantBadge from './TenantBadge.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { isPlatformAdmin, meTenant, switchTenant } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * "Mandant" at the top of the sidebar (SidebarV4). Platform administrators switch the
	 * active tenant here, including the platform view "Alle Mandanten"; everybody else
	 * sees the tenant they work in.
	 */
	let { onnavigate }: { onnavigate?: () => void } = $props();

	const t = $derived(meTenant());
	const platform = $derived(isPlatformAdmin());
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
					<span class="text-[10.5px] tracking-[0.06em] text-nav-muted uppercase">
						{m.ten_label()}
					</span>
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
		{:else}
			<div
				class="flex w-full items-center gap-2.5 rounded-[10px] border border-nav-accent-line bg-[#1a2b4a] px-2.5 py-2 text-[13px] font-medium text-brand-light"
			>
				<TenantBadge id={t.activeId} {name} />
				<span class="flex min-w-0 flex-1 flex-col gap-px">
					<span class="text-[10.5px] tracking-[0.06em] text-nav-muted uppercase">
						{m.ten_label()}
					</span>
					<span class="truncate">{name}</span>
				</span>
			</div>
		{/if}
	</div>
{/if}
