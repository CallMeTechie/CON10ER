<script lang="ts">
	import { ClipboardCheck } from '@lucide/svelte';
	import { approvalSummary } from '#lib/approvals.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { m } from '#lib/i18n.ts';

	usePolling(() => approvalSummary.refresh(), 20000);

	const count = $derived(approvalSummary.summary?.pendingForMe ?? 0);
	const label = $derived(
		count > 0 ? m.approval_bell_label({ count }) : m.approval_bell_label_none()
	);
</script>

<a
	href="/approvals"
	class="btn-ghost relative grid size-9 place-items-center rounded-lg"
	aria-label={label}
	title={label}
	data-testid="approval-bell"
>
	<ClipboardCheck class="size-5" aria-hidden="true" />
	{#if count > 0}
		<span
			class="absolute -top-0.5 -right-0.5 grid h-[18px] min-w-[18px] place-items-center rounded-full bg-status-danger px-1 text-[11px] leading-none font-bold text-white"
			aria-hidden="true"
		>
			{count > 99 ? '99+' : count}
		</span>
	{/if}
</a>
