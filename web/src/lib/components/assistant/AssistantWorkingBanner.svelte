<script lang="ts">
	import { page } from '$app/state';
	import Spinner from '../Spinner.svelte';
	import AssistantIcon from '../icons/AssistantIcon.svelte';
	import { dockChat } from '#lib/assistantdockchat.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * "Der Assistent arbeitet hier gerade" (0.8.0): on the page a running plan of
	 * the dock changes, so nobody edits the same object meanwhile.
	 */
	const a = $derived(dockChat.activePlan?.status === 'approved' ? dockChat.activePlan : undefined);
	const here = $derived.by(() => {
		if (!a) return false;
		const path = page.url.pathname;
		return a.steps.some((s) => {
			const href = s.target?.href?.split('?')[0];
			return !!href && (path === href || (href !== '/' && path.startsWith(href + '/')));
		});
	});
	const done = $derived(a ? a.steps.filter((s) => s.status === 'succeeded').length : 0);
</script>

{#if a && here}
	<div
		class="mb-4 flex items-center gap-3 rounded-xl border border-[#9db7e3] bg-[#f4f7fc] px-4 py-3"
		role="status"
		data-testid="assistant-working"
	>
		<span
			class="grid size-7 flex-none place-items-center rounded-[9px] bg-gradient-to-br from-brand-blue to-brand-cyan"
			aria-hidden="true"
		>
			<AssistantIcon class="size-4 text-white" />
		</span>
		<span class="flex min-w-0 flex-1 flex-col text-[13px]">
			<b class="font-semibold">{m.dock_working_title()}</b>
			<span class="text-xs text-ink-muted">
				{m.dock_working_text({
					title: a.title,
					n: Math.min(done + 1, a.steps.length),
					count: a.steps.length,
					users: a.approvedBy ?? ''
				})}
			</span>
		</span>
		<Spinner label={m.dock_pip_running()} />
	</div>
{/if}
