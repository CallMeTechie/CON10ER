<script lang="ts">
	import { Check, Minus, X } from '@lucide/svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { m } from '#lib/i18n.ts';
	import type { EdgeWildcard, EdgeWildcardCheck } from '#lib/wildcards.ts';
	import type { DnsCheckItem, DnsCheckRow } from '#lib/dns.ts';

	/**
	 * Step 2 of the wildcard page (mock-WildcardCert): one row per record and one column per
	 * resolver and the provider's name server; RFC 2136 and the API of a provider show single steps.
	 */
	let {
		wildcard,
		check,
		checking
	}: { wildcard: EdgeWildcard; check: EdgeWildcardCheck | undefined; checking: boolean } = $props();

	function rowLabel(r: DnsCheckRow): string {
		if (r.type === 'CNAME') return 'CNAME _acme-challenge';
		return wildcard.method === 'cname' ? m.wc_row_txt_delegation() : m.wc_row_txt_own();
	}

	function rowState(r: DnsCheckRow): { tone: string; dot: string; text: string } {
		const different = r.cells.some((c) => c.state === 'different');
		if (r.type === 'TXT') {
			if (r.visible > 0)
				return { tone: 'text-success-ink', dot: 'bg-dot-ok', text: m.wc_probe_arrives() };
			return { tone: 'text-warning-ink', dot: 'bg-status-warning', text: m.wc_probe_missing() };
		}
		if (different && r.visible === 0)
			return { tone: 'text-danger-ink', dot: 'bg-status-danger', text: m.wc_row_different() };
		if (r.visible === r.total && r.total > 0)
			return { tone: 'text-success-ink', dot: 'bg-dot-ok', text: m.wc_row_everywhere() };
		if (r.visible > 0)
			return {
				tone: 'text-brand-blue',
				dot: 'bg-brand-blue',
				text: m.wc_row_partial({ visible: r.visible, total: r.total })
			};
		return { tone: 'text-warning-ink', dot: 'bg-status-warning', text: m.wc_row_none() };
	}

	const byApi = $derived(wildcard.method === 'provider_api');
	const failed = $derived(!check?.ok && !!check?.items.some((it) => it.state === 'error'));
	/** The message, unless the row above it already says the same. */
	const message = $derived(
		check?.items.some((it) => it.detail === check?.message) ? '' : check?.message
	);

	function itemLabel(it: DnsCheckItem): string {
		switch (it.id) {
			case 'access':
				return m.wc_item_access();
			case 'provider_zone':
				return m.wc_item_provider_zone({ zone: it.name ?? wildcard.zoneName ?? '' });
			case 'right':
				return m.wc_item_right();
			case 'cname':
				return m.wc_item_cname();
			case 'dns_server':
				return m.wc_item_dns_server();
			case 'delegation':
				return m.wc_item_delegation({ zone: it.name ?? '' });
			case 'zone':
				return m.wc_item_zone();
			case 'update':
				return byApi ? m.wc_item_update_api() : m.wc_item_update();
			case 'visible':
				return byApi ? m.wc_item_visible_api() : m.wc_item_visible();
			case 'cleanup':
				return m.wc_item_cleanup();
			default:
				return it.id;
		}
	}
	// Fixed templates (no inline styles under the CSP): 4 resolvers plus the provider's server.
	const tpl = $derived(
		(check?.servers.length ?? 5) >= 5
			? 'grid-cols-[230px_repeat(5,54px)_minmax(0,1fr)]'
			: 'grid-cols-[230px_repeat(4,54px)_minmax(0,1fr)]'
	);
</script>

<div class="overflow-hidden rounded-[10px] border border-line-strong">
	<div class="flex items-center justify-between bg-[#f4f7fc] px-3 py-[9px] text-[13px]">
		<b>{m.wc_step2()}</b>
		<span class="flex items-center gap-2 text-xs text-ink-muted">
			{#if checking}<Spinner />{/if}
			{byApi
				? m.wc_live_every_api()
				: wildcard.method === 'rfc2136'
					? m.wc_live_every_rfc()
					: m.wc_live_every()}
		</span>
	</div>
	{#if !check}
		<p class="border-t border-line-soft px-3 py-3 text-[13px] text-ink-muted">
			{m.wc_live_waiting()}
		</p>
	{:else}
		{#if check.rows.length > 0}
			<div class="overflow-x-auto">
				<div class="min-w-[620px]">
					<div class="grid {tpl} gap-1.5 px-3 py-2 text-[11px] font-semibold text-ink-muted">
						<span>{m.dns_col_entry()}</span>
						{#each check.servers as s (s.label + s.addr)}<span
								class="truncate"
								title={s.host ?? s.addr}
							>
								{s.label}
							</span>{/each}
						<span>{m.dns_col_state()}</span>
					</div>
					{#each check.rows as r, i (r.type + i)}
						{@const st = rowState(r)}
						<div
							class="grid {tpl} items-center gap-1.5 border-t border-line-soft px-3 py-[9px] text-[13px]"
						>
							<span class="font-mono text-xs">{rowLabel(r)}</span>
							{#each r.cells as c, j (j)}
								{#if c.state === 'ok'}
									<span
										class="grid size-[22px] place-items-center rounded-full bg-chip-ok text-success-ink"
									>
										<Check class="size-3" strokeWidth={3} aria-hidden="true" /><span
											class="sr-only"
										>
											{m.dns_cell_ok()}
										</span>
									</span>
								{:else if c.state === 'different' || (c.state === 'error' && c.error !== 'timeout')}
									<span
										class="grid size-[22px] place-items-center rounded-full bg-chip-error text-danger-ink"
										title={c.values?.join(', ') ?? c.error}
									>
										<X class="size-3" strokeWidth={3} aria-hidden="true" /><span class="sr-only">
											{c.state === 'different'
												? m.dns_cell_different({ values: c.values?.join(', ') ?? '' })
												: m.dns_cell_error({ error: c.error ?? '' })}
										</span>
									</span>
								{:else}
									<span
										class="grid size-[22px] place-items-center rounded-full bg-[#f1f3f7] text-ink-faint"
										title={c.error}
									>
										<Minus class="size-3" strokeWidth={3} aria-hidden="true" /><span
											class="sr-only"
										>
											{m.dns_cell_missing()}
										</span>
									</span>
								{/if}
							{/each}
							<span
								class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {st.tone}"
							>
								<span class="size-[7px] flex-none rounded-full {st.dot}" aria-hidden="true"></span>
								{st.text}
							</span>
						</div>
					{/each}
				</div>
			</div>
		{/if}
		{#each check.items as it (it.id)}
			<div
				class="flex items-center justify-between gap-3 border-t border-line-soft px-3 py-[9px] text-[13px]"
			>
				<span class="min-w-0">
					{itemLabel(it)}
					{#if it.server}<span class="font-mono text-xs text-ink-muted"> · {it.server}</span>{/if}
					{#if it.detail}<span class="block text-xs text-ink-muted">{it.detail}</span>{/if}
				</span>
				<span
					class="inline-flex flex-none items-center gap-1.5 text-xs font-semibold whitespace-nowrap {it.state ===
					'ok'
						? 'text-success-ink'
						: it.state === 'error'
							? 'text-danger-ink'
							: 'text-warning-ink'}"
				>
					<span
						class="size-[7px] rounded-full {it.state === 'ok'
							? 'bg-dot-ok'
							: it.state === 'error'
								? 'bg-status-danger'
								: 'bg-status-warning'}"
						aria-hidden="true"
					></span>
					{it.state === 'ok'
						? m.wc_item_ok()
						: it.state === 'error'
							? m.wc_item_error()
							: m.wc_item_wait()}
				</span>
			</div>
		{/each}
		{#if message}
			<p
				class="border-t border-line-soft px-3 py-2.5 text-[12.5px] {byApi && !failed
					? 'text-warning-ink'
					: 'text-danger-ink'}"
				role="status"
			>
				{message}
			</p>
		{/if}
	{/if}
</div>
