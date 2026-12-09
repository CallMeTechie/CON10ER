<script lang="ts">
	import { getLocale, locales, m, setLocale, type Locale } from '#lib/i18n.ts';

	// The choice is kept in localStorage by Paraglide; switching reloads the page.
	const current = getLocale();
	const names: Record<Locale, () => string> = {
		de: m.shell_language_de,
		en: m.shell_language_en
	};
</script>

<div
	role="group"
	aria-label={m.shell_language()}
	class="inline-flex h-[38px] shrink-0 items-center rounded-lg border border-line bg-card p-0.5"
	data-testid="language-switch"
>
	{#each locales as loc (loc)}
		<button
			type="button"
			lang={loc}
			title={names[loc]()}
			aria-label={names[loc]()}
			aria-pressed={loc === current}
			class="h-full rounded-md px-2.5 text-xs font-semibold tracking-wide uppercase transition-colors
				{loc === current ? 'bg-select text-brand-blue' : 'text-ink-faint hover:text-ink'}"
			onclick={() => loc !== current && setLocale(loc)}
		>
			{loc}
		</button>
	{/each}
</div>
