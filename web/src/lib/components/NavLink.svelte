<script lang="ts">
	import { page } from '$app/state';
	import type { NavItem } from '#lib';

	let { item }: { item: NavItem } = $props();

	const active = $derived(
		item.href === '/' ? page.url.pathname === '/' : page.url.pathname.startsWith(item.href)
	);
	const Icon = $derived(item.icon);
</script>

{#if item.milestone}
	<span
		class="flex cursor-not-allowed items-center gap-3 rounded-lg px-3 py-2 text-sm text-ink-muted/60"
		title="Kommt mit Meilenstein {item.milestone}"
		aria-disabled="true"
	>
		<Icon class="size-4" aria-hidden="true" />
		<span class="flex-1">{item.label}</span>
		<span class="rounded border border-line px-1.5 text-[10px] font-medium">{item.milestone}</span>
	</span>
{:else}
	<a
		href={item.href}
		class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-colors
			{active
			? 'bg-brand-blue text-white shadow-[inset_3px_0_0_var(--color-brand-cyan)]'
			: 'text-ink-muted hover:bg-surface-overlay hover:text-ink'}"
		aria-current={active ? 'page' : undefined}
	>
		<Icon class="size-4" aria-hidden="true" />
		<span>{item.label}</span>
	</a>
{/if}
