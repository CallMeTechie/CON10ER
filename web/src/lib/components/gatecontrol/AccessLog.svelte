<script lang="ts">
	import { m } from '#lib/i18n.ts';
	import { timeText } from '#lib/gatecontrol.ts';
	import type { ProxyAccessEntry } from '#lib/proxy.ts';

	/** "Zugriffslog aus GateControl": the newest requests of the routes of this installation. */
	let {
		entries,
		error,
		offline = []
	}: {
		entries: ProxyAccessEntry[];
		error?: string;
		/** Hosts whose gateway is offline: their 502 answers say so. */
		offline?: string[];
	} = $props();
	const uid = $props.id();

	function tone(status: number): string {
		if (status >= 500) return 'text-[#f87171]';
		if (status >= 400) return 'text-[#fbbf24]';
		return 'text-[#5eead4]';
	}
	function where(e: ProxyAccessEntry): string {
		switch (e.note) {
			case 'auth':
				return m.gc_log_auth();
			case 'ip_denied':
				return m.gc_log_ip_denied();
			case 'offline':
				return m.gc_log_offline({ host: e.environmentName ?? '' });
		}
		if (e.status === 401 && !e.note) return m.gc_log_auth();
		if (e.status === 502 && e.environmentId && offline.includes(e.environmentId))
			return m.gc_log_offline({ host: e.environmentName ?? '' });
		return [e.environmentName, e.target].filter(Boolean).join(' · ');
	}
</script>

<section class="overflow-hidden rounded-xl bg-term-bar" aria-labelledby="{uid}-t">
	<div
		class="flex flex-wrap justify-between gap-2 border-b border-nav-line px-4 py-3 text-[#e2e8f0]"
	>
		<h2 id="{uid}-t" class="text-sm font-bold">{m.gc_log_title()}</h2>
		<span class="text-xs text-nav-muted">{m.gc_log_scope()}</span>
	</div>
	<div class="overflow-x-auto px-4 py-3 font-mono text-xs leading-[1.8] text-term-ink">
		{#if error}
			<p class="text-[#fbbf24]">{error}</p>
		{:else}
			<table class="border-collapse">
				<caption class="sr-only">{m.gc_log_title()}</caption>
				<tbody>
					{#each entries as e, i (i)}
						<tr>
							<td class="pr-4 whitespace-nowrap">{timeText(e.time)}</td>
							<td class="pr-4 {tone(e.status)}">{e.status}</td>
							<td class="pr-6 whitespace-nowrap">
								{e.host}{e.path && e.path !== '/' ? e.path : ''}
							</td>
							<td class="whitespace-nowrap">{where(e)}</td>
						</tr>
					{:else}
						<tr><td class="text-nav-muted">{m.gc_log_empty()}</td></tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</div>
</section>
