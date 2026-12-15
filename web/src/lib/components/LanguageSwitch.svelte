<script lang="ts">
	import { getLocale, locales, m, setLocale, type Locale } from '#lib/i18n.ts';

	// The choice is kept in localStorage by Paraglide; switching reloads the page.
	// "topbar" is the segmented control of the header (mockup TopbarV3).
	let { variant = 'plain' }: { variant?: 'plain' | 'topbar' } = $props();
	const current = getLocale();
	const names: Record<Locale, () => string> = {
		de: m.shell_language_de,
		en: m.shell_language_en
	};
</script>

<div
	role="group"
	aria-label={m.shell_language()}
	class="inline-flex h-[38px] shrink-0 items-center rounded-lg border border-line {variant ===
	'topbar'
		? 'gap-0.5 bg-brand-light p-[3px]'
		: 'bg-card p-0.5'}"
	data-testid="language-switch"
>
	{#each locales as loc (loc)}
		<button
			type="button"
			lang={loc}
			title={names[loc]()}
			aria-label={names[loc]()}
			aria-pressed={loc === current}
			class="h-full rounded-md px-2.5 text-xs tracking-wide uppercase transition-colors
				{variant === 'topbar'
				? loc === current
					? 'bg-white font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
					: 'font-medium text-ink-muted hover:text-ink'
				: loc === current
					? 'bg-select font-semibold text-brand-blue'
					: 'font-semibold text-ink-faint hover:text-ink'}"
			onclick={() => loc !== current && setLocale(loc)}
		>
			{loc}
		</button>
	{/each}
</div>
