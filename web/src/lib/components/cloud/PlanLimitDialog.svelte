<script lang="ts">
	import { ArrowRight, ExternalLink, Layers, UsersRound } from '@lucide/svelte';
	import { goto } from '$app/navigation';
	import Modal from '../Modal.svelte';
	import UsageLine from './UsageLine.svelte';
	import {
		nextPlan,
		planLimit,
		planLine,
		planName,
		planShort,
		workspace
	} from '#lib/cloud.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { m } from '#lib/i18n.ts';

	// "Du nutzt schon alle 3 Stacks": what is used, the next plan and the way to the shop. Prices
	// are only in the shop.
	const ws = $derived(workspace.value);
	const users = $derived(planLimit.resource === 'users');
	const limit = $derived(ws ? ws.limits[planLimit.resource] : 0);
	const next = $derived(ws ? nextPlan(ws, planLimit.resource) : undefined);
	const what = $derived(planLimit.what);
	const Icon = $derived(users ? UsersRound : Layers);
	const title = $derived(
		users ? m.cloud_lim_users_title() : what ? m.cloud_start_app({ name: what }) : m.cloud_new()
	);
	const text = $derived.by(() => {
		if (!ws) return '';
		if (!next) return m.cloud_lim_top_text();
		if (users)
			return m.cloud_lim_users_text({ plan: planName(ws.plan), limit, next: planName(next.plan) });
		return what ? m.cloud_lim_stacks_text({ name: what }) : m.cloud_lim_stacks_text_any();
	});

	function remove() {
		planLimit.open = false;
		void goto(users ? SETTINGS.users : '/stacks');
	}
</script>

<Modal bind:open={planLimit.open} {title} size="plan">
	{#if ws}
		<div class="flex flex-col gap-4 py-1">
			<div class="flex items-start gap-3.5">
				<span
					class="grid size-11 shrink-0 place-items-center rounded-xl bg-chip-warn text-warning-ink"
					aria-hidden="true"
				>
					<Icon class="size-[22px]" />
				</span>
				<div class="flex min-w-0 flex-col gap-1.5">
					<h3 class="font-display text-[17px] leading-snug font-bold">
						{users ? m.cloud_lim_users_head({ limit }) : m.cloud_lim_stacks_head({ limit })}
					</h3>
					<p class="text-[13px] leading-relaxed text-ink-muted">{text}</p>
				</div>
			</div>
			<div class="flex flex-col gap-3 rounded-xl border border-line-soft bg-[#f8fafc] px-4 py-3.5">
				<UsageLine label={m.nav_stacks()} used={ws.usage.stacks} limit={ws.limits.stacks} />
				<UsageLine label={m.cloud_users()} used={ws.usage.users} limit={ws.limits.users} />
			</div>
			{#if next}
				<div class="flex items-stretch gap-3 max-sm:flex-col">
					<div class="flex flex-1 flex-col gap-1 rounded-[10px] border border-line px-3.5 py-3">
						<span class="text-xs text-ink-faint">{m.cloud_lim_now()}</span>
						<b class="text-[13px]">{planName(ws.plan)}</b>
						<span class="text-xs text-ink-muted">{planLine(ws)}</span>
					</div>
					<ArrowRight
						class="size-[18px] shrink-0 self-center text-ink-faint max-sm:rotate-90"
						aria-hidden="true"
					/>
					<div
						class="flex flex-[1.4] flex-col gap-1 rounded-[10px] border-2 border-brand-blue bg-[#F4F7FC] px-3 py-2.5"
					>
						<span class="text-xs font-semibold text-brand-blue">{m.cloud_lim_next()}</span>
						<b class="text-[13px]">{planName(next.plan)}</b>
						<span class="text-xs text-ink-muted">{planLine(next)}</span>
					</div>
				</div>
				<p class="text-xs leading-normal text-ink-faint">
					{users ? m.cloud_lim_users_note() : m.cloud_lim_stacks_note()}
				</p>
			{/if}
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost sm:mr-auto" onclick={remove}>
			{users ? m.cloud_lim_users_remove() : m.cloud_lim_stacks_remove()}
		</button>
		<button
			type="button"
			class="btn btn-secondary text-ink"
			onclick={() => (planLimit.open = false)}
		>
			{m.common_cancel()}
		</button>
		{#if next}
			<a class="btn btn-primary" href={ws?.upgradeUrl} target="_blank" rel="noopener">
				{m.cloud_lim_switch({ plan: planShort(next.plan) })}
				<ExternalLink class="size-4" aria-hidden="true" />
			</a>
		{/if}
	{/snippet}
</Modal>
