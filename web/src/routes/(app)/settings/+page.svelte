<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import AccountPanel from '#lib/components/AccountPanel.svelte';
	import AssistantSettingsPanel from '#lib/components/AssistantSettingsPanel.svelte';
	import LoginSettingsPanel from '#lib/components/LoginSettingsPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import RegistryCredentialsPanel from '#lib/components/RegistryCredentialsPanel.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import UsersPanel from '#lib/components/UsersPanel.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const canManage = $derived(session.can('user:manage'));
	const canLogin = $derived(session.can('settings:manage'));
	const canAssistant = $derived(session.canAny(['assistant:manage', 'settings:manage']));
	const canRegistries = $derived(session.can('registry:manage'));
	const tabs: TabItem[] = $derived([
		...(canManage ? [{ id: 'users', label: m.settings_tab_users() }] : []),
		...(canLogin ? [{ id: 'login', label: m.idp_settings_tab() }] : []),
		{ id: 'account', label: m.settings_tab_account() },
		...(canAssistant ? [{ id: 'assistant', label: m.ai_settings_tab() }] : []),
		...(canRegistries ? [{ id: 'registries', label: m.scan2_registry_tab() }] : [])
	]);

	function allowed(t: string | null): boolean {
		return (
			t === 'account' ||
			(t === 'users' && session.can('user:manage')) ||
			(t === 'login' && session.can('settings:manage')) ||
			(t === 'assistant' && session.canAny(['assistant:manage', 'settings:manage'])) ||
			(t === 'registries' && session.can('registry:manage'))
		);
	}

	const requested = page.url.searchParams.get('tab');
	let tab = $state(
		allowed(requested) ? requested! : session.can('user:manage') ? 'users' : 'account'
	);

	useBreadcrumbs(() => [
		{ label: m.nav_settings(), href: '/settings' },
		{
			label:
				tab === 'users'
					? m.settings_tab_users()
					: tab === 'registries'
						? m.scan2_registry_tab()
						: tab === 'assistant'
							? m.ai_settings_tab()
							: tab === 'login'
								? m.idp_settings_tab()
								: m.settings_tab_account()
		}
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
		if (t && allowed(t)) tab = t;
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
	{:else if tab === 'assistant' && canAssistant}
		{@const ids = tabIds('settings', 'assistant')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<AssistantSettingsPanel />
		</div>
	{:else if tab === 'registries' && canRegistries}
		{@const ids = tabIds('settings', 'registries')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<RegistryCredentialsPanel />
		</div>
	{:else if tab === 'login' && canLogin}
		{@const ids = tabIds('settings', 'login')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<LoginSettingsPanel />
		</div>
	{:else}
		{@const ids = tabIds('settings', 'account')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<AccountPanel />
		</div>
	{/if}
</div>
