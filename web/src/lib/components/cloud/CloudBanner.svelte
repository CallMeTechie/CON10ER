<script lang="ts">
	import Notice from '../Notice.svelte';
	import { meCloud, workspace } from '#lib/cloud.svelte.ts';
	import { formatDate, m } from '#lib/i18n.ts';

	// On every page of a cloud tenant whose subscription ended or whose payment is outstanding.
	const state = $derived(meCloud()?.state);
	const ws = $derived(workspace.value);
	const show = $derived(state === 'read_only' || state === 'past_due');
	$effect(() => {
		if (show) void workspace.refresh().catch(() => undefined);
	});
</script>

{#if state === 'read_only'}
	<div class="mb-6">
		<Notice kind="warning" title={m.cloud_ro_title()}>
			{ws?.deleteAt ? m.cloud_ro_text({ date: formatDate(ws.deleteAt) }) : m.cloud_ro_text_nodate()}
			<span class="mt-1.5 flex flex-wrap gap-x-5 gap-y-1">
				<a class="font-semibold text-brand-blue underline" href="/backups?tab=complete">
					{m.cloud_ro_backup()}
				</a>
				{#if ws}
					<a
						class="font-semibold text-brand-blue underline"
						href={ws.upgradeUrl}
						target="_blank"
						rel="noopener"
					>
						{m.cloud_ro_resume()}
					</a>
				{/if}
			</span>
		</Notice>
	</div>
{:else if state === 'past_due'}
	<div class="mb-6">
		<Notice kind="warning" title={m.cloud_due_title()}>
			{m.cloud_due_text()}
			{#if ws}
				<a
					class="font-semibold text-brand-blue underline"
					href={ws.upgradeUrl}
					target="_blank"
					rel="noopener"
				>
					{m.cloud_due_link()}
				</a>
			{/if}
		</Notice>
	</div>
{/if}
