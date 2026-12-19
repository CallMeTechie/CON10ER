<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import LevelIcon from './LevelIcon.svelte';
	import { LEVELS, settingsPage, visibleSettings } from '#lib/settings-nav.ts';
	import { m } from '#lib/i18n.ts';

	// The navigation of Einstellungen as one selection above the page (0.8.1): shown
	// instead of the left column while the page area is narrow on a wide window,
	// e.g. next to the assistant dock.
	const groups = $derived(visibleSettings());
	const hit = $derived(settingsPage(page.url.pathname));
	const current = $derived(hit?.item.href ?? '');
</script>

<nav
	class="flex items-center gap-3 rounded-xl border border-t-[3px] border-line bg-card px-3.5 py-2.5 {hit
		? LEVELS[hit.group.level].top
		: ''}"
	aria-label={m.ia06_settings_nav()}
	data-testid="settings-nav-compact"
>
	{#if hit}<LevelIcon level={hit.group.level} />{/if}
	<label class="flex min-w-0 flex-1 items-center gap-3">
		<span class="shrink-0 text-[13.5px] font-bold">{m.nav_settings()}</span>
		<select
			class="input min-w-0 flex-1"
			value={current}
			onchange={(e) => void goto(e.currentTarget.value)}
		>
			{#if !current}<option value="" disabled>{m.nav_settings()}</option>{/if}
			{#each groups as g (g.level)}
				<optgroup label={g.title()}>
					{#each g.items as item (item.href)}
						<option value={item.href}>{item.label()}</option>
					{/each}
				</optgroup>
			{/each}
		</select>
	</label>
</nav>
