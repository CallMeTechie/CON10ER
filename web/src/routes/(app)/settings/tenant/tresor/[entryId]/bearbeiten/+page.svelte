<script lang="ts">
	import { page } from '$app/state';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import VaultEntryForm from '#lib/components/vault/VaultEntryForm.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import type { VaultEntry } from '#lib/vault.ts';
	import { m } from '#lib/i18n.ts';

	const entryId = $derived(page.params.entryId ?? '');
	let entry = $state<VaultEntry | undefined>();
	let failure = $state('');

	useBreadcrumbs(() => [
		{ label: m.v050_title(), href: '/settings/tenant/tresor' },
		{ label: entry?.name ?? '…', href: `/settings/tenant/tresor/${entryId}` },
		{ label: m.v050_edit() }
	]);

	$effect(() => {
		const id = entryId;
		void (async () => {
			try {
				entry = await call(api.GET('/vault/{entryId}', { params: { path: { entryId: id } } }));
			} catch (err) {
				failure = errorMessage(err);
			}
		})();
	});
</script>

{#if failure}
	<Notice kind="error" title={m.v050_load_failed()}>{failure}</Notice>
{:else if !entry}
	<div class="card p-6"><Spinner label={m.common_loading()} /></div>
{:else}
	{#key entry.id}<VaultEntryForm {entry} />{/key}
{/if}
