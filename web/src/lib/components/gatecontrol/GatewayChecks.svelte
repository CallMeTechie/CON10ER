<script lang="ts">
	import { Check, Minus, X } from '@lucide/svelte';
	import { m } from '#lib/i18n.ts';
	import { countedChecks, type GatewayCheck, type GatewayDetail } from '#lib/gatecontrol.ts';
	import type { DotTone } from '#lib/proxy.ts';

	/** The connection test of a gateway (GatewayDetail.checks), step 4 of the wizard. */
	let { detail, gcUrl, extended }: { detail: GatewayDetail; gcUrl: string; extended: boolean } =
		$props();
	const uid = $props.id();

	const g = $derived(detail.gateway);
	const checks = $derived(detail.checks.filter((c) => c.state !== 'skipped'));
	const counted = $derived(countedChecks(detail.checks));
	const ok = $derived(counted.filter((c) => c.state === 'ok').length);
	const port = $derived(g.endpointPort ?? 8443);

	function title(c: GatewayCheck): string {
		switch (c.id) {
			case 'gateway_to_gc':
				return m.gc_check_gw_gc();
			case 'gc_to_gateway':
				return m.gc_check_gc_gw();
			case 'networks':
				return m.gc_check_networks();
			case 'probe':
				return m.gc_check_probe();
			default:
				return m.gc_check_port({ port });
		}
	}
	// The URL the gateway talks to (GateControl's server URL) with its real scheme.
	function gwToGc(url: string | undefined): string {
		const u = url || gcUrl;
		const scheme = u.toLowerCase().startsWith('http://') ? 'HTTP' : 'HTTPS';
		return m.gc_check_gw_gc_detail({ scheme, url: u });
	}
	function sub(c: GatewayCheck): string {
		if (c.state === 'failed') return c.detail ?? '';
		if (c.state === 'unknown' && c.id !== 'networks' && c.id !== 'gateway_to_gc')
			return extended ? m.gc_check_not_tested() : m.gc_check_needs_v02();
		switch (c.id) {
			case 'gateway_to_gc':
				return c.state === 'unknown' ? m.gc_check_not_paired() : gwToGc(c.values?.[0]);
			case 'gc_to_gateway':
				if (g.mode === 'direct')
					return m.gc_check_gc_gw_direct({ endpoint: `${g.endpointHost ?? ''}:${port}` });
				return g.mode === 'local' ? m.gc_check_gc_gw_local() : m.gc_check_gc_gw_tunnel();
			case 'networks':
				return '';
			case 'probe':
				return m.gc_check_probe_detail();
			default:
				return m.gc_check_port_detail();
		}
	}
	function result(c: GatewayCheck): { tone: DotTone; text: string } {
		switch (c.state) {
			case 'ok': {
				if (c.id === 'probe' && c.values?.[0]) return { tone: 'ok', text: c.values[0] };
				if (c.id === 'port_outside') return { tone: 'ok', text: m.gc_check_port_ok() };
				const ms = c.latencyMs !== undefined ? ` · ${c.latencyMs} ms` : '';
				return { tone: 'ok', text: m.gc_check_ok() + ms };
			}
			case 'failed':
				return { tone: 'error', text: m.gc_check_failed() };
			default:
				return c.id === 'networks' && !c.values?.length
					? { tone: 'neutral', text: m.gc_check_not_needed() }
					: { tone: 'neutral', text: m.gc_check_unknown() };
		}
	}
	const ink: Record<DotTone, string> = {
		ok: 'text-success-ink',
		warn: 'text-[#92400e]',
		error: 'text-danger-ink',
		neutral: 'text-ink-muted',
		info: 'text-brand-blue'
	};
	const dot: Record<DotTone, string> = {
		ok: 'bg-dot-ok',
		warn: 'bg-status-warning',
		error: 'bg-status-danger',
		neutral: 'bg-dot-neutral',
		info: 'bg-brand-blue'
	};
</script>

<section class="overflow-hidden rounded-[10px] border border-line" aria-labelledby="{uid}-t">
	<div
		class="flex items-center justify-between gap-2 border-b border-line bg-brand-light px-3.5 py-2.5"
	>
		<h3 id="{uid}-t" class="text-xs font-semibold">{m.gc_check_title()}</h3>
		<span
			class="inline-flex items-center gap-1.5 text-xs font-semibold {ok === checks.length
				? 'text-success-ink'
				: 'text-ink-muted'}"
		>
			<span
				class="size-[7px] rounded-full {ok === counted.length ? 'bg-dot-ok' : 'bg-dot-neutral'}"
				aria-hidden="true"
			></span>
			{m.gc_check_summary({ ok, total: counted.length })}
		</span>
	</div>
	<ul>
		{#each checks as c (c.id)}
			{@const r = result(c)}
			<li class="flex items-start gap-3 border-t border-line-soft px-3.5 py-2.5 first:border-t-0">
				<span
					class="mt-0.5 grid size-5 flex-none place-items-center rounded-full {c.state === 'ok'
						? 'bg-chip-ok text-success-ink'
						: c.state === 'failed'
							? 'bg-chip-error text-danger-ink'
							: 'bg-chip-neutral text-ink-muted'}"
					aria-hidden="true"
				>
					{#if c.state === 'ok'}<Check
							class="size-3"
							strokeWidth={3}
						/>{:else if c.state === 'failed'}<X class="size-3" strokeWidth={3} />{:else}<Minus
							class="size-3"
							strokeWidth={3}
						/>{/if}
				</span>
				<span class="flex min-w-0 flex-1 flex-col gap-0.5">
					<b class="text-[13px]">{title(c)}</b>
					<span
						class="text-xs break-words {c.state === 'failed'
							? 'text-danger-ink'
							: 'text-ink-muted'}"
					>
						{#if c.id === 'networks' && c.values?.length}
							<span class="font-mono">{c.values.join(', ')}</span>
							· {c.state === 'failed' ? (c.detail ?? '') : m.gc_check_networks_detail()}
						{:else if c.id === 'networks'}
							{m.gc_step_networks_none()}
						{:else}
							{sub(c)}
						{/if}
					</span>
				</span>
				<span
					class="inline-flex flex-none items-center gap-1.5 text-xs font-semibold whitespace-nowrap {ink[
						r.tone
					]}"
				>
					<span class="size-[7px] rounded-full {dot[r.tone]}" aria-hidden="true"></span>{r.text}
				</span>
			</li>
		{/each}
	</ul>
</section>
