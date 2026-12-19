<script lang="ts">
	import { Check, Minus, X } from '@lucide/svelte';
	import type { DnsZoneCheck } from '#lib/dns.ts';
	import { rowState } from '#lib/dns.ts';
	import { m } from '#lib/i18n.ts';

	/** Live check across resolvers: one row per record, one column per server. */
	let { check, zone }: { check: DnsZoneCheck; zone: string } = $props();

	function rel(name: string): string {
		const p = zone.indexOf('.');
		const parent = p < 0 ? zone : zone.slice(p + 1);
		return name.endsWith('.' + parent) ? name.slice(0, -parent.length - 1) : name;
	}
</script>

<div class="overflow-x-auto">
	<table class="w-full border-separate border-spacing-0 text-[13px]">
		<thead>
			<tr class="text-left text-[11.5px] font-semibold text-ink-muted">
				<th scope="col" class="border-b border-line px-3 py-2">{m.dns_col_entry()}</th>
				{#each check.servers as s (s.label + s.addr)}
					<th scope="col" class="border-b border-line px-2 py-2 font-medium">{s.label}</th>
				{/each}
				<th scope="col" class="border-b border-line px-3 py-2">{m.dns_col_state()}</th>
			</tr>
		</thead>
		<tbody>
			{#each check.rows as r (r.name + r.type)}
				{@const st = rowState(r)}
				<tr>
					<th
						scope="row"
						class="border-b border-line-soft px-3 py-2.5 text-left font-mono text-xs font-normal"
					>
						{r.type}
						{rel(r.name)}
					</th>
					{#each r.cells as c, i (i)}
						<td class="border-b border-line-soft px-2 py-2.5">
							{#if c.state === 'ok'}
								<span
									class="grid size-5 place-items-center rounded-full bg-chip-ok text-success-ink"
								>
									<Check class="size-3" strokeWidth={3} aria-hidden="true" /><span class="sr-only">
										{m.dns_cell_ok()}
									</span>
								</span>
							{:else if c.state === 'error'}
								<span
									class="grid size-5 place-items-center rounded-full bg-chip-error text-danger-ink"
									title={c.error}
								>
									<X class="size-3" strokeWidth={3} aria-hidden="true" /><span class="sr-only">
										{m.dns_cell_error({ error: c.error ?? '' })}
									</span>
								</span>
							{:else}
								<span
									class="grid size-5 place-items-center rounded-full bg-chip-neutral text-ink-faint"
									title={c.values?.join(', ')}
								>
									<Minus class="size-3" strokeWidth={3} aria-hidden="true" /><span class="sr-only">
										{c.state === 'different'
											? m.dns_cell_different({ values: c.values?.join(', ') ?? '' })
											: m.dns_cell_missing()}
									</span>
								</span>
							{/if}
						</td>
					{/each}
					<td
						class="border-b border-line-soft px-3 py-2.5 text-[12.5px] font-semibold whitespace-nowrap"
					>
						<span
							class="mr-1.5 inline-block size-[7px] rounded-full {st === 'done'
								? 'bg-dot-ok'
								: st === 'partial'
									? 'bg-brand-blue'
									: 'bg-status-warning'}"
							aria-hidden="true"
						></span>
						<span
							class={st === 'done'
								? 'text-success-ink'
								: st === 'partial'
									? 'text-brand-blue'
									: 'text-warning-ink'}
						>
							{st === 'done'
								? m.dns_row_done()
								: st === 'partial'
									? m.dns_row_partial({ visible: r.visible, total: r.total })
									: m.dns_row_none()}
						</span>
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
</div>
