<script lang="ts">
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { page } from '$app/state';
	import { m } from '#lib/i18n.ts';
	import { ingress } from '#lib/ingress.svelte.ts';

	// The tab GateControl only while GateControl is the entrance or connected (M30).
	$effect(() => {
		void ingress.load();
	});
	const showGC = $derived(
		!ingress.value || ingress.value.mode === 'gatecontrol' || ingress.value.gatecontrolConnected
	);
	const items = $derived([
		{ href: '/domains', label: m.px_tab_overview },
		{ href: '/domains/dns', label: m.px_tab_dns },
		// The entrance belongs to the operator of CON10ER Cloud.
		...(meCloud() ? [] : [{ href: '/domains/ingress', label: m.edge_tab_ingress }]),
		...(showGC ? [{ href: '/domains/gatecontrol', label: m.gc_tab }] : []),
		{ href: '/domains/route-login', label: m.edge_tab_route_login }
	]);
</script>

<nav aria-label={m.px_tabs_label()} class="flex flex-wrap gap-1 border-b border-line">
	{#each items as i (i.href)}
		{@const current =
			page.url.pathname === i.href ||
			(i.href !== '/domains' && page.url.pathname.startsWith(i.href + '/'))}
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
