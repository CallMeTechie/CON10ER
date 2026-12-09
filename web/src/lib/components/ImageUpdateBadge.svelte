<script lang="ts">
	import StatusChip from './StatusChip.svelte';
	import { imageUpdateLabel, imageUpdateTone, type ImageUpdate } from '#lib/jobs.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	/** Result of the last update check for an image; `quiet` hides "up to date" and similar. */
	let { update, quiet = false }: { update: ImageUpdate | undefined; quiet?: boolean } = $props();

	const title = $derived(
		update
			? [m.imgupd_checked_at({ when: formatDateTime(update.checkedAt) }), update.error ?? '']
					.filter(Boolean)
					.join(' – ')
			: ''
	);
	const show = $derived(
		!!update && (!quiet || update.status === 'update-available' || update.status === 'error')
	);
</script>

{#if update && show}
	<span class="inline-flex" {title}>
		<StatusChip
			small
			tone={imageUpdateTone(update.status)}
			label={imageUpdateLabel(update.status)}
		/>
		<span class="sr-only">{title}</span>
	</span>
{:else if !quiet}
	<span class="text-ink-faint" title={m.imgupd_not_checked()}>
		–<span class="sr-only">{m.imgupd_not_checked()}</span>
	</span>
{/if}
