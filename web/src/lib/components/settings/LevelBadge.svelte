<script lang="ts">
	import LevelIcon from './LevelIcon.svelte';
	import { LEVELS, type Level } from '#lib/settings-nav.ts';

	// Pill with the level of a setting, e.g. "Persönlich · Gilt für: dich" (0.6.0).
	let { level, text }: { level: Level; text: string } = $props();
</script>

<span
	class="inline-flex items-center gap-[7px] rounded-full border py-1 pr-2.5 pl-1.5 text-[12.5px] font-semibold whitespace-nowrap {LEVELS[
		level
	].bg} {LEVELS[level].line} {LEVELS[level].text}"
>
	<LevelIcon {level} size="sm" />
	{text}
</span>
