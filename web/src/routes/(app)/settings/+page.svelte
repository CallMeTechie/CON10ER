<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import AccountPanel from '#lib/components/AccountPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import UsersPanel from '#lib/components/UsersPanel.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const canManage = $derived(session.can('user:manage'));
	const tabs: TabItem[] = $derived([
		...(canManage ? [{ id: 'users', label: m.settings_tab_users() }] : []),
		{ id: 'account', label: m.settings_tab_account() }
	]);

	const requested = page.url.searchParams.get('tab');
	let tab = $state(requested === 'account' || !session.can('user:manage') ? 'account' : 'users');

	useBreadcrumbs(() => [
		{ label: m.nav_settings(), href: '/settings' },
		{ label: tab === 'users' ? m.settings_tab_users() : m.settings_tab_account() }
	]);

	function onTab(id: string) {
		const url = new URL(page.url.href);
		url.searchParams.set('tab', id);
		url.hash = '';
		void goto(url, { replace: true, shallow: true });
	}

	// Follow links from the user menu (?tab=account#sessions) while already on this page.
	$effect(() => {
		const t = page.url.searchParams.get('tab');
		if (t === 'account' || (t === 'users' && canManage)) tab = t;
	});
</script>

<svelte:head><title>{m.nav_settings()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.nav_settings()} />
	<Tabs
		items={tabs}
		bind:value={tab}
		prefix="settings"
		label={m.settings_sections()}
		onchange={onTab}
	/>

	{#if tab === 'users' && canManage}
		{@const ids = tabIds('settings', 'users')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<UsersPanel />
		</div>
	{:else}
		{@const ids = tabIds('settings', 'account')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<AccountPanel />
		</div>
	{/if}
</div>
