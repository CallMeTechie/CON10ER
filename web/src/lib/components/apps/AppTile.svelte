<script lang="ts">
	import AppIcon from './AppIcon.svelte';
	import { appText, categoryLabel, installHref, type AppSummary } from '#lib/apps.ts';
	import { m } from '#lib/i18n.ts';

	let { app }: { app: AppSummary } = $props();
</script>

<a
	href={installHref(app)}
	class="flex min-w-0 flex-col gap-2.5 rounded-xl border border-line bg-card p-4 text-ink hover:border-select-line hover:shadow-sm"
>
	<span class="flex items-start justify-between gap-2">
		<AppIcon text={app.icon.text} color={app.icon.color} logo={app.icon.logoUrl} />
		{#if app.installed > 0}
			<span
				class="rounded-full bg-[#E6FAF6] px-[7px] py-0.5 text-[11px] font-semibold text-[#0F766E]"
			>
				{m.app_installed({ count: app.installed })}
			</span>
		{:else if !app.signed}
			<span
				class="rounded-full bg-chip-warn px-[7px] py-0.5 text-[11px] font-semibold text-warning-ink"
			>
				{m.app_unsigned_short()}
			</span>
		{/if}
	</span>
	<span class="flex flex-col gap-[3px]">
		<b class="text-[15px]">{app.name}</b>
		<span class="text-[12.5px] leading-[1.45] text-ink-muted">{appText(app.description)}</span>
	</span>
	<span class="mt-auto flex justify-between gap-2 text-xs text-[#5B6478]">
		<span>{categoryLabel(app.category)}</span>
		<span class="font-mono">{app.appVersion}</span>
	</span>
</a>
