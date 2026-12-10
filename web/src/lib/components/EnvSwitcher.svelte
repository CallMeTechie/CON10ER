<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Check, ChevronDown, Server } from '@lucide/svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import { envStatusLabel } from '#lib/environments.ts';
	import { filterSummary } from '#lib/hostlabels.ts';
	import { environmentSelection, hostFilter, isEnvPage, shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { onnavigate }: { onnavigate?: () => void } = $props();

	const allEnvs = $derived(shellData.environments ?? []);
	// "auch in der Seitenleiste" on the hosts page: only hosts matching the label filter.
	const filtered = $derived(hostFilter.sidebarActive);
	const envs = $derived(filtered ? allEnvs.filter((e) => hostFilter.matchesSidebar(e)) : allEnvs);
	const current = $derived(allEnvs.find((e) => e.id === environmentSelection.id));
	const allLabel = $derived(
		filtered
			? m.host2_sidebar_count({ shown: envs.length, total: allEnvs.length })
			: m.shell_env_all_count({ count: allEnvs.length })
	);
	const value = $derived(current ? current.name : allLabel);

	function pick(id: string) {
		if (id === environmentSelection.id) return;
		environmentSelection.set(id);
		const path = page.url.pathname;
		if (isEnvPage(path) || path === '/') {
			environmentSelection.version++;
			if (isEnvPage(path)) {
				const url = new URL(page.url.href);
				if (id) url.searchParams.set('env', id);
				else url.searchParams.delete('env');
				url.searchParams.delete('offset');
				void goto(url, { replace: true, reset: false });
			}
		}
		onnavigate?.();
	}

	const items: MenuEntry[] = $derived([
		{
			label: allLabel,
			icon: current ? Server : Check,
			onselect: () => pick('')
		},
		'separator',
		...envs.map((e) => ({
			label: e.status === 'online' ? e.name : `${e.name} (${envStatusLabel(e)})`,
			icon: e.id === current?.id ? Check : Server,
			onselect: () => pick(e.id)
		}))
	]);
</script>

<Menu
	label={m.shell_env_button({ name: value })}
	{items}
	align="start"
	dark
	triggerClass="mb-[18px] flex w-full items-center justify-between gap-2 rounded-[10px] border border-nav-line bg-nav-raised px-3 py-[11px] text-left text-[13px] font-medium text-brand-light hover:border-nav-accent-line"
>
	{#snippet trigger()}
		<span class="flex min-w-0 flex-col gap-0.5">
			<span class="text-[11px] leading-[14px] tracking-[0.06em] text-nav-muted uppercase">
				{m.shell_env_label()}
			</span>
			<span class="truncate leading-4">{value}</span>
			{#if filtered}
				<span class="truncate text-[11px] leading-[14px] text-nav-muted">
					{m.host2_sidebar_filter({ filter: filterSummary({ ...hostFilter.value(), text: '' }) })}
				</span>
			{/if}
		</span>
		<ChevronDown class="size-4 shrink-0 text-nav-muted" />
	{/snippet}
</Menu>
