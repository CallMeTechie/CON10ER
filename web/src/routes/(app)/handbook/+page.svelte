<script lang="ts">
	import HandbookAsk from '#lib/components/HandbookAsk.svelte';
	import HandbookNav from '#lib/components/HandbookNav.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { handbookHref, loadHandbookIndex, type HandbookIndex } from '#lib/handbook.ts';
	import { session } from '#lib/session.svelte.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let index = $state<HandbookIndex | undefined>();
	let failure = $state('');

	useBreadcrumbs(() => [{ label: m.hb_nav() }]);

	$effect(() => {
		loadHandbookIndex().then(
			(i) => (index = i),
			(err) => (failure = errorMessage(err))
		);
	});
</script>

<svelte:head><title>{m.hb_nav()} · CON10ER</title></svelte:head>

<div
	class="grid items-start gap-6 @main-lg:grid-cols-[220px_minmax(0,1fr)] @main-xl:grid-cols-[220px_minmax(0,1fr)_250px]"
>
	<div class="hidden @main-lg:block"><HandbookNav {index} /></div>
	<div class="card flex min-w-0 flex-col gap-5 px-6 pt-7 pb-8 sm:px-9">
		<div class="flex flex-col gap-2">
			<h1 class="font-display text-[30px] leading-tight font-bold">{m.hb_home_title()}</h1>
			<p class="max-w-[68ch] text-[17px] leading-relaxed text-[#1f2937]">
				{meCloud() ? m.cloud_hb_intro() : m.hb_home_intro()}
			</p>
		</div>
		{#if failure}
			<Notice kind="error" title={m.hb_load_failed()}>{failure}</Notice>
		{:else if !index}
			<Spinner label={m.common_loading()} />
		{:else}
			<div class="grid gap-3 md:grid-cols-2">
				{#each index.chapters as c (c.slug)}
					<section
						id={c.slug}
						class="flex scroll-mt-20 flex-col gap-2 rounded-[10px] border border-line px-4 py-3.5"
						aria-labelledby="hbc-{c.slug}"
					>
						<h2 id="hbc-{c.slug}" class="font-display text-base font-bold">
							<a href={handbookHref(c.articles[0]?.slug ?? '')} class="hover:text-brand-blue">
								{c.title}
							</a>
						</h2>
						<ul class="flex flex-col gap-1">
							{#each c.articles as a (a.slug)}
								<li class="text-[13px] leading-snug">
									<a href={handbookHref(a.slug)} class="text-brand-blue hover:underline">
										{a.title}
									</a>
									{#if a.planned}
										<span class="ml-1 rounded bg-chip-neutral px-1.5 text-[11px] text-ink-muted">
											{m.hb_planned_badge()}
										</span>
									{/if}
								</li>
							{/each}
						</ul>
					</section>
				{/each}
			</div>
		{/if}
	</div>
	{#if session.can('assistant:use')}
		<div class="@main-lg:col-span-2 @main-xl:col-span-1">
			<HandbookAsk
				title={m.hb_ask_short()}
				text={m.hb_ask_text()}
				questions={[m.hb_home_q1(), m.hb_home_q2()]}
			/>
		</div>
	{/if}
</div>
