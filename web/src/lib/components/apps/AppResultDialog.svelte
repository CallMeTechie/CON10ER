<script lang="ts">
	import CopyButton from '../CopyButton.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import type { AppInstallResult } from '#lib/apps.ts';
	import { m } from '#lib/i18n.ts';

	/** After an installation: passwords shown once and the approval it may wait for. */
	let {
		open = $bindable(false),
		name,
		result,
		onclose
	}: {
		open?: boolean;
		name: string;
		result?: AppInstallResult;
		onclose?: () => void;
	} = $props();
</script>

<Modal bind:open title={m.app_done_title({ name })} size="md" {onclose}>
	<div class="flex flex-col gap-3 text-sm">
		{#if result?.approvalId}
			<Notice kind="info" title={m.app_approval_title()}>
				{m.app_approval_text()}
				<a href="/approvals/{result.approvalId}" class="font-semibold">{m.app_approval_link()}</a>
			</Notice>
		{/if}
		{#if result?.shownSecrets.length}
			<Notice kind="warning" title={m.app_once_title()}>{m.app_once_text()}</Notice>
			{#each result.shownSecrets as s (s.name)}
				<div
					class="flex items-center justify-between gap-2 rounded-lg border border-line px-3 py-2"
				>
					<span class="flex min-w-0 flex-col">
						<span class="font-mono text-xs text-ink-muted">{s.name}</span>
						<span class="truncate font-mono text-[13px]">{s.value}</span>
					</span>
					<CopyButton text={s.value} label={m.app_copy({ name: s.name })} />
				</div>
			{/each}
		{/if}
	</div>
	{#snippet footer()}
		<a href="/stacks/{result?.stackId}" class="btn btn-primary">{m.app_open_stack()}</a>
	{/snippet}
</Modal>
