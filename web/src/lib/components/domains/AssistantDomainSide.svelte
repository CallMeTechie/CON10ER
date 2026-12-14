<script lang="ts">
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import type { ApprovalRequest, AssistantUsage } from '#lib/approvals.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { recordView } from '#lib/stack-domains.ts';

	let {
		approval,
		usage
	}: {
		approval: ApprovalRequest;
		usage: AssistantUsage | undefined;
	} = $props();

	const uid = $props.id();
	/** The step for a person with the DNS records, if the plan has one that is not done. */
	const du = $derived.by(() => {
		const i = approval.steps.findIndex(
			(s) => s.human?.dnsRecords?.length && s.status !== 'succeeded' && s.status !== 'skipped'
		);
		return i < 0 ? undefined : { n: i + 1, step: approval.steps[i] };
	});
	const stackStep = $derived(approval.steps.find((s) => s.tool.startsWith('domains_')));
	/** Request for the REST example: the stack and the domain of the plan. */
	const example = $derived.by(() => {
		const args = (stackStep?.arguments ?? {}) as { stackId?: string; domain?: string };
		return {
			path: `/api/v1/stacks/${args.stackId ?? '{stackId}'}/domains`,
			domain: args.domain ?? 'shop.example.de'
		};
	});
	const tools = [
		'domains_propose',
		'domains_apply',
		'domains_get',
		'route_list',
		'certificate_list',
		'proxy_set_addresses'
	];
</script>

{#if du}
	<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="{uid}-wait">
		<h2 id="{uid}-wait" class="font-display text-base font-bold">{m.dom_side_wait_title()}</h2>
		<p class="text-[13px]">
			{m.dom_side_wait_step({
				n: du.n,
				text: du.step?.human?.instruction ?? du.step?.summary ?? ''
			})}
		</p>
		<ul class="flex flex-col gap-2">
			{#each du.step?.human?.dnsRecords ?? [] as r (r.name + r.type)}
				{@const rv = recordView(r.status)}
				<li class="flex items-center justify-between gap-2 text-xs">
					<span class="font-mono">{r.name} {r.type}</span>
					<DotLabel
						tone={rv.tone === 'warn' ? 'warn' : rv.tone}
						label={r.status === 'ok' ? rv.label : m.dom_side_not_visible()}
					/>
				</li>
			{/each}
		</ul>
		<p class="text-xs text-ink-muted">{m.dom_side_wait_hint()}</p>
		<a href="/domains/dns" class="text-[13px] font-semibold text-brand-blue hover:underline">
			{du.step?.human?.dnsProvider
				? m.par3_side_token_provider({ provider: du.step.human.dnsProvider })
				: m.dom_side_token()}
		</a>
	</section>
{/if}

<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="{uid}-frame">
	<h2 id="{uid}-frame" class="font-display text-base font-bold">{m.asst_frame_title()}</h2>
	<dl class="flex flex-col gap-2.5 text-[13px]">
		{#if usage}
			<div class="flex justify-between gap-3">
				<dt class="text-ink-muted">{m.dom_side_actions()}</dt>
				<dd>{m.dom_side_actions_value({ used: usage.used, limit: usage.limit })}</dd>
			</div>
			<div class="flex justify-between gap-3">
				<dt class="text-ink-muted">{m.asst2_backup_before()}</dt>
				<dd
					class="font-semibold {usage.backupBeforeChange ? 'text-success-ink' : 'text-ink-muted'}"
				>
					{usage.backupBeforeChange ? m.asst2_on() : m.asst2_off()}
				</dd>
			</div>
		{/if}
		<div class="flex justify-between gap-3">
			<dt class="text-ink-muted">{m.dom_side_dns_changes()}</dt>
			<dd>{m.dom_side_approval_needed()}</dd>
		</div>
	</dl>
</section>

<section class="card flex flex-col gap-3 p-[18px]" aria-labelledby="{uid}-mcp">
	<h2 id="{uid}-mcp" class="font-display text-base font-bold">{m.dom_side_mcp_title()}</h2>
	<p class="text-[13px] leading-normal text-ink-muted">{m.dom_side_mcp_text()}</p>
	<pre
		class="rounded-[10px] bg-brand-anthracite px-3.5 py-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-white"><span
			class="text-[#94a3b8]">POST</span
		> {example.path}
{`{ "domain": "${example.domain}",
  "apply": "plan" }`}</pre>
	<div class="flex flex-wrap gap-1.5">
		{#each tools as t (t)}
			<span class="rounded-md bg-page px-2 py-1 font-mono text-xs">{t}</span>
		{/each}
	</div>
</section>
