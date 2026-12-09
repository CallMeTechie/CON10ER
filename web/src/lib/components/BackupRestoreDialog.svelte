<script lang="ts">
	import { untrack } from 'svelte';
	import { TriangleAlert } from '@lucide/svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		validVolumeName,
		volumeOfPath,
		type BackupRepository,
		type BackupSnapshot,
		type Job
	} from '#lib/backups.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		repository,
		snapshot,
		sourcePath: initialSource = '',
		includes: initialIncludes = [],
		onstarted
	}: {
		open?: boolean;
		repository: BackupRepository | undefined;
		snapshot: BackupSnapshot | undefined;
		/** Preselected directory of the snapshot, e.g. /data/<volume>. */
		sourcePath?: string;
		/** Preselected paths relative to the source directory. */
		includes?: string[];
		onstarted: (job: Job) => void;
	} = $props();

	let source = $state('');
	let mode = $state<'new' | 'inplace'>('new');
	let target = $state('');
	let includes = $state('');
	let stopContainers = $state(true);
	let confirm = $state(false);
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);
	const formId = $props.id();

	const sources = $derived(snapshot?.paths ?? []);
	const volume = $derived(volumeOfPath(source));
	const inPlacePossible = $derived(!!volume && source === `/data/${volume}`);

	$effect(() => {
		if (!open) return;
		const s = untrack(() => snapshot);
		source = untrack(() => initialSource) || s?.paths[0] || '';
		mode = 'new';
		const v = volumeOfPath(source);
		target = v ? `${v}-restore-${s?.shortId ?? ''}` : '';
		includes = untrack(() => initialIncludes).join('\n');
		stopContainers = true;
		confirm = false;
		failure = '';
		touched = false;
	});

	$effect(() => {
		if (!inPlacePossible && mode === 'inplace') mode = 'new';
	});

	const targetError = $derived(
		touched && mode === 'new' && !validVolumeName(target.trim())
			? m.backup_restore_volume_invalid()
			: undefined
	);
	const confirmError = $derived(
		touched && mode === 'inplace' && !confirm ? m.backup_restore_confirm_required() : undefined
	);

	async function submit(ev: SubmitEvent) {
		ev.preventDefault();
		touched = true;
		if (!repository || !snapshot || targetError || confirmError || !source) return;
		busy = true;
		failure = '';
		const inc = includes
			.split('\n')
			.map((x) => x.trim())
			.filter(Boolean);
		try {
			const job = await call(
				api.POST('/backup-repositories/{repositoryId}/snapshots/{snapshotId}/restore', {
					params: { path: { repositoryId: repository.id, snapshotId: snapshot.id } },
					body: {
						sourcePath: source,
						targetVolume: mode === 'new' ? target.trim() : undefined,
						inPlace: mode === 'inplace' || undefined,
						confirm: mode === 'inplace' ? confirm : undefined,
						stopContainers: mode === 'inplace' ? stopContainers : undefined,
						includes: inc.length ? inc : undefined
					}
				})
			);
			onstarted(job);
			open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open size="lg" title={m.backup_restore_title({ id: snapshot?.shortId ?? '' })}>
	<form id={formId} class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if snapshot}
			<p class="text-sm text-ink-muted">
				{m.backup_restore_from({ time: formatDateTime(snapshot.time), host: snapshot.hostname })}
			</p>
		{/if}
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<fieldset class="flex flex-col gap-4" disabled={busy}>
			<legend class="sr-only">{m.backup_restore()}</legend>
			<div class="flex flex-col gap-1.5">
				<label for="{formId}-src" class="text-sm font-medium">{m.backup_restore_source()}</label>
				<select id="{formId}-src" class="input font-mono" bind:value={source}>
					{#if source && !sources.includes(source)}<option value={source}>{source}</option>{/if}
					{#each sources as p (p)}<option value={p}>{p}</option>{/each}
				</select>
			</div>

			<fieldset class="flex flex-col gap-2">
				<legend class="mb-1 text-sm font-medium">{m.backup_restore_target()}</legend>
				<label class="flex items-start gap-3 text-sm">
					<input
						type="radio"
						name="{formId}-mode"
						value="new"
						class="mt-0.5 size-4 accent-brand-blue"
						bind:group={mode}
					/>
					<span>
						<span class="font-medium">{m.backup_restore_new_volume()}</span>
						<span class="block text-ink-muted">{m.backup_restore_new_volume_hint()}</span>
					</span>
				</label>
				<label class="flex items-start gap-3 text-sm {inPlacePossible ? '' : 'opacity-60'}">
					<input
						type="radio"
						name="{formId}-mode"
						value="inplace"
						class="mt-0.5 size-4 accent-brand-blue"
						disabled={!inPlacePossible}
						bind:group={mode}
					/>
					<span>
						<span class="font-medium">
							{m.backup_restore_in_place({ volume: volume ?? '–' })}
						</span>
						<span class="block text-ink-muted">
							{inPlacePossible
								? m.backup_restore_in_place_hint()
								: m.backup_restore_in_place_unavailable()}
						</span>
					</span>
				</label>
			</fieldset>

			{#if mode === 'new'}
				<div class="flex flex-col gap-1.5">
					<label for="{formId}-target" class="text-sm font-medium">
						{m.backup_restore_volume_name()}
					</label>
					<input
						id="{formId}-target"
						class="input font-mono"
						autocomplete="off"
						spellcheck="false"
						aria-invalid={targetError ? 'true' : undefined}
						aria-describedby={targetError ? `${formId}-target-err` : undefined}
						bind:value={target}
					/>
					{#if targetError}
						<p id="{formId}-target-err" class="text-xs font-medium text-danger-ink">
							{targetError}
						</p>
					{/if}
				</div>
			{:else}
				<div
					class="flex gap-3 rounded-lg border-2 border-status-danger bg-chip-error p-3 text-sm"
					role="alert"
				>
					<TriangleAlert class="mt-0.5 size-5 shrink-0 text-danger-ink" aria-hidden="true" />
					<div class="flex flex-col gap-2">
						<p class="font-semibold">{m.backup_restore_in_place_warning_title()}</p>
						<p>{m.backup_restore_in_place_warning({ volume: volume ?? '' })}</p>
						<label class="flex items-center gap-2">
							<input
								type="checkbox"
								class="size-4 accent-brand-blue"
								bind:checked={stopContainers}
							/>
							{m.backup_restore_stop_containers()}
						</label>
						<label class="flex items-center gap-2 font-semibold">
							<input
								type="checkbox"
								class="size-4 accent-brand-blue"
								bind:checked={confirm}
								aria-invalid={confirmError ? 'true' : undefined}
							/>
							{m.backup_restore_confirm({ volume: volume ?? '' })}
						</label>
						{#if confirmError}<p class="text-xs font-medium text-danger-ink">{confirmError}</p>{/if}
					</div>
				</div>
			{/if}

			<div class="flex flex-col gap-1.5">
				<label for="{formId}-inc" class="text-sm font-medium">{m.backup_restore_includes()}</label>
				<textarea
					id="{formId}-inc"
					class="input h-24 resize-y py-2 font-mono text-[12.5px]"
					spellcheck="false"
					placeholder="/config/settings.json"
					aria-describedby="{formId}-inc-hint"
					bind:value={includes}></textarea>
				<p id="{formId}-inc-hint" class="text-xs text-ink-faint">
					{m.backup_restore_includes_hint()}
				</p>
			</div>
		</fieldset>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form={formId}
			class="btn {mode === 'inplace' ? 'btn-danger' : 'btn-primary'}"
			disabled={busy || (mode === 'inplace' && !confirm)}
		>
			{mode === 'inplace' ? m.backup_restore_overwrite() : m.backup_restore_start()}
		</button>
	{/snippet}
</Modal>
