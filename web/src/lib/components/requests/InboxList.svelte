<script lang="ts">
	import { Search } from '@lucide/svelte';
	import StatusBadge from './StatusBadge.svelte';
	import LevelIcon from '../settings/LevelIcon.svelte';
	import { m } from '#lib/i18n.ts';
	import { LEVELS } from '#lib/settings-nav.ts';
	import {
		levelColour,
		levelLabel,
		whenShort,
		type SupportRequestLevel,
		type SupportRequestSummary
	} from '#lib/supportrequests.ts';

	// Support-Eingang (0.6.0): requests that reached the caller's levels, coloured by level
	// (Mandant indigo, Provider purple, Server orange, Hersteller red), filterable by level.
	let { items, current }: { items: SupportRequestSummary[]; current?: number } = $props();

	let filter = $state<SupportRequestLevel | undefined>();
	let query = $state('');

	const chips = $derived.by(() => {
		const out: { level: SupportRequestLevel; n: number }[] = [];
		for (const l of ['tenant', 'provider', 'server'] as SupportRequestLevel[]) {
			const has = items.some((r) => r.level === l || r.viewerLevel === l);
			if (has)
				out.push({ level: l, n: items.filter((r) => r.level === l && r.status !== 'done').length });
		}
		out.push({ level: 'vendor', n: items.filter((r) => r.status === 'vendor').length });
		return out;
	});
	const shown = $derived(
		items.filter(
			(r) =>
				(!filter || (filter === 'vendor' ? r.status === 'vendor' : r.level === filter)) &&
				(!query.trim() ||
					`#${r.number} ${r.subject} ${r.tenantName} ${r.requesterName}`
						.toLowerCase()
						.includes(query.trim().toLowerCase()))
		)
	);
	const chipLabel = (l: SupportRequestLevel) =>
		l === 'vendor' ? m.sr06_status_vendor() : l === 'server' ? m.sr06_chip_server() : levelLabel(l);
</script>

<div class="flex w-full flex-col gap-2.5 @main-lg:w-[350px] @main-lg:flex-none">
	<div class="flex flex-wrap gap-1.5" role="group" aria-label={m.sr06_filter()}>
		{#each chips as c (c.level)}
			{@const lv = LEVELS[levelColour(c.level)]}
			{@const on = filter === c.level}
			<button
				type="button"
				aria-pressed={on}
				class="inline-flex h-[30px] items-center gap-1.5 rounded-full border px-2.5 text-[12.5px] font-semibold {on
					? `${lv.fill} ${lv.frame} text-white`
					: `${lv.bg} ${lv.line} ${lv.text}`}"
				onclick={() => (filter = on ? undefined : c.level)}
			>
				<LevelIcon level={levelColour(c.level)} size="sm" />
				{chipLabel(c.level)}<b class="ml-0.5">{c.n}</b>
			</button>
		{/each}
	</div>
	<label
		class="flex h-[34px] items-center gap-2 rounded-lg border border-line bg-white px-3 focus-within:border-brand-blue"
	>
		<Search class="size-3.5 text-ink-faint" aria-hidden="true" />
		<input
			class="min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-ink-faint"
			placeholder={m.sr06_search()}
			aria-label={m.sr06_search()}
			bind:value={query}
		/>
	</label>
	{#if shown.length === 0}
		<p class="px-1 py-3 text-[13px] text-ink-muted">{m.sr06_inbox_empty()}</p>
	{/if}
	{#each shown as r (r.id)}
		{@const lv = LEVELS[levelColour(r.level)]}
		{@const sel = current === r.number}
		<a
			href="/help/inbox/{r.number}"
			class="flex flex-col gap-1 rounded-[10px] py-2.5 pr-3 pl-[13px] {lv.bar} {sel
				? `border-2 ${lv.frame} ${lv.bg}`
				: 'border border-line bg-white hover:bg-[#fafbfd]'}"
			aria-current={sel ? 'page' : undefined}
		>
			<span class="flex items-center justify-between gap-2">
				<span class="flex items-center gap-2">
					<span class="font-mono text-xs text-ink-faint">#{r.number}</span>
					<span
						class="inline-flex items-center gap-1.5 rounded-full border py-0.5 pr-2 pl-1 text-xs font-semibold {lv.bg} {lv.line} {lv.text}"
					>
						<LevelIcon level={levelColour(r.level)} size="sm" />
						{r.level === 'server' ? m.sr06_level_server_long() : levelLabel(r.level)}
					</span>
				</span>
				<StatusBadge status={r.status} />
			</span>
			<b class="text-[13px] {r.status === 'new' ? 'font-bold' : 'font-semibold'}">{r.subject}</b>
			<span class="text-xs text-ink-muted">{r.tenantName} › {r.requesterName}</span>
			<span class="text-xs text-ink-faint">
				{r.forwardedBy && r.forwardedAt
					? m.sr06_forwarded_by({ who: r.forwardedBy, when: whenShort(r.forwardedAt) })
					: whenShort(r.updatedAt)}
			</span>
		</a>
	{/each}
	<p
		class="rounded-lg border border-dashed border-[#e0a33b] bg-[#fffbeb] px-2.5 py-2 text-[12.5px] leading-normal text-[#7a2e0e]"
	>
		{m.sr06_legend_a()} <b class="text-lv-provider">{m.sr06_legend_purple()}</b>
		{m.sr06_legend_b()} <b class="text-lv-server">{m.sr06_legend_orange()}</b>
		{m.sr06_legend_c()}
	</p>
</div>
