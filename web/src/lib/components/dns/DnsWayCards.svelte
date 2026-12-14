<script lang="ts">
	import { m } from '#lib/i18n.ts';

	type Way = 'provider' | 'authoritative';

	/** The two ways as radio cards: large with pros and cons (wizard), compact (settings). */
	let {
		value,
		name,
		large = false,
		disabled = false,
		onchange
	}: {
		value: Way;
		name: string;
		large?: boolean;
		disabled?: boolean;
		onchange: (w: Way) => void;
	} = $props();

	const ways = $derived([
		{
			id: 'provider' as Way,
			title: large ? m.dns_way_provider_title() : m.dns_way_provider_short(),
			text: large ? m.dns_way_provider_text() : m.dns_way_provider_compact(),
			pros: [m.dns_way_provider_pro1(), m.dns_way_provider_pro2()],
			cons: [m.dns_way_provider_con1(), m.dns_way_provider_con2()],
			recommended: false
		},
		{
			id: 'authoritative' as Way,
			title: m.dns_way_auth_title(),
			text: large ? m.dns_way_auth_text() : m.dns_way_auth_compact(),
			pros: [m.dns_way_auth_pro1(), m.dns_way_auth_pro2()],
			cons: [m.dns_way_auth_con1(), m.dns_way_auth_con2()],
			recommended: large
		}
	]);
</script>

<div class="grid gap-3.5 sm:grid-cols-2" role="radiogroup" aria-label={m.dns_way_label()}>
	{#each ways as w (w.id)}
		{@const on = value === w.id}
		<label
			class="flex cursor-pointer flex-col rounded-xl {large ? 'gap-2.5' : 'gap-1'} {on
				? 'border-2 border-brand-blue bg-[#f4f7fc] ' + (large ? 'p-[15px]' : 'px-[13px] py-[11px]')
				: 'border border-line bg-white ' + (large ? 'p-4' : 'px-3.5 py-3')}
				{disabled ? 'cursor-not-allowed opacity-60' : ''}"
		>
			<span class="flex items-center justify-between gap-2">
				<span class="flex items-center gap-2.5">
					<input
						type="radio"
						{name}
						checked={on}
						{disabled}
						class="m-0 accent-brand-blue"
						onchange={() => onchange(w.id)}
					/>
					<b class={large ? 'text-[15px]' : 'text-[13.5px]'}>{w.title}</b>
				</span>
				{#if w.recommended}
					<span
						class="rounded-full bg-chip-ok px-2 py-[3px] text-[11px] font-bold tracking-[.04em] text-success-ink"
					>
						{m.dns_recommended()}
					</span>
				{/if}
			</span>
			<span
				class={large
					? 'text-[13px] leading-[1.6] text-[#1f2937]'
					: 'pl-[26px] text-xs leading-[1.5] text-ink-muted'}
			>
				{w.text}
			</span>
			{#if large}
				<ul class="flex flex-col gap-1 text-[13px] leading-[1.5]">
					{#each w.pros as p (p)}<li class="flex gap-2">
							<b class="text-success-ink" aria-hidden="true">+</b><span>
								<span class="sr-only">{m.dns_pro()}</span>{p}
							</span>
						</li>{/each}
					{#each w.cons as c (c)}<li class="flex gap-2">
							<b class="text-danger-ink" aria-hidden="true">−</b><span>
								<span class="sr-only">{m.dns_con()}</span>{c}
							</span>
						</li>{/each}
				</ul>
			{/if}
		</label>
	{/each}
</div>
