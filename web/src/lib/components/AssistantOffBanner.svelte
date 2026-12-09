<script lang="ts">
	import { approvalSummary } from '#lib/approvals.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { canAnywhere } from '#lib/git.ts';

	const relevant = $derived(
		session.canAny(['assistant:use', 'assistant:manage', 'settings:manage']) ||
			canAnywhere('approval:decide')
	);
	const off = $derived(approvalSummary.summary && !approvalSummary.summary.assistantEnabled);
</script>

{#if relevant && off}
	<div
		class="mb-6 flex flex-wrap items-center gap-3 rounded-lg border-2 border-status-danger bg-chip-error px-4 py-3 text-sm"
		role="status"
		data-testid="assistant-off-banner"
	>
		<span
			class="rounded bg-status-danger px-2 py-0.5 text-xs font-bold tracking-wide text-white uppercase"
		>
			{m.ai_killswitch_badge()}
		</span>
		<span class="font-semibold">{m.ai_killswitch_banner()}</span>
		{#if session.canAny(['settings:manage'])}
			<a href="/settings?tab=assistant" class="font-semibold text-brand-blue underline">
				{m.ai_killswitch_banner_link()}
			</a>
		{/if}
	</div>
{/if}
