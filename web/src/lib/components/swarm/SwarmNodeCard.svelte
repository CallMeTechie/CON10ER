<script lang="ts">
	import '#lib/runtime-pages.css';
	import SwarmBar from './SwarmBar.svelte';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';
	import { reservedPercent, type SwarmNode } from '#lib/swarm.ts';

	let { node }: { node: SwarmNode } = $props();

	const ready = $derived(node.state === 'ready');
	const cpu = $derived(reservedPercent(node.reservedCpus, node.cpus));
	const ram = $derived(reservedPercent(node.reservedMemoryBytes, node.memoryBytes));
	const availClass: Record<string, string> = {
		active: 'text-[#0F766E]',
		pause: 'text-warning-ink',
		drain: 'text-[#92400E]'
	};
	const cpuText = $derived(
		m.swarm_cpu_of({
			reserved: formatNumber(node.reservedCpus, 2),
			total: formatNumber(node.cpus, 1)
		})
	);
	const ramText = $derived(
		m.swarm_ram_of({
			reserved: formatBytes(node.reservedMemoryBytes),
			total: formatBytes(node.memoryBytes)
		})
	);
</script>

<article class="design-lh card flex min-w-0 flex-col gap-2.5 rounded-xl p-3.5">
	<div class="flex items-start justify-between gap-1.5">
		<div class="flex min-w-0 flex-col gap-[3px]">
			<span class="truncate font-display text-sm font-bold">{node.name}</span>
			<span class="text-xs text-ink-muted">
				{node.role === 'manager' ? m.swarm_role_manager() : m.swarm_role_worker()}{node.leader
					? ` · ${m.swarm_leader()}`
					: ''}
			</span>
		</div>
		<span
			class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] whitespace-nowrap uppercase {ready
				? 'bg-chip-ok text-[#0F766E]'
				: 'bg-chip-error text-danger-ink'}"
		>
			<span class="size-1.5 rounded-full {ready ? 'bg-dot-ok' : 'bg-status-danger'}"></span>
			{node.state}
		</span>
	</div>
	<div class="flex justify-between text-xs">
		<span class="text-ink-muted">{m.swarm_availability()}</span>
		<span class="text-[11px] font-bold uppercase {availClass[node.availability] ?? ''}">
			{node.availability}
		</span>
	</div>
	<div class="flex flex-col gap-1 text-xs">
		<div class="flex justify-between" title={cpuText}>
			<span class="text-ink-muted">{m.swarm_cpu_reserved()}</span>
			<b class="tabular-nums">{cpu ?? '–'} %</b>
		</div>
		<SwarmBar value={cpu} label={m.swarm_cpu_reserved()} text={cpuText} />
		<div class="flex justify-between" title={ramText}>
			<span class="text-ink-muted">{m.swarm_ram_reserved()}</span>
			<b class="tabular-nums">{ram ?? '–'} %</b>
		</div>
		<SwarmBar value={ram} label={m.swarm_ram_reserved()} text={ramText} />
	</div>
	<span class="border-t border-line-soft pt-2 text-xs text-ink-muted">
		{node.tasks === 1
			? m.swarm_tasks_one()
			: m.swarm_tasks_count({ count: node.tasks })}{node.address ? ` · ${node.address}` : ''}
	</span>
</article>
