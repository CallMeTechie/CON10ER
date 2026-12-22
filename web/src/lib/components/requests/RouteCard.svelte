<script lang="ts">
	import LevelIcon from '../settings/LevelIcon.svelte';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { LEVELS, SETTINGS } from '#lib/settings-nav.ts';
	import { levelColour, type SupportRoute } from '#lib/supportrequests.ts';

	// "Wer hilft dir?" (0.6.0): the levels a request of this person travels through. Levels that
	// do not exist here are not shown; the one that gets it first is marked "hier".
	let { route }: { route: SupportRoute } = $props();

	const firstAdmin = $derived(route.levels.find((l) => l.current));
	const provider = $derived(route.levels.find((l) => l.level === 'provider'));
	const below = $derived(
		route.levels.filter((l) => l.level !== 'vendor' && l.level !== 'user').at(-1)
	);
	function title(l: SupportRoute['levels'][number]): string {
		switch (l.level) {
			case 'user':
				return m.sr06_you();
			case 'tenant':
				return m.sr06_admins_of({ tenant: l.name });
			case 'server':
				return meCloud() ? m.cloud_sr06_operator() : m.sr06_operator();
			default:
				return l.name;
		}
	}
	function sub(l: SupportRoute['levels'][number]): string {
		switch (l.level) {
			case 'provider':
				return m.sr06_your_provider();
			case 'server':
				return meCloud() ? m.cloud_sr06_operator_sub() : m.sr06_operator_sub();
			case 'vendor':
				return below?.level === 'server' || !below
					? m.sr06_vendor_sub_operator()
					: m.sr06_vendor_sub({ via: provider?.name ?? below.name });
			default:
				return l.people.join(', ');
		}
	}
</script>

<section class="card flex flex-col gap-3 px-[22px] py-5">
	<h2 class="font-display text-base font-bold">{m.sr06_who_helps()}</h2>
	<p class="text-[13px] leading-normal text-ink-muted">
		{firstAdmin?.level === 'tenant' ? m.sr06_who_text_admins() : m.sr06_who_text()}
	</p>
	<ol class="flex flex-col">
		{#each route.levels as l, i (l.level)}
			{@const lv = LEVELS[levelColour(l.level)]}
			{@const active = l.level === 'user' || l.current}
			{#if i > 0}
				<li class="ml-3 h-3 border-l-2 border-line" aria-hidden="true"></li>
			{/if}
			<li
				class="flex items-center gap-2.5 rounded-[10px] px-3 py-[9px] {l.current
					? `border-2 ${lv.frame} ${lv.bg}`
					: l.level === 'user'
						? `border bg-white ${lv.line}`
						: 'border border-dashed border-line-kbd bg-[#fafbfd]'}"
			>
				{#if active}
					<LevelIcon level={levelColour(l.level)} />
				{:else}
					<span
						class="grid size-7 shrink-0 place-items-center rounded-lg bg-line-strong text-white"
					>
						<LevelIcon level={levelColour(l.level)} size="sm" />
					</span>
				{/if}
				<span class="flex min-w-0 flex-1 flex-col gap-0.5">
					<b class="text-[13px] {active ? lv.text : 'text-ink-faint'}">{title(l)}</b>
					<span class="truncate text-xs text-ink-faint">
						{l.level === 'user' ? l.name : sub(l)}
					</span>
				</span>
				{#if l.current}
					<span
						class="rounded-full px-2 py-[3px] text-[11px] font-bold tracking-wide text-white uppercase {lv.fill}"
					>
						{m.sr06_here()}
					</span>
				{/if}
			</li>
		{/each}
	</ol>
	<p class="text-xs leading-normal text-ink-faint">
		{m.sr06_who_hint_a()}
		<a href={SETTINGS.myNotifications} class="text-brand-blue hover:underline">
			{m.sr06_who_hint_link()}
		</a>{m.sr06_who_hint_b()}
	</p>
</section>
