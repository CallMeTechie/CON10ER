<script lang="ts">
	import { Check, Download, TriangleAlert, Undo2 } from '@lucide/svelte';
	import ResetStackDialog from './ResetStackDialog.svelte';
	import FullBackupCreateDialog from '../fullbackup/FullBackupCreateDialog.svelte';
	import { api, call, errorMessage, type StackSummary } from '#lib/api/client.ts';
	import { mayStart, type CloudWorkspace } from '#lib/cloud.svelte.ts';
	import type { FullBackupOverview } from '#lib/fullbackup.ts';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { backupWhen } from '#lib/cloudbackup.ts';
	import { goto } from '$app/navigation';

	/** The daily backup of the stacks in CON10ER Cloud: reset one, download everything. */
	let { ws, stacks }: { ws: CloudWorkspace; stacks: StackSummary[] } = $props();

	let resetOpen = $state(false);
	let exportOpen = $state(false);
	let overview = $state<FullBackupOverview | undefined>();
	let loading = $state(false);
	const list = $derived(stacks.flatMap((s) => (s.id ? [{ id: s.id, name: s.name }] : [])));
	/** Older than a day and a half: yesterday's backup is missing. */
	const late = $derived(
		!!ws.lastBackupAt && Date.now() - new Date(ws.lastBackupAt).getTime() > 36 * 3600_000
	);

	async function download() {
		loading = true;
		try {
			overview = await call(api.GET('/full-backups'));
			exportOpen = true;
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			loading = false;
		}
	}
</script>

<section class="card flex flex-col gap-3.5 p-[18px]">
	<h2 class="font-display text-[15px] font-bold">{m.cloud_backup()}</h2>
	{#if !ws.backupEnabled}
		<p class="text-[13px] text-ink-muted">{m.cloud_backup_off()}</p>
	{:else if ws.lastBackupAt}
		<p class="flex items-start gap-2 text-[13px]">
			{#if late}
				<TriangleAlert class="size-[18px] shrink-0 text-warning-ink" aria-hidden="true" />
			{:else}
				<Check class="size-[18px] shrink-0 text-success-ink" aria-hidden="true" />
			{/if}
			{m.cloud_backup_last({ when: backupWhen(ws.lastBackupAt, true) })}
		</p>
	{:else}
		<p class="text-[13px] text-ink-muted">{m.cloud_backup_first()}</p>
	{/if}
	<div class="mt-auto flex flex-wrap gap-2.5">
		{#if ws.backupEnabled && list.length && mayStart()}
			<button type="button" class="btn btn-secondary text-ink" onclick={() => (resetOpen = true)}>
				<Undo2 class="size-4" aria-hidden="true" />{m.cloud_reset_open()}
			</button>
		{/if}
		{#if session.can('backup:full-export')}
			<button
				type="button"
				class="btn btn-secondary text-ink"
				disabled={loading}
				onclick={download}
			>
				<Download class="size-4" aria-hidden="true" />{m.cloud_download_all()}
			</button>
		{/if}
	</div>
</section>

<ResetStackDialog bind:open={resetOpen} stacks={list} />
{#if overview}
	<FullBackupCreateDialog
		bind:open={exportOpen}
		{overview}
		everything
		oncreated={() => void goto('/backups?tab=complete')}
	/>
{/if}
