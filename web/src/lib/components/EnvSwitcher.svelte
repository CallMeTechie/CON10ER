<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Check, ChevronDown, Server } from '@lucide/svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import { envStatusLabel } from '#lib/environments.ts';
	import { environmentSelection, isEnvPage, shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { onnavigate }: { onnavigate?: () => void } = $props();

	const envs = $derived(shellData.environments ?? []);
	const current = $derived(envs.find((e) => e.id === environmentSelection.id));
	const value = $derived(
		current ? current.name : m.shell_env_all_count({ count: shellData.environments?.length ?? 0 })
	);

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
			label: m.shell_env_all_count({ count: envs.length }),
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
		</span>
		<ChevronDown class="size-4 shrink-0 text-nav-muted" />
	{/snippet}
</Menu>
