<script lang="ts">
	import { envStatusReason } from '#lib/environments.ts';
	import { Cpu, MemoryStick, Server } from '@lucide/svelte';
	import HostStatsPanel from './HostStatsPanel.svelte';
	import StatusChip from './StatusChip.svelte';
	import type { Environment, HostStats } from '#lib/api/client.ts';
	import { envKindLabel, envStatusLabel, envStatusTone } from '#lib/environments.ts';
	import { formatBytes, m } from '#lib/i18n.ts';

	let {
		env,
		stats,
		statsFailed,
		stacks
	}: {
		env: Environment;
		stats?: HostStats;
		statsFailed?: string;
		/** Number of managed stacks on the host, when known. */
		stacks?: number;
	} = $props();

	const counts = $derived(env.containers);
	const pct = (n: number) => (counts && counts.total > 0 ? (n / counts.total) * 100 : 0);
	const titleId = $props.id();
</script>

<article class="card flex flex-col gap-5 p-6" aria-labelledby={titleId}>
	<div class="flex items-start justify-between gap-4">
		<div class="flex min-w-0 items-center gap-3">
			<span class="grid size-10 shrink-0 place-items-center rounded-lg bg-select text-brand-blue">
				<Server class="size-5" aria-hidden="true" />
			</span>
			<div class="min-w-0">
				<h3 id={titleId} class="truncate font-semibold">{env.name}</h3>
				<p class="text-xs text-ink-faint">
					{envKindLabel(env)}
					{#if env.os}· {env.os}{/if}{#if env.architecture}/{env.architecture}{/if}
				</p>
			</div>
		</div>
		<StatusChip tone={envStatusTone(env)} label={envStatusLabel(env)} />
	</div>

	{#if env.status !== 'online' && env.statusMessage}
		<p class="text-sm {env.status === 'pending' ? 'text-ink-muted' : 'text-danger-ink'}">
			{envStatusReason(env)}
		</p>
	{/if}

	<dl class="grid grid-cols-3 gap-4 text-sm">
		<div>
			<dt class="label-caps">{m.env_docker()}</dt>
			<dd class="mt-1 font-mono text-[13px]">{env.dockerVersion ?? '–'}</dd>
		</div>
		<div>
			<dt class="label-caps flex items-center gap-1">
				<Cpu class="size-3" aria-hidden="true" />{m.env_cpu()}
			</dt>
			<dd class="mt-1">{env.cpus != null ? m.env_cpus({ count: env.cpus }) : '–'}</dd>
		</div>
		<div>
			<dt class="label-caps flex items-center gap-1">
				<MemoryStick class="size-3" aria-hidden="true" />{m.env_memory()}
			</dt>
			<dd class="mt-1">{formatBytes(env.memoryBytes)}</dd>
		</div>
	</dl>

	{#if env.status === 'online' && (stats || statsFailed !== undefined)}
		<HostStatsPanel {stats} failed={statsFailed} />
	{/if}

	{#if counts}
		<div class="flex flex-col gap-3">
			<div class="flex flex-wrap items-baseline justify-between gap-2">
				<span class="label-caps">
					{m.nav_containers()}
					<span class="ml-1 font-display text-[15px] text-ink normal-case">{counts.total}</span>
				</span>
				<a
					href="/containers?env={encodeURIComponent(env.id)}"
					class="text-sm font-semibold text-brand-blue hover:underline"
				>
					{m.env_show_containers()}
				</a>
			</div>
			<ul class="flex flex-wrap gap-x-4 gap-y-1.5 text-xs font-semibold tracking-wide uppercase">
				<li class="flex items-center gap-1.5">
					<span class="size-2 rounded-full bg-dot-ok" aria-hidden="true"></span>
					{counts.running === 1
						? m.fx050_env_running_one()
						: m.env_count_running({ count: counts.running })}
				</li>
				<li class="flex items-center gap-1.5">
					<span class="size-2 rounded-full bg-brand-cyan" aria-hidden="true"></span>
					{m.env_count_paused({ count: counts.paused })}
				</li>
				<li class="flex items-center gap-1.5">
					<span class="size-2 rounded-full bg-dot-neutral" aria-hidden="true"></span>
					{m.env_count_stopped({ count: counts.stopped })}
				</li>
			</ul>
			<div class="flex h-1.5 overflow-hidden rounded-full bg-line-soft" aria-hidden="true">
				<div class="bg-dot-ok" style="width:{pct(counts.running)}%"></div>
				<div class="bg-brand-cyan" style="width:{pct(counts.paused)}%"></div>
				<div class="bg-dot-neutral" style="width:{pct(counts.stopped)}%"></div>
			</div>
		</div>
	{/if}

	{#if stacks !== undefined}
		<div class="flex flex-wrap items-baseline justify-between gap-2 border-t border-line-soft pt-4">
			<span class="label-caps">
				{m.nav_stacks()}
				<span class="ml-1 font-display text-[15px] text-ink normal-case">{stacks}</span>
			</span>
			<a
				href="/stacks?env={encodeURIComponent(env.id)}"
				class="text-sm font-semibold text-brand-blue hover:underline"
			>
				{m.env_show_stacks()}
			</a>
		</div>
	{/if}
</article>
