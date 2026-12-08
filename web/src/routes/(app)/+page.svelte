<script lang="ts">
	import { Container, Layers, ScrollText, Settings, ArrowRight } from '@lucide/svelte';
	import EnvironmentCard from '#lib/components/EnvironmentCard.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage, type Environment, type SystemInfo } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { useHostStats } from '#lib/hoststats.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_dashboard() }]);

	let environments = $state<Environment[] | undefined>();
	let info = $state<SystemInfo | undefined>();
	let failure = $state('');
	/** Managed stacks per host (only with stack:read; cheap: one list per online host). */
	let stackCounts = $state<Record<string, number>>({});

	async function load() {
		try {
			const [envs, sys] = await Promise.all([
				call(api.GET('/environments')),
				call(api.GET('/system/info')).catch(() => undefined)
			]);
			environments = envs;
			info = sys;
			failure = '';
			if (session.can('stack:read')) {
				const online = envs.filter((e) => e.status === 'online');
				const counts = await Promise.all(
					online.map((e) =>
						call(api.GET('/environments/{envId}/stacks', { params: { path: { envId: e.id } } }))
							.then((list) => list.filter((s) => s.managed).length)
							.catch(() => undefined)
					)
				);
				const next: Record<string, number> = {};
				online.forEach((e, i) => {
					if (counts[i] !== undefined) next[e.id] = counts[i];
				});
				stackCounts = next;
			}
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	usePolling(load, 15_000);

	// Host statistics are cheap (one sample per host) and refresh more often than the list.
	const hostStats = useHostStats(() =>
		(environments ?? []).filter((e) => e.status === 'online').map((e) => e.id)
	);
	let statsPrimed = false;
	$effect(() => {
		if (environments && !statsPrimed) {
			statsPrimed = true;
			void hostStats.refresh();
		}
	});

	const totals = $derived.by(() => {
		const t = { total: 0, running: 0, online: 0 };
		for (const e of environments ?? []) {
			t.total += e.containers?.total ?? 0;
			t.running += e.containers?.running ?? 0;
			if (e.status === 'online') t.online++;
		}
		return t;
	});

	const greeting = $derived.by(() => {
		const h = new Date().getHours();
		const name = session.user?.displayName || session.user?.username || '';
		if (h < 11) return m.dashboard_greeting_morning({ name });
		if (h < 18) return m.dashboard_greeting_day({ name });
		return m.dashboard_greeting_evening({ name });
	});

	const links = $derived(
		[
			{
				href: '/containers',
				label: m.nav_containers(),
				hint: m.dashboard_link_containers_hint(),
				icon: Container,
				show: session.can('container:read')
			},
			{
				href: '/stacks',
				label: m.nav_stacks(),
				hint: m.dashboard_link_stacks_hint(),
				icon: Layers,
				show: session.can('stack:read')
			},
			{
				href: '/audit',
				label: m.nav_audit(),
				hint: m.dashboard_link_audit_hint(),
				icon: ScrollText,
				show: session.can('audit:read')
			},
			{
				href: '/settings',
				label: m.nav_settings(),
				hint: m.dashboard_link_settings_hint(),
				icon: Settings,
				show: true
			}
		].filter((l) => l.show)
	);
</script>

<svelte:head><title>{m.nav_dashboard()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-8">
	<PageHeader
		title={greeting}
		subtitle={environments
			? m.dashboard_summary({
					hosts: environments.length,
					online: totals.online,
					containers: totals.total,
					running: totals.running
				})
			: undefined}
	/>

	{#if failure}
		<Notice kind="error" title={m.dashboard_load_failed()}>{failure}</Notice>
	{/if}

	<section aria-labelledby="hosts-heading" class="flex flex-col gap-4">
		<h2 id="hosts-heading" class="font-display text-lg font-semibold">{m.dashboard_hosts()}</h2>
		{#if !environments && !failure}
			<Spinner label={m.common_loading()} />
		{:else if environments && environments.length === 0}
			<div class="card p-6 text-sm text-ink-muted">{m.dashboard_no_hosts()}</div>
		{:else if environments}
			<div class="grid gap-4 xl:grid-cols-2">
				{#each environments as env (env.id)}
					<EnvironmentCard
						{env}
						stats={hostStats.state.stats[env.id]}
						statsFailed={hostStats.state.failed[env.id]}
						stacks={stackCounts[env.id]}
					/>
				{/each}
			</div>
		{/if}
	</section>

	<section aria-labelledby="links-heading" class="flex flex-col gap-4">
		<h2 id="links-heading" class="font-display text-lg font-semibold">
			{m.dashboard_quick_links()}
		</h2>
		<ul class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
			{#each links as link (link.href)}
				<li>
					<a
						href={link.href}
						class="card group flex items-center gap-4 p-5 transition-colors hover:border-select-line"
					>
						<span class="grid size-10 place-items-center rounded-lg bg-select text-brand-blue">
							<link.icon class="size-5" aria-hidden="true" />
						</span>
						<span class="min-w-0 flex-1">
							<span class="block font-semibold">{link.label}</span>
							<span class="block text-sm text-ink-muted">{link.hint}</span>
						</span>
						<ArrowRight
							class="size-4 text-ink-faint transition-transform group-hover:translate-x-0.5"
							aria-hidden="true"
						/>
					</a>
				</li>
			{/each}
		</ul>
	</section>

	{#if info}
		<p class="text-xs text-ink-faint">
			{m.dashboard_server_version({ version: info.version, commit: info.commit.slice(0, 7) })}
		</p>
	{/if}
</div>
