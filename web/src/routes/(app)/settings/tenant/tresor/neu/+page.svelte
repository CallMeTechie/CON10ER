<script lang="ts">
	import VaultEntryForm from '#lib/components/vault/VaultEntryForm.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [
		{ label: m.v050_title(), href: '/settings/tenant/tresor' },
		{ label: m.v050_new_title() }
	]);
</script>

<VaultEntryForm />
