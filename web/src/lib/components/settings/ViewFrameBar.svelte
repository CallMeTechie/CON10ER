<script lang="ts">
	import {
		Building2,
		Clock,
		Eye,
		Headset,
		LogOut,
		Mail,
		Network,
		Pencil,
		Server,
		ShoppingBag,
		UserRound,
		Wrench
	} from '@lucide/svelte';
	import { LEVELS } from '#lib/settings-nav.ts';
	import { viewFrame } from '#lib/viewframe.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Bar above the top bar while someone works in a borrowed view (waves B and C).
	const f = $derived(viewFrame.current);
	const chipIcon = { eye: Eye, pencil: Pencil, clock: Clock };
	const levelIcon = {
		me: UserRound,
		tenant: Building2,
		provider: Network,
		server: Server,
		vendor: Headset,
		shop: ShoppingBag
	};
	const LIcon = $derived(f ? levelIcon[f.level] : UserRound);
</script>

{#if f}
	<div
		class="view-stripes sticky top-0 z-40 flex min-h-[52px] shrink-0 flex-wrap items-center gap-x-3.5 gap-y-2 px-[18px] py-2.5 text-sm text-white {LEVELS[
			f.level
		].fill}"
		role="status"
		aria-label={f.label}
	>
		<span class="grid size-[30px] shrink-0 place-items-center rounded-lg bg-white/20">
			<LIcon class="size-[17px]" strokeWidth={2} aria-hidden="true" />
		</span>
		<span class="min-w-0 text-[14.5px]">
			{#if f.parts}
				{#each f.parts as part, i (i)}{#if part.bold}<b>
							{part.text}
						</b>{:else}{part.text}{/if}{/each}
			{:else}
				{f.label}
			{/if}
		</span>
		{#each f.chips ?? [] as chip, i (i)}
			{@const Icon = chipIcon[chip.icon]}
			<span
				class="inline-flex items-center gap-1.5 rounded-full bg-white/[.18] px-2.5 py-[3px] text-[12.5px] font-semibold whitespace-nowrap"
			>
				<Icon class="size-3.5" strokeWidth={2.2} aria-hidden="true" />{chip.text}
			</span>
		{/each}
		<span class="ml-auto flex flex-wrap items-center gap-2">
			{#each f.actions ?? [] as a (a.label)}
				<button
					type="button"
					class="inline-flex h-8 items-center gap-1.5 rounded-[7px] px-3 text-[13px] font-semibold whitespace-nowrap {a.solid
						? `bg-white ${LEVELS[f.level].text}`
						: 'bg-white/[.16] text-white hover:bg-white/25'}"
					onclick={a.onclick}
				>
					{#if a.icon === 'wrench'}<Wrench
							class="size-[15px]"
							strokeWidth={2.2}
							aria-hidden="true"
						/>{:else if a.icon === 'mail'}<Mail
							class="size-[15px]"
							strokeWidth={2.2}
							aria-hidden="true"
						/>{/if}
					{a.label}
				</button>
			{/each}
			{#if f.end}
				<button
					type="button"
					class="inline-flex h-8 items-center gap-1.5 rounded-[7px] bg-white px-3 text-[13px] font-semibold whitespace-nowrap {LEVELS[
						f.level
					].text}"
					onclick={f.end}
				>
					<LogOut
						class="size-[15px] -scale-x-100"
						strokeWidth={2.2}
						aria-hidden="true"
					/>{f.endLabel ?? m.ia06_view_end()}
				</button>
			{/if}
		</span>
	</div>
{/if}
