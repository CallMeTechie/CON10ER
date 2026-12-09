<script lang="ts">
	import { untrack } from 'svelte';
	import { Download, Save } from '@lucide/svelte';
	import CodeEditor from './CodeEditor.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { ApiFailure, errorMessage, type FileContent } from '#lib/api/client.ts';
	import { languageFor, readFile, startDownload, writeFile, type FileTarget } from '#lib/files.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatDateTime, m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		target,
		path,
		canWrite,
		writeHint,
		onsaved
	}: {
		open?: boolean;
		target: FileTarget;
		/** File to open; set before opening. */
		path: string;
		canWrite: boolean;
		/** Why the file cannot be edited, shown when canWrite is false. */
		writeHint?: string;
		onsaved?: () => void;
	} = $props();

	let file = $state<FileContent | undefined>();
	let failure = $state('');
	let tooLarge = $state(false);
	let loading = $state(false);
	let saving = $state(false);
	let original = $state('');
	let current = $state('');
	let discardOpen = $state(false);

	const name = $derived(path.slice(path.lastIndexOf('/') + 1));
	const dirty = $derived(!!file && !file.binary && current !== original);
	const editable = $derived(canWrite && !!file && !file.binary);

	$effect(() => {
		if (!open) return;
		const p = path;
		untrack(() => load(p));
	});

	async function load(p: string) {
		file = undefined;
		failure = '';
		tooLarge = false;
		loading = true;
		try {
			const c = await readFile(target, p);
			file = c;
			original = c.binary ? '' : c.content;
			current = original;
		} catch (err) {
			tooLarge = err instanceof ApiFailure && err.code === 'too_large';
			failure = errorMessage(err);
		} finally {
			loading = false;
		}
	}

	async function save() {
		if (!file || !editable || saving) return;
		saving = true;
		const text = current;
		try {
			await writeFile(target, file.path, text);
			original = text;
			toasts.success(m.files_saved({ name }));
			onsaved?.();
		} catch (err) {
			toasts.error(m.files_save_failed({ name }), errorMessage(err));
		} finally {
			saving = false;
		}
	}

	/** Keeps the dialog open while there are unsaved changes and asks first. */
	function beforeClose(): boolean {
		if (!dirty) return true;
		discardOpen = true;
		return false;
	}

	function discard() {
		discardOpen = false;
		current = original;
		open = false;
	}
</script>

<Modal
	bind:open
	title={name}
	description={path}
	size="xl"
	onbeforeclose={beforeClose}
	onclose={() => (file = undefined)}
>
	<div class="flex flex-col gap-3">
		{#if loading}
			<Spinner label={m.common_loading()} />
		{:else if failure}
			<Notice kind={tooLarge ? 'warning' : 'error'} title={m.files_open_failed()}>
				{failure}
				{#if tooLarge}
					<button
						type="button"
						class="ml-1 font-semibold text-brand-blue underline"
						onclick={() => startDownload(target, path)}
					>
						{m.files_download_instead()}
					</button>
				{/if}
			</Notice>
		{:else if file}
			<div class="flex flex-wrap gap-x-5 gap-y-1 text-[13px] text-ink-muted">
				<span>{formatBytes(file.size)}</span>
				<span class="font-mono">{file.mode}</span>
				<span>{m.files_modified_at({ when: formatDateTime(file.modTime) })}</span>
				{#if dirty}<span class="font-semibold text-warning-ink">{m.files_unsaved()}</span>{/if}
			</div>
			{#if file.binary}
				<Notice kind="info" title={m.files_binary_title()}>
					{m.files_binary_hint()}
					<button
						type="button"
						class="ml-1 font-semibold text-brand-blue underline"
						onclick={() => startDownload(target, path)}
					>
						{m.files_download()}
					</button>
				</Notice>
			{:else}
				{#if !canWrite && writeHint}
					<Notice kind="info">{writeHint}</Notice>
				{/if}
				<CodeEditor
					doc={original}
					language={languageFor(name)}
					readOnly={!editable}
					label={m.files_editor_label({ name })}
					onchange={(d) => (current = d)}
					onsave={save}
				/>
			{/if}
		{/if}
	</div>
	{#snippet footer()}
		<button
			type="button"
			class="btn btn-ghost"
			onclick={() => {
				if (beforeClose()) open = false;
			}}
		>
			{m.common_close()}
		</button>
		<button type="button" class="btn btn-secondary" onclick={() => startDownload(target, path)}>
			<Download class="size-4" aria-hidden="true" />{m.files_download()}
		</button>
		{#if editable}
			<button type="button" class="btn btn-primary" disabled={!dirty || saving} onclick={save}>
				<Save class="size-4" aria-hidden="true" />{saving ? m.files_saving() : m.common_save()}
			</button>
		{/if}
	{/snippet}
</Modal>

<ConfirmDialog
	bind:open={discardOpen}
	title={m.files_discard_title()}
	description={m.files_discard_description({ name })}
	confirmLabel={m.files_discard_confirm()}
	danger
	onconfirm={discard}
/>
