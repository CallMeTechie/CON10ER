<script lang="ts">
	import { LogOut } from '@lucide/svelte';
	import LevelIcon from './LevelIcon.svelte';
	import { LEVELS } from '#lib/settings-nav.ts';
	import { viewFrame } from '#lib/viewframe.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Bar above the top bar while someone works in a borrowed view (waves B and C).
	const f = $derived(viewFrame.current);
</script>

{#if f}
	<div
		class="flex h-[52px] items-center gap-3.5 px-[18px] text-sm text-white {LEVELS[f.level].fill}"
		role="status"
	>
		<LevelIcon level={f.level} size="lg" />
		<span class="min-w-0 flex-1 truncate">{f.label}</span>
		{#if f.end}
			<button
				type="button"
				class="inline-flex h-8 items-center gap-1.5 rounded-md bg-white px-3 text-[13px] font-semibold {LEVELS[
					f.level
				].text}"
				onclick={f.end}
			>
				<LogOut class="size-4" aria-hidden="true" />{m.ia06_view_end()}
			</button>
		{/if}
	</div>
{/if}
