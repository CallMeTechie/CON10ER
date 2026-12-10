<script lang="ts">
	import { page } from '$app/state';
	import AssistantIcon from './icons/AssistantIcon.svelte';
	import { approvalSummary } from '#lib/approvals.svelte.ts';
	import { assistantState } from '#lib/shell.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { onnavigate }: { onnavigate?: () => void } = $props();

	const active = $derived(page.url.pathname.startsWith('/assistant'));
	const stateText = $derived.by(() => {
		const st = assistantState.status;
		const enabled = st?.enabled ?? approvalSummary.summary?.assistantEnabled;
		if (enabled === undefined) return '';
		if (!enabled) return m.shell_ai_off();
		return st && !st.chatConfigured ? m.shell_ai_not_configured() : m.shell_ai_connected();
	});
	const pending = $derived((approvalSummary.summary?.pendingForMe ?? 0) > 0);
	const planned = $derived(approvalSummary.summary?.scheduled ?? 0);
	const line = $derived(
		[
			stateText,
			pending
				? m.shell_ai_approval_needed()
				: planned === 1
					? m.asst2_planned_one()
					: planned > 1
						? m.asst2_planned_many({ count: planned })
						: ''
		]
			.filter(Boolean)
			.join(' · ')
	);
</script>

{#if session.can('assistant:use')}
	<a
		href="/assistant"
		class="flex items-center gap-2.5 rounded-[10px] border border-nav-accent-line p-3 text-brand-light transition-colors
			{active ? 'bg-brand-blue' : 'bg-nav-raised hover:bg-nav-line'}"
		aria-current={active ? 'page' : undefined}
		onclick={onnavigate}
		data-testid="assistant-card"
	>
		<AssistantIcon class="size-5 shrink-0 text-brand-cyan" strokeWidth={1.8} small />
		<span class="flex min-w-0 flex-col">
			<span class="text-sm font-semibold">{m.shell_ai_title()}</span>
			{#if line}
				<span class="text-xs {active ? 'text-white/80' : 'text-nav-muted'}">{line}</span>
			{/if}
		</span>
	</a>
{/if}
