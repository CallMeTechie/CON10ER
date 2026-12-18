<script lang="ts">
	import { page } from '$app/state';
	import { helpTabOf, helpTabs } from '#lib/help-support.ts';
	import { m } from '#lib/i18n.ts';
	import { supportInbox } from '#lib/supportinbox.svelte.ts';
	import { canSupportInbox } from '#lib/supportrequests.ts';

	// Tabs of Hilfe & Support as links: the handbook keeps its own addresses (0.6.0).
	const tabs = $derived(helpTabs.filter((t) => !t.visible || t.visible()));
	const current = $derived(helpTabOf(page.url.pathname)?.href);
	$effect(() => {
		if (canSupportInbox()) void supportInbox.refresh();
	});
</script>

<nav class="no-print -mb-px overflow-x-auto border-b border-line" aria-label={m.ia06_help_tabs()}>
	<ul class="flex min-w-max gap-1">
		{#each tabs as t (t.href)}
			<li>
				<a
					href={t.href}
					class="-mb-px inline-flex items-center border-b-2 px-3.5 py-2.5 text-sm {current ===
					t.href
						? 'border-brand-blue font-semibold text-brand-blue'
						: 'border-transparent font-medium text-ink-muted hover:text-ink'}"
					aria-current={current === t.href ? 'page' : undefined}
				>
					{t.label()}
					{#if t.badge && t.badge() > 0}
						<span
							class="ml-1.5 rounded-full bg-[#fbbf24] px-[7px] py-px text-[11px] leading-tight font-bold text-ink"
						>
							{t.badge()}
						</span>
					{/if}
				</a>
			</li>
		{/each}
	</ul>
</nav>
