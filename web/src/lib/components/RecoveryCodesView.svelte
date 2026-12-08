<script lang="ts">
	import { Download } from '@lucide/svelte';
	import CopyButton from './CopyButton.svelte';
	import Notice from './Notice.svelte';
	import { downloadText } from '#lib/download.ts';
	import { session } from '#lib/session.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let { codes }: { codes: string[] } = $props();

	const text = $derived(codes.join('\n'));

	function download() {
		const user = session.user?.username ?? '';
		const header = m.recovery_file_header({ user, date: formatDateTime(new Date().toISOString()) });
		downloadText(`con10er-recovery-codes-${user || 'account'}.txt`, `${header}\n\n${text}\n`);
	}
</script>

<div class="flex flex-col gap-4">
	<Notice kind="warning" title={m.recovery_once_title()}>{m.recovery_once_text()}</Notice>
	<ul
		class="grid grid-cols-2 gap-x-6 gap-y-1.5 rounded-lg border border-line bg-page px-5 py-4 font-mono text-sm"
		aria-label={m.recovery_list_label()}
	>
		{#each codes as c (c)}
			<li>{c}</li>
		{/each}
	</ul>
	<div class="flex flex-wrap gap-2">
		<CopyButton {text} label={m.recovery_copy()} />
		<button type="button" class="btn btn-secondary btn-sm" onclick={download}>
			<Download class="size-3.5" aria-hidden="true" />{m.recovery_download()}
		</button>
	</div>
</div>
