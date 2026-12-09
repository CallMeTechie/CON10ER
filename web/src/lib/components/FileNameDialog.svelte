<script lang="ts">
	import { untrack } from 'svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { nameError } from '#lib/files.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		title,
		description,
		initial = '',
		confirmLabel,
		taken = [],
		onsubmit
	}: {
		open?: boolean;
		title: string;
		description?: string;
		initial?: string;
		confirmLabel: string;
		/** Names that already exist in the directory. */
		taken?: string[];
		onsubmit: (name: string) => Promise<void>;
	} = $props();

	let name = $state('');
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);
	const formId = $props.id();

	$effect(() => {
		if (!open) return;
		name = untrack(() => initial);
		failure = '';
		touched = false;
	});

	const error = $derived.by(() => {
		const n = name.trim();
		if (!touched && !n) return undefined;
		const e = nameError(n);
		if (e) return e;
		if (n !== initial && taken.includes(n)) return m.files_name_taken({ name: n });
		return undefined;
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		const n = name.trim();
		if (error || nameError(n) || n === initial) return;
		busy = true;
		failure = '';
		try {
			await onsubmit(n);
			open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open {title} {description} size="sm">
	<form id={formId} class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field
			label={m.files_field_name()}
			{error}
			bind:value={name}
			oninput={() => (touched = true)}
			maxlength={255}
			autocomplete="off"
			spellcheck="false"
			required
		/>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form={formId}
			class="btn btn-primary"
			disabled={busy || !name.trim() || !!error || name.trim() === initial}
		>
			{confirmLabel}
		</button>
	{/snippet}
</Modal>
