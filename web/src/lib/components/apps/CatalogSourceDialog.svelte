<script lang="ts">
	import Field from '../Field.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { AppCatalogSource } from '#lib/apps.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	/**
	 * Adds or changes a catalog from Git (M33, Pro): repository, branch, directory, Git
	 * credentials of the tenant and an optional ed25519 key the catalog must be signed with.
	 */
	let {
		open = $bindable(false),
		source,
		onsaved
	}: { open?: boolean; source?: AppCatalogSource; onsaved: () => void } = $props();

	let name = $state('');
	let url = $state('');
	let ref = $state('');
	let path = $state('');
	let credentialId = $state('');
	let publicKey = $state('');
	let enabled = $state(true);
	let creds = $state<{ id: string; name: string }[]>([]);
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	onOpen(
		() => open,
		() => {
			name = source?.name ?? '';
			url = source?.url ?? '';
			ref = source?.ref ?? '';
			path = source?.path ?? '';
			credentialId = source?.credentialId ?? '';
			publicKey = source?.publicKey ?? '';
			enabled = source?.enabled ?? true;
			failure = '';
			void call(api.GET('/git-credentials'))
				.then((list) => (creds = list.map((c) => ({ id: c.id, name: c.name }))))
				.catch(() => (creds = []));
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		const body = {
			name: name.trim(),
			url: url.trim(),
			ref: ref.trim() || undefined,
			path: path.trim() || undefined,
			credentialId: credentialId || undefined,
			publicKey: publicKey.trim() || undefined,
			enabled
		};
		try {
			const s = source
				? await call(
						api.PUT('/app-catalogs/{sourceId}', { params: { path: { sourceId: source.id } }, body })
					)
				: await call(api.POST('/app-catalogs', { body }));
			if (s.lastError) toasts.error(m.app_src_read_failed({ name: s.name }), s.lastError);
			else toasts.success(m.app_src_saved({ name: s.name, count: s.appCount }));
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function remove() {
		if (!source) return;
		busy = true;
		try {
			await call(
				api.DELETE('/app-catalogs/{sourceId}', { params: { path: { sourceId: source.id } } })
			);
			toasts.success(m.app_src_removed({ name: source.name }));
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={source ? m.app_src_edit() : m.app_src_add()}
	description={m.app_src_text()}
	size="md"
>
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if source?.lastError}<Notice kind="warning" title={m.app_src_last_error()}>
				{source.lastError}
			</Notice>{/if}
		<Field label={m.app_src_name()} bind:value={name} maxlength={80} autocomplete="off" required />
		<Field
			label={m.app_src_url()}
			hint={m.app_src_url_hint()}
			bind:value={url}
			maxlength={1024}
			autocomplete="off"
			required
		/>
		<div class="grid gap-4 sm:grid-cols-2">
			<Field label={m.app_src_ref()} hint={m.app_src_ref_hint()} bind:value={ref} maxlength={255} />
			<Field
				label={m.app_src_path()}
				hint={m.app_src_path_hint()}
				bind:value={path}
				maxlength={255}
			/>
		</div>
		<div class="flex flex-col gap-1.5">
			<label for="{id}-cred" class="text-sm font-medium">{m.app_src_credential()}</label>
			<select id="{id}-cred" class="input" bind:value={credentialId}>
				<option value="">{m.app_src_no_credential()}</option>
				{#each creds as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
			</select>
		</div>
		<Field
			label={m.app_src_key()}
			hint={m.app_src_key_hint()}
			bind:value={publicKey}
			maxlength={200}
			class="input font-mono text-xs"
			placeholder="ed25519:…"
		/>
		{#if !publicKey.trim()}<Notice kind="warning">{m.app_src_unsigned_warning()}</Notice>{/if}
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" bind:checked={enabled} />{m.app_src_enabled()}
		</label>
	</form>
	{#snippet footer()}
		{#if source}
			<button type="button" class="btn btn-danger mr-auto" disabled={busy} onclick={remove}>
				{m.app_src_remove()}
			</button>
		{/if}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{id}-form"
			class="btn btn-primary"
			disabled={busy || !name.trim() || !url.trim()}
		>
			{source ? m.common_save() : m.app_src_add_short()}
		</button>
	{/snippet}
</Modal>
