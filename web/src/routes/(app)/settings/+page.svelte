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
	import ServerTlsPanel from '#lib/components/ServerTlsPanel.svelte';
	import UpdatesPanel from '#lib/components/UpdatesPanel.svelte';
	import FourEyesPanel from '#lib/components/tenants/FourEyesPanel.svelte';
	import NetworkPanel from '#lib/components/tenants/NetworkPanel.svelte';
	import UserProfilePanel from '#lib/components/tenants/UserProfilePanel.svelte';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import LicensePanel from '#lib/components/license/LicensePanel.svelte';
	import { updateHint } from '#lib/sysupdate.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const canManage = $derived(session.can('user:manage'));
	const canLogin = $derived(session.can('settings:manage'));
	const canAssistant = $derived(session.canAny(['assistant:manage', 'settings:manage']));
	const canRegistries = $derived(session.can('registry:manage'));
	const canUpdates = $derived(session.can('system:update'));
	const tabs: TabItem[] = $derived([
		...(canManage ? [{ id: 'users', label: m.settings_tab_users() }] : []),
		...(canLogin ? [{ id: 'login', label: m.idp_settings_tab() }] : []),
		{ id: 'account', label: m.settings_tab_account() },
		...(canAssistant ? [{ id: 'assistant', label: m.ai_settings_tab() }] : []),
		...(canRegistries ? [{ id: 'registries', label: m.scan2_registry_tab() }] : []),
		...(canLogin ? [{ id: 'tls', label: m.tls_tab() }] : []),
		...(canUpdates ? [{ id: 'updates', label: m.upd_tab(), dot: updateHint.available }] : []),
		...(canLogin ? [{ id: 'license', label: m.lic_tab() }] : []),
		// 0.4.0: own IPs of the tenants (platform administrators) and four-eyes rules.
		...(isPlatformAdmin() ? [{ id: 'network', label: m.ten_net_tab() }] : []),
		{ id: 'approvals', label: m.fe_tab() }
	]);
	// Profile of one user (?tab=users&user=…), e.g. the four-eyes flag.
	const profileUser = $derived(page.url.searchParams.get('user') ?? '');

	function allowed(t: string | null): boolean {
		return (
			t === 'account' ||
			(t === 'users' && session.can('user:manage')) ||
			(t === 'login' && session.can('settings:manage')) ||
			(t === 'assistant' && session.canAny(['assistant:manage', 'settings:manage'])) ||
			(t === 'registries' && session.can('registry:manage')) ||
			(t === 'tls' && session.can('settings:manage')) ||
			(t === 'updates' && session.can('system:update')) ||
			(t === 'license' && session.can('settings:manage')) ||
			(t === 'network' && isPlatformAdmin()) ||
			t === 'approvals'
		);
	}

	const requested = page.url.searchParams.get('tab');
	let tab = $state(
		allowed(requested) ? requested! : session.can('user:manage') ? 'users' : 'account'
	);

	// Sub-view of the licence tab (?view=plans).
	let licenseView = $state(page.url.searchParams.get('view') ?? 'overview');

	useBreadcrumbs(() =>
		tab === 'license'
			? [
					{ label: m.nav_settings(), href: '/settings' },
					licenseView === 'plans'
						? { label: m.lic_tab(), href: '/settings?tab=license' }
						: { label: m.lic_tab() },
					...(licenseView === 'plans' ? [{ label: m.lic_plans_crumb() }] : [])
				]
			: [
					{ label: m.nav_settings(), href: '/settings' },
					{
						label:
							tab === 'users'
								? m.settings_tab_users()
								: tab === 'tls'
									? m.tls_tab()
									: tab === 'updates'
										? m.upd_tab()
										: tab === 'registries'
											? m.scan2_registry_tab()
											: tab === 'assistant'
												? m.ai_settings_tab()
												: tab === 'login'
													? m.idp_settings_tab()
													: m.settings_tab_account()
					}
				]
	);

	function onTab(id: string) {
		const url = new URL(page.url.href);
		url.searchParams.set('tab', id);
		url.searchParams.delete('user');
		url.searchParams.delete('view');
		licenseView = 'overview';
		url.hash = '';
		void goto(url, { replace: true, shallow: true });
	}

	function onLicenseView(v: string) {
		licenseView = v;
		const url = new URL(page.url.href);
		url.searchParams.set('tab', 'license');
		if (v === 'plans') url.searchParams.set('view', 'plans');
		else url.searchParams.delete('view');
		void goto(url, { replace: false, shallow: true });
	}

	// Follow links from the user menu (?tab=account#sessions) while already on this page.
	$effect(() => {
		const t = page.url.searchParams.get('tab');
		if (t && allowed(t)) tab = t;
		licenseView = page.url.searchParams.get('view') ?? 'overview';
	});
</script>

<svelte:head><title>{m.nav_settings()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.nav_settings()}
		subtitle={tab === 'network' ? m.ten_net_subtitle() : undefined}
	/>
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
			{#if profileUser}
				<UserProfilePanel userId={profileUser} />
			{:else}
				<UsersPanel />
			{/if}
		</div>
	{:else if tab === 'network' && isPlatformAdmin()}
		{@const ids = tabIds('settings', 'network')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<NetworkPanel />
		</div>
	{:else if tab === 'approvals'}
		{@const ids = tabIds('settings', 'approvals')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<FourEyesPanel />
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
	{:else if tab === 'tls' && canLogin}
		{@const ids = tabIds('settings', 'tls')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<ServerTlsPanel />
		</div>
	{:else if tab === 'updates' && canUpdates}
		{@const ids = tabIds('settings', 'updates')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<UpdatesPanel />
		</div>
	{:else if tab === 'license' && canLogin}
		{@const ids = tabIds('settings', 'license')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<LicensePanel view={licenseView} onview={onLicenseView} />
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
