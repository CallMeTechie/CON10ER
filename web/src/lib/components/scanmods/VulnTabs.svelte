<script lang="ts">
	import { Lock } from '@lucide/svelte';
	import type { ScanModuleInfo } from '#lib/api/client.ts';
	import { MODULE_TABS, moduleShort, vulnTabHref } from '#lib/scanmods.ts';
	import { m } from '#lib/i18n.ts';

	/** Tabs of the vulnerability page; locked modules lead to their locked page. */
	let {
		active,
		modules,
		counts = {}
	}: {
		active: string;
		modules: ScanModuleInfo[] | undefined;
		/** Number per tab; a leading "!" draws it red. */
		counts?: Record<string, string | undefined>;
	} = $props();

	const info = (k: string) => modules?.find((x) => x.key === k);
	// Modules the operator does not offer are not tabs for a tenant (only in settings).
	const tabs = $derived(
		MODULE_TABS.filter((k) => {
			const i = info(k);
			return !i || i.included || i.licensed || i.reason !== 'no_access';
		}).filter((k) => {
			const i = info(k);
			return !i || i.reason !== 'no_access';
		})
	);
	const locked = (k: string) => {
		const i = info(k);
		return (
			!!i && !i.included && !i.usable && i.reason !== 'quota_empty' && i.reason !== 'cap_reached'
		);
	};
</script>

<nav
	aria-label={m.sm_tabs_label()}
	class="-mt-1 flex items-stretch gap-0.5 overflow-x-auto border-b border-line"
>
	<a
		href={vulnTabHref('overview')}
		aria-current={active === 'overview' ? 'page' : undefined}
		class="px-3.5 py-2.5 text-sm whitespace-nowrap {active === 'overview'
			? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
			: 'font-medium text-ink-muted hover:text-ink'}"
	>
		{m.sm_tab_overview()}
	</a>
	{#each tabs as k (k)}
		{@const n = counts[k]}
		<a
			href={vulnTabHref(k)}
			aria-current={active === k ? 'page' : undefined}
			class="inline-flex items-center gap-[7px] px-3.5 py-2.5 text-sm whitespace-nowrap {active ===
			k
				? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
				: locked(k)
					? 'font-medium text-[#98a2b3] hover:text-ink-muted'
					: 'font-medium text-ink-muted hover:text-ink'}"
		>
			{moduleShort(k)}
			{#if n && !locked(k)}
				<span
					class="rounded-full px-[7px] py-px text-[11px] font-bold {n.startsWith('!')
						? 'bg-danger-strong text-white'
						: 'bg-chip-neutral text-ink-muted'}"
				>
					{n.replace('!', '')}
				</span>
			{/if}
			{#if locked(k)}
				<Lock class="size-[13px] text-[#98a2b3]" strokeWidth={2.2} aria-label={m.sm_locked()} />
			{/if}
		</a>
	{/each}
	<span class="grow"></span>
	<a
		href={vulnTabHref('policies')}
		aria-current={active === 'policies' ? 'page' : undefined}
		class="px-3.5 py-2.5 text-sm whitespace-nowrap {active === 'policies'
			? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
			: 'font-medium text-ink-muted hover:text-ink'}"
	>
		{m.sm_tab_policies()}
	</a>
</nav>
