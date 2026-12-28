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
	import UsersPanel from '#lib/components/UsersPanel.svelte';
	import UserProfilePanel from '#lib/components/tenants/UserProfilePanel.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import LevelIcon from '#lib/components/settings/LevelIcon.svelte';
	import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	type Tab = 'users' | 'roles' | 'groups' | 'bindings' | 'service-accounts' | 'tokens';

	const tabs = $derived.by(() => {
		const list: (TabItem & { id: Tab })[] = [];
		// Benutzer (0.4.3, formerly Einstellungen › Benutzer): list and profile (?user=…).
		if (session.can('user:manage')) list.push({ id: 'users', label: m.settings_tab_users() });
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
	const ids = $derived(tabIds('access', tab));
	// Profile of one user (?tab=users&user=…), e.g. the four-eyes flag.
	const profileUser = $derived(tab === 'users' ? (page.url.searchParams.get('user') ?? '') : '');
	let profileName = $state('');

	// The trail names the page; a user's profile adds the user (0.6.0, like the mockup).
	useBreadcrumbs(() =>
		profileUser && profileName
			? [
					{ label: m.ia06_s_users(), href: '/settings/tenant/users?tab=users' },
					{ label: profileName }
				]
			: [{ label: m.ia06_s_users() }]
	);

	function onTab(id: string) {
		const url = new URL(page.url.href);
		url.searchParams.set('tab', id);
		url.searchParams.delete('user');
		// Not shallow: that leaves page.url alone, and the profile would come back.
		void goto(url, { replace: true, reset: false });
	}

	$effect(() => {
		const t = page.url.searchParams.get('tab');
		if (t && tabs.some((x) => x.id === t)) tab = t;
	});
</script>

<svelte:head><title>{m.ia06_s_users()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_users()} subtitle={m.access_subtitle()} />
	{#if isPlatformAdmin() && meTenant()?.activeId}
		<!-- The operator works in a tenant with their own role (0.6.0); "Ansicht übernehmen"
		     follows with wave B. -->
		<div
			class="flex items-center gap-2.5 rounded-[10px] border border-lv-server-line bg-lv-server-bg px-3.5 py-2.5 text-[13px]"
		>
			<LevelIcon level="server" />
			<span>
				{m.ia06_users_operator_banner({ name: meTenant()?.activeName ?? '' })}
				{m.vb06_users_operator_tools()}
			</span>
		</div>
	{/if}
	<Tabs
		items={tabs}
		bind:value={tab}
		prefix="access"
		label={m.access_sections()}
		onchange={onTab}
	/>

	<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
		{#if tab === 'users'}
			{#if profileUser}
				<UserProfilePanel userId={profileUser} bind:name={profileName} />
			{:else}
				<UsersPanel />
			{/if}
		{:else if tab === 'roles'}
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
	<Notice kind="info">{m.ia06_users_moved_hint()}</Notice>
</div>
