<script lang="ts">
	import { Palette } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Provider › Branding (0.6.0): own logo and colour for the provider's customers follow later;
	// until then the page says so instead of showing fields that do nothing.
	useBreadcrumbs(() => [{ label: m.vb06_s_branding() }]);
</script>

<svelte:head><title>{m.vb06_s_branding()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.vb06_s_branding()} subtitle={m.vb06_branding_subtitle()} />
	<section class="card flex items-start gap-3 p-6">
		<Palette class="mt-0.5 size-5 shrink-0 text-lv-provider" aria-hidden="true" />
		<div class="flex flex-col gap-1 text-sm">
			<b>{m.vb06_branding_soon()}</b>
			<p class="text-ink-muted">{m.vb06_branding_soon_text()}</p>
		</div>
	</section>
</div>
