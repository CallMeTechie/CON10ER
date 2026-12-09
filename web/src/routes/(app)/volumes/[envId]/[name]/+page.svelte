<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import FileBrowser from '#lib/components/FileBrowser.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { envStatusReason } from '#lib/environments.ts';
	import { m } from '#lib/i18n.ts';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
	const env = $derived(data.env);
	const name = $derived(data.name);
	const volumesHref = $derived(`/volumes?env=${encodeURIComponent(env.id)}`);

	useBreadcrumbs(() => [{ label: m.nav_volumes(), href: volumesHref }, { label: name }]);

	/** Keeps the browsed directory in the URL, so reloads and links return to it. */
	function onPath(p: string) {
		const url = new URL(page.url.href);
		url.searchParams.set('path', p);
		void goto(url, { replace: true, shallow: true });
	}
</script>

<svelte:head><title>{name} · {m.nav_volumes()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={name} subtitle={m.volume_files_subtitle({ host: env.name })} />

	{#if env.status !== 'online'}
		<Notice kind="warning" title={m.containers_host_not_online({ name: env.name })}>
			{envStatusReason(env)}
			<a href={volumesHref} class="ml-1 font-semibold text-brand-blue underline">
				{m.volume_files_back()}
			</a>
		</Notice>
	{:else}
		<FileBrowser
			target={{ kind: 'volume', envId: env.id, id: name }}
			initialPath={page.url.searchParams.get('path') ?? '/'}
			onpathchange={onPath}
		/>
	{/if}
</div>
