<script lang="ts">
	import { Check, TriangleAlert } from '@lucide/svelte';
	import { m } from '#lib/i18n.ts';
	import { usageText, type GateControlLicense } from '#lib/gatecontrol.ts';

	/** "Lizenz in GateControl": the license values the connection needs. */
	let { license }: { license: GateControlLicense | undefined } = $props();
	const uid = $props.id();

	const full = (u: { used: number; limit: number }) => u.limit >= 0 && u.used >= u.limit;
	const rows = $derived(
		license
			? [
					{
						label: m.gc_license_tokens(),
						value: license.apiTokens ? m.gc_license_included() : m.gc_license_missing(),
						ok: license.apiTokens
					},
					{
						label: m.gc_license_http(),
						value: usageText(license.httpRoutes),
						ok: !full(license.httpRoutes)
					},
					{
						label: m.gc_license_tcp(),
						value: license.gatewayTcpRouting ? usageText(license.l4Routes) : m.gc_license_missing(),
						ok: license.gatewayTcpRouting && !full(license.l4Routes)
					},
					{
						label: m.gc_license_gateways(),
						value: usageText(license.gatewayPeers),
						ok: !full(license.gatewayPeers)
					}
				]
			: []
	);
	const plan = $derived(
		license?.plan ? license.plan.charAt(0).toUpperCase() + license.plan.slice(1) : ''
	);
</script>

<section class="card flex flex-col gap-2.5 rounded-xl p-[18px]" aria-labelledby="{uid}-t">
	<div class="flex items-center justify-between gap-2">
		<h2 id="{uid}-t" class="font-display text-base font-bold">{m.gc_license_title()}</h2>
		{#if plan}
			<span class="rounded-md bg-select px-2 py-0.5 text-xs whitespace-nowrap text-brand-blue">
				{plan}
			</span>
		{/if}
	</div>
	<p class="text-xs leading-normal text-ink-muted">{m.gc_license_text()}</p>
	{#if license}
		<ul class="flex flex-col gap-2.5">
			{#each rows as r (r.label)}
				<li class="flex justify-between gap-2 text-[13px]">
					<span class="flex items-center gap-2">
						{#if r.ok}
							<Check class="size-3.5 text-success-ink" strokeWidth={2.5} aria-hidden="true" />
						{:else}
							<TriangleAlert class="size-3.5 text-warning-ink" aria-hidden="true" />
						{/if}
						{r.label}
					</span>
					<span class={r.ok ? 'text-ink-muted' : 'font-semibold text-warning-ink'}>{r.value}</span>
				</li>
			{/each}
		</ul>
	{:else}
		<p class="text-[13px] text-ink-muted">{m.gc_license_unknown()}</p>
	{/if}
</section>
