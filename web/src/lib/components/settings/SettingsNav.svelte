<script lang="ts">
	import { page } from '$app/state';
	import LevelIcon from './LevelIcon.svelte';
	import { LEVELS, settingsPage, visibleSettings } from '#lib/settings-nav.ts';
	import { m } from '#lib/i18n.ts';

	// Left navigation of Einstellungen: one card per level, coloured (0.6.0).
	const groups = $derived(visibleSettings());
	const current = $derived(settingsPage(page.url.pathname)?.item.href);
</script>

<nav
	class="flex w-full shrink-0 flex-col gap-3.5 @main-lg:w-[232px]"
	aria-label={m.ia06_settings_nav()}
>
	{#each groups as g (g.level)}
		{@const L = LEVELS[g.level]}
		<div class="overflow-hidden rounded-xl border border-t-[3px] border-line bg-card {L.top}">
			<div class="flex items-center gap-2.5 border-b border-line-soft px-3.5 py-[11px] {L.bg}">
				<LevelIcon level={g.level} />
				<div class="min-w-0 flex-1">
					<p class="truncate text-[13.5px] font-bold {L.text}">{g.title()}</p>
					<p class="mt-px truncate text-[11.5px] font-medium text-ink-faint">{g.applies()}</p>
				</div>
				{#if g.tag}
					<span
						class="shrink-0 rounded-md px-1.5 py-0.5 text-[10.5px] font-bold tracking-wide whitespace-nowrap text-white uppercase {L.fill}"
					>
						{g.tag()}
					</span>
				{/if}
			</div>
			<ul class="py-1.5">
				{#each g.items as item (item.href)}
					{@const on = current === item.href}
					{@const hint = item.hint?.()}
					{@const aside = item.aside?.()}
					<li>
						<a
							href={item.href}
							class="flex items-center gap-2.5 px-3.5 py-2 text-[13.5px] {on
								? `font-semibold ${L.bg} ${L.text} ${L.bar}`
								: 'font-medium text-ink hover:bg-line-soft'}"
							aria-current={on ? 'page' : undefined}
						>
							<span class="flex min-w-0 flex-1 flex-col">
								<span class="truncate">{item.label()}</span>
								{#if hint && !item.dot?.()}
									<span class="truncate text-[11px] font-normal text-ink-faint">{hint}</span>
								{/if}
							</span>
							{#if aside}
								<span class="shrink-0 text-xs font-medium text-ink-faint tabular-nums">
									{aside}
								</span>
							{/if}
							{#if item.dot?.()}
								<span class="size-2 shrink-0 rounded-full bg-status-warning" aria-hidden="true"
								></span>
								<span class="sr-only">{m.upd_available_label()}</span>
							{/if}
						</a>
					</li>
				{/each}
			</ul>
		</div>
	{/each}
	<div class="card flex flex-col gap-2 px-4 py-3.5">
		<p class="text-[13px] font-bold">{m.ia06_hint_title()}</p>
		<p class="text-xs leading-relaxed text-ink-faint">
			<b class="text-lv-me">{m.ia06_hint_green()}</b>
			{m.ia06_hint_green_text()}
			<b class="text-lv-tenant">{m.ia06_hint_indigo()}</b>
			{m.ia06_hint_indigo_text()}
			{#if groups.some((g) => g.level === 'server')}
				<b class="text-lv-server">{m.ia06_hint_orange()}</b>
				{m.ia06_hint_orange_text()}
			{/if}
		</p>
	</div>
</nav>
