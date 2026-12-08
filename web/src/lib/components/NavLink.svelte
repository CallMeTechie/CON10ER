<script lang="ts">
	import { page } from '$app/state';
	import type { NavItem } from '#lib/nav.ts';
	import { m } from '#lib/i18n.ts';

	let { item, onnavigate }: { item: NavItem; onnavigate?: () => void } = $props();

	const active = $derived(
		item.href === '/' ? page.url.pathname === '/' : page.url.pathname.startsWith(item.href)
	);
	const Icon = $derived(item.icon);
</script>

{#if item.milestone}
	<span
		class="flex cursor-not-allowed items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium text-nav-muted/70"
		title={m.nav_soon_title({ milestone: item.milestone })}
		aria-disabled="true"
	>
		<Icon class="size-[18px]" aria-hidden="true" />
		<span class="flex-1">{item.label()}</span>
		<span class="rounded border border-nav-line px-1.5 text-[10px] font-medium">
			{m.nav_soon()}<span class="sr-only">, {item.milestone}</span>
		</span>
	</span>
{:else}
	<a
		href={item.href}
		class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-colors
			{active
			? 'bg-brand-blue text-white shadow-[inset_3px_0_0_var(--color-brand-cyan)]'
			: 'text-nav-ink hover:bg-nav-raised hover:text-white'}"
		aria-current={active ? 'page' : undefined}
		onclick={onnavigate}
	>
		<Icon class="size-[18px]" aria-hidden="true" />
		<span>{item.label()}</span>
	</a>
{/if}
