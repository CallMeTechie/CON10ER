<script lang="ts">
	import { page } from '$app/state';
	import { shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const items = $derived([
		// CON10ER Cloud alone has no host figures.
		...(shellData.cloudOnly ? [] : [{ href: '/monitoring', label: m.mon_tab_hosts }]),
		{ href: '/monitoring/uptime', label: m.mon_tab_uptime },
		{ href: '/monitoring/alerts', label: m.mon_tab_alerts },
		{ href: '/monitoring/status-pages', label: m.mon_tab_status }
	]);
</script>

<nav aria-label={m.mon_tabs_label()} class="flex flex-wrap gap-1 border-b border-line">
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
