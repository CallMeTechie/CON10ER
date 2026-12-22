<script lang="ts">
	import { ExternalLink } from '@lucide/svelte';
	import StatusChip from '../StatusChip.svelte';
	import UsageLine from './UsageLine.svelte';
	import { planName, stateLabel, STATE_TONE, type CloudWorkspace } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Plan and usage. `start` is the card of the start page (name, state, button), `line` the one
	 * below a list ("Dein Plan · Cloud Start" with a link).
	 */
	let {
		ws,
		look = 'line',
		note
	}: { ws: CloudWorkspace; look?: 'start' | 'line'; note?: string } = $props();
</script>

<section class="card flex flex-col gap-3.5 p-[18px]">
	{#if look === 'start'}
		<div class="flex items-center justify-between gap-2.5">
			<h2 class="font-display text-[15px] font-bold">{planName(ws.plan)}</h2>
			<StatusChip small tone={STATE_TONE[ws.state]} label={stateLabel(ws.state)} />
		</div>
	{:else}
		<div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
			<h2 class="font-display text-[15px] font-bold">
				{m.cloud_your_plan({ plan: planName(ws.plan) })}
			</h2>
			<a
				href={ws.upgradeUrl}
				target="_blank"
				rel="noopener"
				class="text-[13px] font-semibold text-brand-blue hover:underline"
			>
				{m.cloud_more_stacks()}
			</a>
		</div>
	{/if}
	<div class={look === 'line' && note ? 'grid gap-4 sm:grid-cols-2' : 'flex flex-col gap-3'}>
		<UsageLine label={m.nav_stacks()} used={ws.usage.stacks} limit={ws.limits.stacks} />
		<UsageLine label={m.cloud_users()} used={ws.usage.users} limit={ws.limits.users} />
	</div>
	{#if note}<p class="text-xs text-ink-faint">{note}</p>{/if}
	{#if look === 'start'}
		<a
			href={ws.upgradeUrl}
			target="_blank"
			rel="noopener"
			class="btn btn-secondary btn-sm justify-center text-ink max-sm:hidden"
		>
			{m.cloud_manage_plan()}<ExternalLink class="size-3.5" aria-hidden="true" />
		</a>
	{/if}
</section>
