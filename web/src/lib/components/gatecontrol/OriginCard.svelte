<script lang="ts">
	import { Check } from '@lucide/svelte';
	import { m } from '#lib/i18n.ts';
	import { conflictText, type GateControlConflict } from '#lib/gatecontrol.ts';

	/**
	 * "Herkunft der Routen": how many routes this installation manages in GateControl and the
	 * hostnames or ports GateControl did not take over (conflicts from GET gatecontrol/conflicts).
	 */
	let {
		managed,
		conflicts,
		onrename,
		uiUrl
	}: {
		managed: number;
		/** GateControl itself, when a conflict has no link of its own. */
		uiUrl?: string;
		conflicts: GateControlConflict[];
		/** Opens the route of a conflict to choose another name or port. */
		onrename?: (c: GateControlConflict) => void;
	} = $props();
	const uid = $props.id();
	const real = $derived(conflicts.filter((c) => c.status === 'conflict'));
	const errors = $derived(conflicts.filter((c) => c.status !== 'conflict'));
</script>

<section class="card flex flex-col gap-2.5 rounded-xl p-[18px]" aria-labelledby="{uid}-t">
	<h2 id="{uid}-t" class="font-display text-base font-bold">{m.gc_origin_title()}</h2>
	<p class="flex items-start gap-2.5 text-[13px] leading-normal">
		<Check
			class="mt-0.5 size-3.5 flex-none text-success-ink"
			strokeWidth={2.6}
			aria-hidden="true"
		/>
		<span>
			<b>{managed === 1 ? m.gc_origin_routes_one() : m.gc_origin_routes({ count: managed })}</b>
			{m.gc_origin_text()}
		</span>
	</p>
	{#each [{ list: real, title: real.length === 1 ? m.gc_origin_conflicts_one() : m.gc_origin_conflicts( { count: real.length } ) }, { list: errors, title: errors.length === 1 ? m.gc_origin_errors_one() : m.gc_origin_errors( { count: errors.length } ) }] as group (group.title)}
		{#if group.list.length}
			<div
				class="flex flex-col gap-1.5 rounded-lg border border-[#f6ddb0] bg-[#fffaf0] px-3 py-2.5 text-[13px]"
			>
				<b class="text-[#92400e]">{group.title}</b>
				{#each group.list as c (c.hostname + (c.entryPort ?? ''))}
					<span>
						<span class="font-mono text-xs">
							{c.hostname}{c.kind === 'tcp' && c.entryPort ? `:${c.entryPort}` : ''}
						</span>
						{conflictText(c)}
					</span>
					<span class="flex flex-wrap gap-2.5">
						{#if c.uiUrl || uiUrl}
							<a
								href={c.uiUrl || uiUrl}
								target="_blank"
								rel="noopener noreferrer"
								class="font-semibold text-brand-blue"
							>
								{m.gc_conflict_view()}
							</a>
						{/if}
						{#if c.routeId && onrename}
							<button
								type="button"
								class="font-semibold text-brand-blue"
								onclick={() => onrename(c)}
							>
								{c.code === 'conflict_port'
									? m.gc_conflict_other_port()
									: m.gc_conflict_other_name()}
							</button>
						{/if}
					</span>
				{/each}
			</div>
		{/if}
	{/each}
	<p class="text-xs text-ink-muted">{m.gc_origin_protection()}</p>
</section>
