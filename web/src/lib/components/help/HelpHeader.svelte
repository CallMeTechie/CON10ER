<script lang="ts">
	import { goto } from '$app/navigation';
	import { Search } from '@lucide/svelte';
	import HelpTabs from './HelpTabs.svelte';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { canSupportInbox } from '#lib/supportrequests.ts';

	// Head of Hilfe & Support: title, a search in the handbook and the tabs (0.6.0). The
	// handbook brings its own search.
	let { search = true }: { search?: boolean } = $props();
	let query = $state('');
	function submit(e: SubmitEvent) {
		e.preventDefault();
		const q = query.trim();
		if (q) void goto(`/handbook/search?q=${encodeURIComponent(q)}`);
	}
</script>

<div class="no-print flex flex-col gap-5">
	<div class="flex flex-wrap items-start justify-between gap-4">
		<div class="min-w-0">
			<h1 class="font-display text-[28px] leading-tight font-bold">{m.ia06_nav_help()}</h1>
			<p class="mt-1.5 text-sm text-ink-muted">
				{!canSupportInbox()
					? m.sr06_help_subtitle_user()
					: meCloud()
						? m.cloud_help_subtitle()
						: m.sr06_help_subtitle_admin()}
			</p>
		</div>
		{#if search}
			<form
				role="search"
				class="flex h-[38px] w-full max-w-[440px] items-center gap-2.5 rounded-lg border border-line bg-card px-3 focus-within:border-brand-blue"
				onsubmit={submit}
			>
				<Search class="size-4 shrink-0 text-ink-faint" aria-hidden="true" />
				<input
					bind:value={query}
					type="search"
					class="min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-ink-faint"
					placeholder={m.ia06_help_search()}
					aria-label={m.hb_search_label()}
					autocomplete="off"
				/>
			</form>
		{/if}
	</div>
	<HelpTabs />
</div>
