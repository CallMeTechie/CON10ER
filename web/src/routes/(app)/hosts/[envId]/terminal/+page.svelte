<script lang="ts">
	import { TriangleAlert } from '@lucide/svelte';
	import HostTerminal from '#lib/components/HostTerminal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
	const env = $derived(data.env);
	const allowed = $derived(session.canEnv('host:shell', env.id));

	useBreadcrumbs(() => [
		{ label: m.nav_hosts(), href: '/hosts' },
		{ label: env.name, href: '/hosts' },
		{ label: m.host_terminal_title() }
	]);
</script>

<svelte:head><title>{m.host_terminal_title()} · {env.name} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.host_terminal_page_title({ name: env.name })}>
		<p class="mt-1.5 flex items-start gap-2 text-[15px] text-ink-muted">
			<TriangleAlert class="mt-0.5 size-4 shrink-0 text-warning-ink" aria-hidden="true" />
			{m.host_terminal_page_warning({ host: env.hostname ?? env.name })}
		</p>
	</PageHeader>

	{#if env.kind !== 'agent'}
		<Notice kind="info">{m.host_terminal_local()}</Notice>
	{:else if !env.hostShellEnabled}
		<Notice kind="warning" title={m.host_terminal_disabled_title()}>
			{m.host_terminal_disabled_text()}
		</Notice>
	{:else}
		{#if env.status !== 'online'}
			<Notice kind="warning">{m.host_terminal_offline({ name: env.name })}</Notice>
		{:else if env.hostShellAvailable === false}
			<Notice kind="warning">{m.host_terminal_agent_off()}</Notice>
		{/if}
		{#if !allowed}
			<Notice kind="info">{m.host_terminal_no_permission()}</Notice>
		{/if}
		<HostTerminal envId={env.id} name={env.name} />
	{/if}
</div>
