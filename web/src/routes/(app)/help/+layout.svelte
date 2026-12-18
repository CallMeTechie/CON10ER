<script lang="ts">
	import HelpHeader from '#lib/components/help/HelpHeader.svelte';
	import { useCrumbPrefix } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import type { LayoutProps } from './$types';

	// Hilfe & Support (0.6.0): handbook, status, support bundle and contact in one place.
	let { children }: LayoutProps = $props();
	useCrumbPrefix(() => [{ label: m.ia06_nav_help(), href: '/help' }]);
</script>

<div class="flex flex-col gap-5">
	<HelpHeader />
	{@render children()}
</div>
