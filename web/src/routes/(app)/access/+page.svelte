<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import AllTokensPanel from '#lib/components/AllTokensPanel.svelte';
	import BindingsPanel from '#lib/components/BindingsPanel.svelte';
	import GroupsPanel from '#lib/components/GroupsPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import RolesPanel from '#lib/components/RolesPanel.svelte';
	import ServiceAccountsPanel from '#lib/components/ServiceAccountsPanel.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	type Tab = 'roles' | 'groups' | 'bindings' | 'service-accounts' | 'tokens';

	const tabs = $derived.by(() => {
		const list: (TabItem & { id: Tab })[] = [];
		if (session.can('role:manage')) list.push({ id: 'roles', label: m.access_tab_roles() });
		if (session.can('user:manage')) list.push({ id: 'groups', label: m.access_tab_groups() });
		if (session.can('role:manage')) list.push({ id: 'bindings', label: m.access_tab_bindings() });
		if (session.can('token:manage')) {
			list.push({ id: 'service-accounts', label: m.access_tab_service_accounts() });
			list.push({ id: 'tokens', label: m.access_tab_tokens() });
		}
		return list;
	});

	function pick(requested: string | null): Tab {
		return (tabs.find((t) => t.id === requested) ?? tabs[0])?.id ?? 'roles';
	}

	let tab = $state<string>(pick(page.url.searchParams.get('tab')));
	const current = $derived(tabs.find((t) => t.id === tab));
	const ids = $derived(tabIds('access', tab));

	useBreadcrumbs(() => [
		{ label: m.nav_access(), href: '/access' },
		{ label: current?.label ?? '' }
	]);

	function onTab(id: string) {
		const url = new URL(page.url.href);
		url.searchParams.set('tab', id);
		void goto(url, { replace: true, shallow: true });
	}

	$effect(() => {
		const t = page.url.searchParams.get('tab');
		if (t && tabs.some((x) => x.id === t)) tab = t;
	});
</script>

<svelte:head><title>{m.nav_access()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.nav_access()} subtitle={m.access_subtitle()} />
	<Tabs
		items={tabs}
		bind:value={tab}
		prefix="access"
		label={m.access_sections()}
		onchange={onTab}
	/>

	<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
		{#if tab === 'roles'}
			<RolesPanel />
		{:else if tab === 'groups'}
			<GroupsPanel />
		{:else if tab === 'bindings'}
			<BindingsPanel />
		{:else if tab === 'service-accounts'}
			<ServiceAccountsPanel />
		{:else if tab === 'tokens'}
			<AllTokensPanel />
		{/if}
	</div>
</div>
