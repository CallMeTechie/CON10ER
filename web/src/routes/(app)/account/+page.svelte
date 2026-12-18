<script lang="ts">
	import { page } from '$app/state';
	import AccountPanel from '#lib/components/AccountPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Mein Konto (0.4.3): everything personal, formerly Einstellungen › Mein Konto.
	useBreadcrumbs(() => [{ label: m.settings_tab_account() }]);

	// Links such as /account#sessions (user menu, security e-mails): the sections render once
	// the profile has loaded, so wait briefly for the anchor before scrolling to it.
	$effect(() => {
		const id = page.url.hash.slice(1);
		if (!id) return;
		let tries = 0;
		const timer = setInterval(() => {
			const el = document.getElementById(id);
			if (el || ++tries > 40) {
				clearInterval(timer);
				el?.scrollIntoView({ block: 'start' });
			}
		}, 75);
		return () => clearInterval(timer);
	});
</script>

<svelte:head><title>{m.settings_tab_account()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.settings_tab_account()} subtitle={m.v043_account_subtitle()} />
	<AccountPanel />
</div>
