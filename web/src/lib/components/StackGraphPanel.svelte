<script lang="ts">
	import { ArrowRight, Database, HeartPulse, Network, ShieldAlert } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import StackServicesPanel from './StackServicesPanel.svelte';
	import type { StackDetail, StackOperation } from '#lib/api/client.ts';
	import { composeOutline, type ServiceOutline } from '#lib/compose-outline.ts';
	import type { Tone } from '#lib/containers.ts';
	import { m } from '#lib/i18n.ts';

	let {
		stack,
		compose,
		canDeploy,
		busy,
		onstarted
	}: {
		stack: StackDetail;
		/** Current editor content (may be unsaved). */
		compose: string;
		canDeploy: boolean;
		busy: boolean;
		onstarted: (op: StackOperation) => void;
	} = $props();

	const outline = $derived(composeOutline(compose));

	/** Services by start order: a service's column is one after the deepest dependency. */
	const columns = $derived.by(() => {
		const services = outline?.services ?? [];
		const byName = new Map(services.map((s) => [s.name, s]));
		const depth = new Map<string, number>();
		const visit = (s: ServiceOutline, seen: Set<string>): number => {
			const known = depth.get(s.name);
			if (known != null) return known;
			if (seen.has(s.name)) return 0;
			seen.add(s.name);
			let d = 0;
			for (const dep of s.dependsOn) {
				const t = byName.get(dep);
				if (t) d = Math.max(d, visit(t, seen) + 1);
			}
			depth.set(s.name, d);
			return d;
		};
		for (const s of services) visit(s, new Set());
		const cols: ServiceOutline[][] = [];
		for (const s of services) (cols[depth.get(s.name) ?? 0] ??= []).push(s);
		return cols.filter(Boolean);
	});

	function live(name: string): { tone: Tone; label: string } {
		const cs = stack.servicesDetail.find((s) => s.name === name)?.containers ?? [];
		if (cs.length === 0) return { tone: 'neutral', label: m.stk_graph_not_deployed() };
		const running = cs.filter((c) => c.state === 'running').length;
		if (running === cs.length) {
			const unhealthy = cs.some((c) => c.health === 'unhealthy');
			return unhealthy
				? { tone: 'warn', label: m.health_unhealthy() }
				: { tone: 'ok', label: m.stack_status_running() };
		}
		return running > 0
			? { tone: 'warn', label: m.stack_status_partial() }
			: { tone: 'neutral', label: m.stack_status_stopped() };
	}

	const dots: Record<Tone, string> = {
		ok: 'bg-dot-ok',
		info: 'bg-brand-cyan',
		warn: 'bg-status-warning',
		error: 'bg-status-danger',
		neutral: 'bg-dot-neutral'
	};
</script>

<div class="flex flex-col gap-5">
	<p class="text-[13px] text-ink-muted">{m.stk_graph_hint()}</p>
	{#if !outline}
		<Notice kind="warning">{m.stk_graph_unreadable()}</Notice>
	{:else if outline.services.length === 0}
		<div class="card p-6 text-sm text-ink-muted">{m.stk_plan_no_services()}</div>
	{:else}
		<div class="overflow-x-auto pb-1">
			<div class="flex min-w-max items-start gap-3">
				{#each columns as col, i (i)}
					{#if i > 0}
						<div class="flex self-stretch items-center text-ink-faint" aria-hidden="true">
							<ArrowRight class="size-5" />
						</div>
					{/if}
					<div class="flex w-64 flex-col gap-3">
						<p class="label-caps">{m.stk_graph_level({ n: i + 1 })}</p>
						{#each col as s (s.name)}
							{@const st = live(s.name)}
							<article class="card flex flex-col gap-2.5 p-4" aria-label={s.name}>
								<div class="flex items-center justify-between gap-2">
									<h3 class="truncate font-semibold">{s.name}</h3>
									<span class="inline-flex items-center gap-1.5 text-xs text-ink-muted">
										<span class="size-2 rounded-full {dots[st.tone]}" aria-hidden="true"></span>
										{st.label}
									</span>
								</div>
								<p class="truncate font-mono text-xs text-ink-faint" title={s.image}>
									{s.image ?? (s.build ? m.stk_graph_build() : '–')}
								</p>
								{#if s.ports.length}
									<div class="flex flex-wrap gap-1.5">
										{#each s.ports as p, j (j)}
											<span class="rounded-md bg-line-soft px-1.5 py-0.5 font-mono text-[11px]">
												{p}
											</span>
										{/each}
									</div>
								{/if}
								{#if s.volumes.length}
									<ul class="flex flex-col gap-1 text-xs text-ink-muted">
										{#each s.volumes as v, j (j)}
											<li class="flex items-center gap-1.5">
												<Database class="size-3.5 shrink-0" aria-hidden="true" />
												<span class="truncate font-mono" title={v}>{v}</span>
											</li>
										{/each}
									</ul>
								{/if}
								{#if s.dependsOn.length}
									<p class="text-xs text-ink-muted">
										{m.stk_plan_depends({ names: s.dependsOn.join(', ') })}
									</p>
								{/if}
								{#if s.privileged || s.healthcheck}
									<div class="flex flex-wrap gap-1.5">
										{#if s.privileged}
											<span
												class="inline-flex items-center gap-1 rounded-full bg-chip-warn px-2 py-0.5 text-[11px] font-semibold text-warning-ink"
											>
												<ShieldAlert class="size-3" aria-hidden="true" />privileged
											</span>
										{/if}
										{#if s.healthcheck}
											<span
												class="inline-flex items-center gap-1 rounded-full bg-chip-ok px-2 py-0.5 text-[11px] font-semibold text-success-ink"
											>
												<HeartPulse class="size-3" aria-hidden="true" />{m.stk_graph_healthcheck()}
											</span>
										{/if}
									</div>
								{/if}
							</article>
						{/each}
					</div>
				{/each}
			</div>
		</div>
		{#if outline.volumes.length || outline.networks.length}
			<div class="flex flex-wrap gap-x-8 gap-y-2 text-[13px] text-ink-muted">
				{#if outline.volumes.length}
					<span class="inline-flex items-center gap-1.5">
						<Database class="size-4" aria-hidden="true" />{m.stk_graph_volumes()}:
						<span class="font-mono text-ink">{outline.volumes.join(', ')}</span>
					</span>
				{/if}
				{#if outline.networks.length}
					<span class="inline-flex items-center gap-1.5">
						<Network class="size-4" aria-hidden="true" />{m.stk_graph_networks()}:
						<span class="font-mono text-ink">{outline.networks.join(', ')}</span>
					</span>
				{/if}
			</div>
		{/if}
	{/if}

	<section class="flex flex-col gap-3" aria-labelledby="stk-graph-containers">
		<h2 id="stk-graph-containers" class="font-display text-base font-bold">
			{m.stk_graph_containers()}
		</h2>
		<StackServicesPanel {stack} {canDeploy} {busy} {onstarted} />
	</section>
</div>
