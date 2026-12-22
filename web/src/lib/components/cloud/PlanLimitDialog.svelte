<script lang="ts">
	import { ArrowRight, ExternalLink, Server, UsersRound } from '@lucide/svelte';
	import { goto } from '$app/navigation';
	import Modal from '../Modal.svelte';
	import UsageLine from './UsageLine.svelte';
	import { nextPlan, planLimit, planName, workspace } from '#lib/cloud.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { m } from '#lib/i18n.ts';

	// "Alle 3 Hosts deines Plans sind belegt" (B7): what is used, the next plan and the way to the
	// shop. Prices are only in the shop.
	const ws = $derived(workspace.value);
	const users = $derived(planLimit.resource === 'users');
	const limit = $derived(ws ? ws.limits[planLimit.resource] : 0);
	const next = $derived(ws ? nextPlan(ws, planLimit.resource) : undefined);
	const amount = (n: number) => (n < 0 ? m.cloud_unlimited() : String(n));
	const line = (l: { stacks: number; users: number }) =>
		m.cloud_lim_plan_line({ hosts: amount(l.stacks), users: amount(l.users) });

	function remove() {
		planLimit.open = false;
		void goto(users ? SETTINGS.users : '/hosts');
	}
</script>

<Modal
	bind:open={planLimit.open}
	title={users ? m.cloud_lim_users_title() : m.cloud_lim_hosts_title()}
	size="plan"
>
	{#if ws}
		{@const Icon = users ? UsersRound : Server}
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
						{users ? m.cloud_lim_users_head({ limit }) : m.cloud_lim_hosts_head({ limit })}
					</h3>
					<p class="text-[13px] leading-relaxed text-ink-muted">
						{#if !next}
							{m.cloud_lim_top_text()}
						{:else if users}
							{m.cloud_lim_users_text({
								plan: planName(ws.plan),
								limit,
								next: planName(next.plan)
							})}
						{:else}
							{m.cloud_lim_hosts_text({
								plan: planName(ws.plan),
								limit,
								next: planName(next.plan)
							})}
						{/if}
					</p>
				</div>
			</div>
			<div class="rounded-xl border border-line-soft bg-[#f8fafc] px-4 py-3.5">
				<UsageLine
					label={users ? m.cloud_users() : m.cloud_hosts()}
					used={ws.usage[planLimit.resource]}
					{limit}
				/>
			</div>
			{#if next}
				<div class="flex items-stretch gap-3 max-sm:flex-col">
					<div class="flex flex-1 flex-col gap-1 rounded-[10px] border border-line px-3.5 py-3">
						<span class="text-xs text-ink-faint">{m.cloud_lim_now()}</span>
						<b class="text-[13px]">{planName(ws.plan)}</b>
						<span class="text-xs text-ink-muted">{line(ws.limits)}</span>
					</div>
					<ArrowRight
						class="size-[18px] shrink-0 self-center text-ink-faint max-sm:rotate-90"
						aria-hidden="true"
					/>
					<div
						class="flex flex-[1.6] flex-col gap-1 rounded-[10px] border-2 border-brand-blue bg-select/50 px-3 py-2.5"
					>
						<span class="text-xs font-semibold text-brand-blue">{m.cloud_lim_next()}</span>
						<b class="text-[13px]">{planName(next.plan)}</b>
						<span class="text-xs text-ink-muted">
							{line(next.limits)} · {m.cloud_lim_price()}
						</span>
					</div>
				</div>
			{/if}
			<p class="text-xs leading-normal text-ink-faint">
				{users ? m.cloud_lim_users_note() : m.cloud_lim_hosts_note()}
			</p>
		</div>
	{/if}
	{#snippet footer()}
		<button
			type="button"
			class="btn mr-auto !px-0 text-brand-blue hover:underline"
			onclick={remove}
		>
			{users ? m.cloud_lim_users_remove() : m.cloud_lim_hosts_remove()}
		</button>
		<button type="button" class="btn btn-secondary" onclick={() => (planLimit.open = false)}>
			{m.common_cancel()}
		</button>
		<a class="btn btn-primary" href={ws?.upgradeUrl} target="_blank" rel="noopener">
			<ExternalLink class="size-4" aria-hidden="true" />{m.cloud_lim_upgrade()}
		</a>
	{/snippet}
</Modal>
