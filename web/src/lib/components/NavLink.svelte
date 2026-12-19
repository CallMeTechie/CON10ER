<script lang="ts">
	import { page } from '$app/state';
	import type { NavItem } from '#lib/nav.ts';
	import { m } from '#lib/i18n.ts';

	let {
		item,
		onnavigate,
		dimmed = false
	}: {
		item: NavItem;
		onnavigate?: () => void;
		/** Not available for the chosen runtime (Swarm, Kubernetes): half transparent with "nur Docker". */
		dimmed?: boolean;
	} = $props();

	const active = $derived(
		item.href === '/'
			? page.url.pathname === '/'
			: [item.href, ...(item.match ?? [])].some((h) => page.url.pathname.startsWith(h))
	);
	const Icon = $derived(item.icon);
	const count = $derived(item.count?.());
	const alert = $derived(item.alert?.() ?? 0);
	const dot = $derived(item.dot?.() ?? false);

	// The sidebar scrolls on low screens: keep the entry of the open page in view.
	let link: HTMLAnchorElement | undefined = $state();
	$effect(() => {
		if (active && link) link.scrollIntoView({ block: 'nearest' });
	});
</script>

{#if item.milestone}
	<span
		class="flex cursor-not-allowed items-center gap-3 rounded-lg px-3 py-[9px] text-sm leading-[18px] font-medium text-nav-muted/70"
		title={m.nav_soon_title({ milestone: item.milestone })}
		aria-disabled="true"
	>
		<Icon class="size-[18px] shrink-0" strokeWidth={1.8} />
		<span class="flex-1">{item.label()}</span>
		<span class="rounded border border-nav-line px-1.5 text-[10px] font-medium">
			{m.nav_soon()}<span class="sr-only">, {item.milestone}</span>
		</span>
	</span>
{:else}
	<a
		bind:this={link}
		href={item.href}
		class="flex shrink-0 scroll-mb-6 items-center gap-3 rounded-lg px-3 py-[9px] text-sm leading-[18px] font-medium transition-colors [@media(max-height:960px)]:py-[7px]
			{dimmed ? 'opacity-50' : ''}
			{active
			? 'bg-brand-blue text-white shadow-[inset_3px_0_0_var(--color-brand-cyan)]'
			: 'text-nav-ink hover:bg-nav-raised hover:text-white'}"
		aria-current={active ? 'page' : undefined}
		onclick={onnavigate}
	>
		<Icon class="size-[18px] shrink-0" strokeWidth={1.8} />
		<span class="min-w-0 flex-1 {dimmed ? 'whitespace-nowrap' : 'truncate'}">{item.label()}</span>
		{#if dimmed}
			<span class="-mr-2.5 text-[11px] whitespace-nowrap text-nav-muted">
				{m.swarm_nav_docker_only()}
			</span>
		{:else if alert > 0}
			<span
				class="rounded-full bg-danger-strong px-[7px] py-px text-[11px] leading-4 font-semibold text-white"
			>
				<span aria-hidden="true">{alert > 99 ? '99+' : alert}</span>
				<span class="sr-only">{item.alertLabel?.(alert) ?? alert}</span>
			</span>
		{:else if count !== undefined}
			{@const title = item.countTitle?.()}
			<span class="text-xs text-nav-muted" {title}>
				{count}{#if title}<span class="sr-only">, {title}</span>{/if}
			</span>
		{:else if item.kbd}
			<kbd
				class="rounded border px-1.5 font-mono text-[10px] leading-4 {active
					? 'border-white/40 text-white/80'
					: 'border-nav-line text-nav-muted'}"
				title={m.hb_nav_kbd()}
			>
				{item.kbd}
			</kbd>
		{/if}
		{#if dot}
			<span
				class="size-2 shrink-0 rounded-full {item.dotTone === 'danger'
					? 'bg-status-danger'
					: 'bg-status-warning'}"
				role="img"
				aria-label={item.dotLabel?.()}
			></span>
		{/if}
	</a>
{/if}
