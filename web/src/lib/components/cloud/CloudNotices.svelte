<script lang="ts">
	import Notice from '../Notice.svelte';
	import { noticeText, type CloudWorkspace } from '#lib/cloud.svelte.ts';
	import { stackHref } from '#lib/stacks.ts';
	import { m } from '#lib/i18n.ts';

	/** Stacks that reached their upper limit: what happens and what helps, without figures. */
	let { ws, stackId }: { ws?: CloudWorkspace; stackId?: string } = $props();
	const shown = $derived((ws?.notices ?? []).filter((n) => !stackId || n.stackId === stackId));
</script>

{#each shown as n (n.stackId + n.kind)}
	<Notice kind="warning">
		{noticeText(n)}
		{#if !stackId}
			<a href={stackHref(n.stackId)} class="font-semibold text-brand-blue underline">
				{m.cloud_notice_open()}
			</a>
		{/if}
	</Notice>
{/each}
