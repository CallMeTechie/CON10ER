<script lang="ts">
	import { ShieldCheck } from '@lucide/svelte';
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import { api, call } from '#lib/api/client.ts';
	import { getLocale, m } from '#lib/i18n.ts';
	import { toneDot, toneText, wildcardState, type EdgeWildcardList } from '#lib/wildcards.ts';

	/** Side card of "DNS & Zertifikate": the wildcard certificates of CON10ER Edge (M36). */
	let list = $state<EdgeWildcardList | undefined>();
	$effect(() => {
		call(api.GET('/edge/wildcards'))
			.then((l) => (list = l))
			.catch(() => (list = undefined));
	});
	const locale = $derived(getLocale() === 'en' ? 'en-GB' : 'de-DE');
</script>

<section class="card flex flex-col gap-2.5 px-[18px] py-4" aria-labelledby="wc-aside">
	<div class="flex items-center justify-between gap-2">
		<b id="wc-aside" class="flex items-center gap-2 text-sm">
			<ShieldCheck class="size-4 text-brand-blue" aria-hidden="true" />{m.wc_dns_aside_title()}
		</b>
		<EditionBadge edition="pro" />
	</div>
	<p class="text-[13px] leading-[1.6] text-ink-muted">{m.wc_dns_aside_text()}</p>
	{#if list && list.items.length > 0}
		<ul class="flex flex-col gap-1 text-[12.5px]">
			{#each list.items as w (w.id)}
				{@const st = wildcardState(w, locale)}
				<li class="flex flex-wrap items-center justify-between gap-2">
					<a
						href={`/domains/dns/wildcard?domain=${encodeURIComponent(w.domain)}`}
						class="font-mono"
					>
						*.{w.domain}
					</a>
					<span class="inline-flex items-center gap-1.5 font-semibold {toneText[st.tone]}">
						<span class="size-[7px] rounded-full {toneDot[st.tone]}" aria-hidden="true"
						></span>{st.text}
					</span>
				</li>
			{/each}
		</ul>
	{/if}
	<a href="/domains/dns/wildcard" class="text-[13px] font-semibold text-brand-blue">
		{m.wc_dns_aside_link()}
	</a>
</section>
