<script lang="ts">
	import { Headset } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import LevelBadge from '#lib/components/settings/LevelBadge.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Support-Zugänge (0.6.0): rules for "Ansicht übernehmen" and remote support follow with
	// waves B and C; until then the page says so instead of showing switches that do nothing.
	useBreadcrumbs(() => [{ label: m.ia06_s_support_access() }]);
</script>

<svelte:head><title>{m.ia06_s_support_access()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_support_access()} subtitle={m.ia06_support_access_subtitle()} />
	<section class="card flex flex-col gap-2 p-6" aria-labelledby="sa-views">
		<h2 id="sa-views" class="font-display text-base font-bold">{m.ia06_sa_views_title()}</h2>
		<p class="text-sm text-ink-muted">{m.ia06_sa_views_empty()}</p>
	</section>
	<section class="card flex flex-col gap-3 p-6" aria-labelledby="sa-remote">
		<div class="flex flex-wrap items-center justify-between gap-3">
			<h2 id="sa-remote" class="font-display text-base font-bold">{m.ia06_sa_remote_title()}</h2>
			<LevelBadge level="vendor" text={m.ia06_remote()} />
		</div>
		<div
			class="flex items-start gap-3 rounded-[10px] border border-lv-vendor-line bg-lv-vendor-bg p-4 text-sm"
		>
			<Headset class="mt-0.5 size-4 shrink-0 text-lv-vendor" aria-hidden="true" />
			<p class="text-ink-muted">{m.ia06_sa_remote_empty()}</p>
		</div>
	</section>
</div>
