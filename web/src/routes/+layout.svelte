<script lang="ts">
	import '../app.css';
	import Toaster from '#lib/components/Toaster.svelte';
	import { getLocale } from '#lib/i18n.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	$effect(() => {
		document.documentElement.lang = getLocale();
	});
</script>

{@render children()}
<Toaster />
