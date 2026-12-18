<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import AssistantSettingsPanel from '#lib/components/AssistantSettingsPanel.svelte';
	import LoginSettingsPanel from '#lib/components/LoginSettingsPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import ServerTlsPanel from '#lib/components/ServerTlsPanel.svelte';
	import SystemMailPanel from '#lib/components/SystemMailPanel.svelte';
	import UpdatesPanel from '#lib/components/UpdatesPanel.svelte';
	import NetworkPanel from '#lib/components/tenants/NetworkPanel.svelte';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import LicensePanel from '#lib/components/license/LicensePanel.svelte';
	import { updateHint } from '#lib/sysupdate.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const canLogin = $derived(session.can('settings:manage'));
	const canAssistant = $derived(session.canAny(['assistant:manage', 'settings:manage']));
	const canRegistries = $derived(session.can('registry:manage'));
	const canUpdates = $derived(session.can('system:update'));
	// Server settings only (0.4.3): Mein Konto lives at /account, users in Zugriff, the
	// four-eyes rules under Freigaben (see #lib/legacy-links.ts for the old addresses).
	const tabs: TabItem[] = $derived([
		...(canLogin ? [{ id: 'login', label: m.idp_settings_tab() }] : []),
		...(canLogin ? [{ id: 'mail', label: m.mail_tab() }] : []),
		...(canLogin ? [{ id: 'tls', label: m.tls_tab() }] : []),
		...(canRegistries ? [{ id: 'registries', label: m.scan2_registry_tab() }] : []),
		...(canAssistant ? [{ id: 'assistant', label: m.ai_settings_tab() }] : []),
		...(canUpdates ? [{ id: 'updates', label: m.upd_tab(), dot: updateHint.available }] : []),
		...(canLogin ? [{ id: 'license', label: m.lic_tab() }] : []),
		// 0.4.0: own IPs of the tenants (platform administrators).
		...(isPlatformAdmin() ? [{ id: 'network', label: m.ten_net_tab() }] : [])
	]);

	function allowed(t: string | null): boolean {
		return (
			(t === 'login' && session.can('settings:manage')) ||
			(t === 'mail' && session.can('settings:manage')) ||
			(t === 'assistant' && session.canAny(['assistant:manage', 'settings:manage'])) ||
			(t === 'registries' && session.can('registry:manage')) ||
			(t === 'tls' && session.can('settings:manage')) ||
			(t === 'updates' && session.can('system:update')) ||
			(t === 'license' && session.can('settings:manage')) ||
			(t === 'network' && isPlatformAdmin())
		);
	}

	const requested = page.url.searchParams.get('tab');
	const ORDER = [
		'login',
		'mail',
		'tls',
		'registries',
		'assistant',
		'updates',
		'license',
		'network'
	];
	let tab = $state(allowed(requested) ? requested! : (ORDER.find((t) => allowed(t)) ?? ''));

	const current = $derived(tabs.find((t) => t.id === tab));

	useBreadcrumbs(() => [
		{ label: m.nav_settings(), href: '/settings' },
		...(current ? [{ label: current.label }] : [])
	]);

	function onTab(id: string) {
		const url = new URL(page.url.href);
		url.searchParams.set('tab', id);
		url.hash = '';
		void goto(url, { replace: true, shallow: true });
	}

	// Follow links to another tab (?tab=license) while already on this page.
	$effect(() => {
		const t = page.url.searchParams.get('tab');
		if (t && allowed(t)) tab = t;
	});
</script>

<svelte:head><title>{m.nav_settings()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.nav_settings()}>
		{#if tab === 'network'}
			<p class="mt-1.5 flex flex-wrap items-center gap-1.5 text-sm text-ink-muted">
				{m.ten_net_subtitle()}
				<EditionBadge edition="provider" />
			</p>
		{/if}
	</PageHeader>
	<Tabs
		items={tabs}
		bind:value={tab}
		prefix="settings"
		label={m.settings_sections()}
		onchange={onTab}
	/>

	{#if tab === 'network' && isPlatformAdmin()}
		{@const ids = tabIds('settings', 'network')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<NetworkPanel />
		</div>
	{:else if tab === 'assistant' && canAssistant}
		{@const ids = tabIds('settings', 'assistant')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<AssistantSettingsPanel />
		</div>
	{:else if tab === 'registries' && canRegistries}
		{@const ids = tabIds('settings', 'registries')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<!-- 0.5.0: registry credentials belong to a tenant and live in its Tresor. -->
			<div class="card flex flex-col items-start gap-3 p-6">
				<h2 class="font-display text-base font-bold">{m.v050_settings_registries_title()}</h2>
				<p class="max-w-2xl text-sm text-ink-muted">{m.v050_settings_registries_text()}</p>
				<a class="btn btn-primary" href="/tresor?art=registry">
					{m.v050_settings_registries_link()}
				</a>
			</div>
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
			<LicensePanel />
		</div>
	{:else if tab === 'mail' && canLogin}
		{@const ids = tabIds('settings', 'mail')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<SystemMailPanel />
		</div>
	{:else if tab === 'login' && canLogin}
		{@const ids = tabIds('settings', 'login')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<LoginSettingsPanel />
		</div>
	{/if}
</div>
