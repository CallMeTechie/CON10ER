<script lang="ts">
	import { page } from '$app/state';
	import FullBackupImportWizard from '#lib/components/fullbackup/FullBackupImportWizard.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const scope = $derived(page.url.searchParams.get('scope') === 'server' ? 'server' : 'tenant');
	useBreadcrumbs(() =>
		scope === 'server'
			? [
					{ label: m.nav_settings(), href: '/settings' },
					{ label: m.fb_srv_title(), href: '/settings/server/backup' },
					{ label: m.fb_import() }
				]
			: [
					{ label: m.nav_backups(), href: '/backups' },
					{ label: m.fb_tab(), href: '/backups?tab=complete' },
					{ label: m.fb_import() }
				]
	);
</script>

{#key page.params.importId}
	<FullBackupImportWizard importId={page.params.importId} {scope} />
{/key}
