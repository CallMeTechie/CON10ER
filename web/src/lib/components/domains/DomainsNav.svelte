<script lang="ts">
	import { page } from '$app/state';
	import { m } from '#lib/i18n.ts';

	const items = [
		{ href: '/domains', label: m.px_tab_overview },
		{ href: '/domains/dns', label: m.px_tab_dns },
		{ href: '/domains/proxy', label: m.px_tab_proxy }
	];
</script>

<nav aria-label={m.px_tabs_label()} class="flex flex-wrap gap-1 border-b border-line">
	{#each items as i (i.href)}
		{@const current = page.url.pathname === i.href}
		<a
			href={i.href}
			aria-current={current ? 'page' : undefined}
			class="px-3.5 py-2.5 text-sm {current
				? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
				: 'font-medium text-ink-muted hover:text-ink'}"
		>
			{i.label()}
		</a>
	{/each}
</nav>
