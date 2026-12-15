<script lang="ts">
	import { ExternalLink } from '@lucide/svelte';
	import GcBadge from './GcBadge.svelte';
	import { dateText } from '#lib/gatecontrol.ts';
	import { m } from '#lib/i18n.ts';
	import type { ProxySettings } from '#lib/proxy.ts';

	/**
	 * "Zertifikate (GateControl)" of "DNS & Zertifikate": GateControl gets and renews the
	 * certificates; CON10ER only shows the account, the count and problems, with a link.
	 */
	let { settings, uiUrl }: { settings: ProxySettings; uiUrl?: string } = $props();
	const uid = $props.id();
</script>

<section class="card flex flex-col gap-2.5 rounded-xl p-5" aria-labelledby="{uid}-t">
	<div class="flex items-center justify-between gap-2">
		<h2 id="{uid}-t" class="font-display text-[17px] font-bold">{m.gcb_certs_title()}</h2>
		<GcBadge label="GateControl" />
	</div>
	<p class="text-[13px] leading-[1.6] text-ink-muted">{m.gcb_certs_text()}</p>
	<dl
		class="grid grid-cols-[120px_minmax(0,1fr)] gap-x-3 gap-y-1.5 border-t border-line-soft pt-3 text-[13px]"
	>
		<dt class="text-ink-muted">{m.gc_certs_account()}</dt>
		<dd class="font-mono text-xs leading-5">{settings.acme?.email || '–'}</dd>
		<dt class="text-ink-muted">{m.gc_certs_env()}</dt>
		<dd>
			{settings.acme
				? settings.acme.staging
					? m.gc_certs_staging()
					: m.gc_certs_production()
				: '–'}
		</dd>
		<dt class="text-ink-muted">{m.px_stat_certs()}</dt>
		<dd>
			{settings.nextRenewal
				? m.gc_certs_count_next({
						count: settings.certificates,
						date: dateText(settings.nextRenewal)
					})
				: String(settings.certificates)}
		</dd>
		<dt class="text-ink-muted">{m.gc_certs_problems()}</dt>
		<dd>
			{#if settings.problems}
				<span class="inline-flex items-center gap-1.5 text-xs font-semibold text-danger-ink">
					<span class="size-[7px] rounded-full bg-status-danger" aria-hidden="true"></span>
					{settings.problems}
				</span>
			{:else}
				<span class="inline-flex items-center gap-1.5 text-xs font-semibold text-success-ink">
					<span class="size-[7px] rounded-full bg-dot-ok" aria-hidden="true"></span>
					{m.gc_certs_none()}
				</span>
			{/if}
		</dd>
	</dl>
	{#if uiUrl}
		<a
			href={uiUrl}
			target="_blank"
			rel="noopener noreferrer"
			class="inline-flex items-center gap-1.5 text-[13px] font-semibold text-brand-blue"
		>
			{m.gc_def_change_in_gc_cap()}<ExternalLink class="size-[13px]" aria-hidden="true" />
		</a>
	{/if}
</section>
