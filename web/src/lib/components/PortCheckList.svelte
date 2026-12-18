<script lang="ts">
	import { handbookHref } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';
	import {
		hintsOf,
		holderLink,
		holderText,
		portArticle,
		portLabel,
		probeNote,
		stateDot,
		stateLabel,
		type PortCheck,
		type PortCheckEntry
	} from '#lib/portcheck.ts';

	// Result of the port check for some host ports (install page: one field; stack plan
	// and preview: all). Busy ports name who holds them; hints link the handbook.
	let {
		check,
		entries,
		envId,
		checking = false,
		showHints = true,
		howto = false,
		onsuggest
	}: {
		check: PortCheck;
		entries: PortCheckEntry[];
		envId: string;
		/** A newer check is running: the shown result may be stale. */
		checking?: boolean;
		showHints?: boolean;
		/** Link "how the check works" below the list. */
		howto?: boolean;
		/** Offer the next free port (install form). */
		onsuggest?: (port: number) => void;
	} = $props();

	const hints = $derived(showHints ? hintsOf(entries) : []);
	const note = $derived(
		entries.some((e) => e.state === 'unknown' && !e.detail) ? probeNote(check) : ''
	);
	const suggestion = $derived(
		entries.find((e) => e.state === 'busy' && e.suggestion)?.suggestion ?? undefined
	);
</script>

<div class="flex flex-col gap-1.5 text-xs leading-normal {checking ? 'opacity-60' : ''}">
	<ul class="flex flex-col gap-1" aria-label={m.pc_title()}>
		{#each entries as e, i (i)}
			{@const by = e.state === 'busy' ? holderText(e) : ''}
			{@const link = e.state === 'busy' ? holderLink(envId, e) : undefined}
			<li class="flex items-start gap-2">
				<span class="mt-[5px] size-2 shrink-0 rounded-full {stateDot(e)}" aria-hidden="true"></span>
				<span class="min-w-0 break-words">
					<span class="font-mono font-semibold">{portLabel(e)}</span>
					{#if e.service && !e.param}<span class="text-ink-muted"> ({e.service})</span>{/if}
					<span
						class="font-semibold {e.state === 'busy'
							? 'text-danger-ink'
							: e.state === 'unknown'
								? 'text-ink-muted'
								: 'text-success-ink'}"
					>
						{stateLabel(e)}
					</span>{#if by}{' '}{#if link}<a
								href={link}
								class="font-semibold text-brand-blue hover:underline"
							>
								{by}
							</a>{:else}<span>{by}</span>{/if}{/if}
					{#if e.detail && e.state !== 'free'}
						<span class="block font-mono text-[11px] break-all text-ink-faint">{e.detail}</span>
					{/if}
				</span>
			</li>
		{/each}
	</ul>
	{#if note}
		<p class="text-ink-muted">{note}</p>
	{/if}
	{#if suggestion && onsuggest}
		<button
			type="button"
			class="self-start font-semibold text-brand-blue hover:underline"
			onclick={() => onsuggest(suggestion)}
		>
			{m.pc_suggest({ port: suggestion })}
		</button>
	{/if}
	{#each hints as h (h.code)}
		<p class="text-ink-muted">
			{h.text}
			{#each h.links as l, i (l.anchor)}
				{i > 0 ? ' · ' : ' '}<a
					href={handbookHref(`${portArticle}#${l.anchor}`)}
					class="font-semibold whitespace-nowrap text-brand-blue hover:underline"
				>
					{l.label}
				</a>
			{/each}
		</p>
	{/each}
	{#if howto}
		<a
			href={handbookHref(`${portArticle}#port-belegt`)}
			class="self-start font-semibold text-brand-blue hover:underline"
		>
			{m.pc_howto()}
		</a>
	{/if}
</div>
