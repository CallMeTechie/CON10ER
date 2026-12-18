<script lang="ts">
	import SecurityPanel from '#lib/components/SecurityPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_s_tokens() }]);
</script>

<svelte:head><title>{m.ia06_s_tokens()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_tokens()} subtitle={m.ia06_tokens_subtitle()} />
	<SecurityPanel part="tokens" />
</div>
