<script lang="ts">
	import Notice from '../Notice.svelte';
	import { cloudHeld, meCloud, workspace } from '#lib/cloud.svelte.ts';
	import { formatDate, m } from '#lib/i18n.ts';
	import { ownHosts } from '#lib/cloudenv.ts';
	import { shellData } from '#lib/shell.svelte.ts';

	// On every page of a cloud tenant whose subscription ended, whose workspace is locked or
	// whose payment is outstanding.
	const state = $derived(meCloud()?.state);
	const ws = $derived(workspace.value);
	const show = $derived(!!cloudHeld() || state === 'past_due');
	const own = $derived(ownHosts(shellData.environments).length > 0);
	$effect(() => {
		if (show) void workspace.refresh().catch(() => undefined);
	});
</script>

{#if cloudHeld()}
	<div class="mb-6">
		<Notice
			kind="warning"
			title={state === 'suspended' ? m.cloud_locked_title() : m.cloud_ro_title()}
		>
			{#if state === 'suspended'}
				{m.cloud_held_locked()}
			{:else}
				{ws?.deleteAt
					? m.cloud_ro_text({ date: formatDate(ws.deleteAt) })
					: m.cloud_ro_text_nodate()}
				{#if own}{m.cloud_ro_own()}{/if}
				<span class="mt-1.5 flex flex-wrap gap-x-5 gap-y-1">
					<a class="font-semibold text-brand-blue underline" href="/backups?tab=complete">
						{m.cloud_download_all()}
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
			{/if}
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
