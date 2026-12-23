<script lang="ts">
	import { page } from '$app/state';
	import {
		ChevronRight,
		Package,
		RefreshCw,
		Server,
		Sparkles,
		TriangleAlert,
		Flag,
		X
	} from '@lucide/svelte';
	import AssessmentCard from '#lib/components/AssessmentCard.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type ModuleFinding,
		type ModuleFindingPage,
		type ModuleRun,
		type ScanModuleInfo
	} from '#lib/api/client.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { hostSection, resultLabel } from '#lib/scanmods.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';
	import LinesDiff from './LinesDiff.svelte';
	import ModuleExceptionDialog from './ModuleExceptionDialog.svelte';

	let {
		environments,
		info,
		report = $bindable(),
		onscan
	}: {
		environments: Environment[];
		info: ScanModuleInfo | undefined;
		report?: ModuleRun | undefined;
		onscan: (envId: string) => void;
	} = $props();

	const docker = $derived(environments.filter((e) => e.runtime !== 'kubernetes'));
	let envId = $state(page.url.searchParams.get('host') ?? '');
	let data = $state<ModuleFindingPage | undefined>();
	let all = $state<ModuleFindingPage | undefined>();
	let previous = $state<ModuleRun | undefined>();
	let schedule = $state<{ description: string; nextRunAt?: string } | undefined>();
	let failure = $state('');
	let open = $state<string>('2');
	let expanded = $state<Record<string, boolean>>({});
	let selected = $state('');
	let excOpen = $state(false);
	let excRev = $state(0);

	$effect(() => {
		if (!envId && docker[0]) envId = docker[0].id;
	});

	async function load() {
		try {
			// Score of every host for the chips, then the checks of the chosen host.
			all = await call(
				api.GET('/scan-modules/{module}/findings', {
					params: { path: { module: 'host' }, query: { status: 'all', result: 'fail', limit: 1 } }
				})
			);
			if (!envId) return;
			const [d, runs, sched] = await Promise.all([
				call(
					api.GET('/scan-modules/{module}/findings', {
						params: {
							path: { module: 'host' },
							query: { environmentId: envId, status: 'all', limit: 1000 }
						}
					})
				),
				call(
					api.GET('/scan-modules/runs', {
						params: { query: { module: 'host', targetId: envId, limit: 5 } }
					})
				),
				call(api.GET('/schedules', { params: { query: { environmentId: envId } } })).catch(() => [])
			]);
			data = d;
			previous = runs.items.filter((r) => r.status === 'succeeded')[1];
			const s = sched.find(
				(x) =>
					x.jobType === 'module_scan' &&
					(x.target as Record<string, unknown>)?.module === 'host' &&
					x.enabled
			);
			schedule = s ? { description: s.description, nextRunAt: s.nextRunAt } : undefined;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 30_000);
	$effect(() => {
		void envId;
		data = undefined;
		void refresh();
	});

	const run = $derived(data?.runs[0]);
	$effect(() => {
		report = run;
	});
	const score = $derived(run?.score ?? data?.score);
	const delta = $derived(
		score && previous?.score ? score.percent - previous.score.percent : undefined
	);
	const scoreOf = (id: string) => all?.runs.find((r) => r.environmentId === id)?.score?.percent;

	// 2.2 before 2.14: compare the parts of a check ID as numbers.
	function idOrder(a: string, b: string): number {
		const pa = a.split('.').map(Number);
		const pb = b.split('.').map(Number);
		for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
			const d = (pa[i] ?? 0) - (pb[i] ?? 0);
			if (d) return d;
		}
		return 0;
	}
	const liveRestore = $derived(
		(data?.items ?? []).find((f) => f.ruleId === '2.15')?.result === 'pass'
	);
	const sections = $derived.by(() => {
		const by = new Map<string, ModuleFinding[]>();
		for (const f of data?.items ?? []) {
			const s = f.section ?? '';
			by.set(s, [...(by.get(s) ?? []), f]);
		}
		return [...by.entries()]
			.toSorted((a, b) => Number(a[0]) - Number(b[0]))
			.map(([id, checks]) => {
				const n = (r: string) => checks.filter((c) => c.result === r).length;
				checks.sort((a, b) => idOrder(a.ruleId, b.ruleId));
				return {
					id,
					checks,
					ok: n('pass'),
					warn: n('warn'),
					fail: n('fail'),
					other: n('na') + n('info')
				};
			});
	});
	const current = $derived(
		(data?.items ?? []).find((f) => `${f.runId}/${f.seq}` === selected) ??
			(selected === '-'
				? undefined
				: ((data?.items ?? []).find((f) => f.result === 'fail' && f.section === open) ??
					(data?.items ?? []).find((f) => f.result === 'fail')))
	);
	const badge: Record<string, string> = {
		pass: 'bg-chip-ok text-success-ink',
		warn: 'bg-chip-warn text-[#92400e]',
		fail: 'bg-chip-error text-danger-ink',
		na: 'bg-chip-neutral text-[#6b7488]',
		info: 'bg-chip-neutral text-[#6b7488]'
	};
	const envName = (id: string) => environments.find((e) => e.id === id)?.name ?? id;

	function askPlan(f: ModuleFinding) {
		assistantDock.ask(
			m.sm_ask_host({ id: f.ruleId, title: f.title, host: envName(f.environmentId) })
		);
	}
</script>

{#snippet bar(ok: number, warn: number, fail: number, other: number, cls = '')}
	{@const t = Math.max(ok + warn + fail + other, 1)}
	<div class="flex h-2 overflow-hidden rounded bg-line-soft {cls}" aria-hidden="true">
		<i class="block h-2 bg-dot-ok" style="width:{(ok / t) * 100}%"></i>
		<i class="block h-2 bg-status-warning" style="width:{(warn / t) * 100}%"></i>
		<i class="block h-2 bg-danger-strong" style="width:{(fail / t) * 100}%"></i>
		<i class="block h-2 bg-line-kbd" style="width:{(other / t) * 100}%"></i>
	</div>
{/snippet}

<div class="flex flex-col gap-3">
	<div class="flex flex-wrap items-center gap-2">
		{#each docker as e (e.id)}
			{@const p = scoreOf(e.id)}
			<button
				type="button"
				class="inline-flex h-[34px] items-center gap-2 rounded-lg border px-3 text-[13px] whitespace-nowrap {envId ===
				e.id
					? 'border-brand-blue bg-[#f4f7fc] font-semibold'
					: 'border-line-kbd bg-white'}"
				aria-pressed={envId === e.id}
				onclick={() => {
					envId = e.id;
					selected = '';
				}}
			>
				<Server
					class="size-3.5 {envId === e.id ? 'text-brand-blue' : 'text-ink-faint'}"
					aria-hidden="true"
				/>{e.name}
				{#if p != null}<span class="font-normal text-ink-faint">· {p} %</span>{/if}
			</button>
		{/each}
		<span class="grow"></span>
		<span class="text-xs text-ink-faint">
			CIS Docker Benchmark 1.6 ·
			{#if schedule}
				{schedule.description}{schedule.nextRunAt
					? ' · ' + m.sm_next_run({ when: formatDateTime(schedule.nextRunAt) })
					: ''}
			{:else}
				<a href="{SETTINGS.tenantScanning}?tab=schedule" class="text-brand-blue hover:underline">
					{m.sm_no_schedule()}
				</a>
			{/if}
		</span>
		<button
			type="button"
			class="btn btn-secondary btn-sm"
			disabled={!envId || !info?.usable}
			onclick={() => onscan(envId)}
		>
			<RefreshCw class="size-3.5" aria-hidden="true" />{m.sm_btn_check_now()}
		</button>
	</div>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if !data}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else if !run || !score}
		<div class="card px-6 py-10 text-center text-sm text-ink-muted">{m.sm_no_runs()}</div>
	{:else}
		<div class="grid grid-cols-[300px_repeat(4,minmax(0,1fr))_minmax(0,1.2fr)] items-stretch gap-3">
			<section class="card flex flex-col gap-1.5 px-4 py-3.5">
				<span class="text-[12.5px] font-semibold text-ink-muted">
					{m.sm_k_result({ when: formatDateTime(run.startedAt) })}
				</span>
				<div class="flex items-baseline gap-2.5">
					<span class="font-display text-[26px] font-bold">{score.percent} %</span>
					{#if delta != null}
						<span
							class="text-xs font-semibold {delta >= 0 ? 'text-success-ink' : 'text-danger-ink'}"
						>
							{m.sm_k_delta({ delta: (delta >= 0 ? '+' : '') + delta })}
						</span>
					{/if}
				</div>
				{@render bar(score.pass, score.warn, score.fail, score.na + score.info)}
			</section>
			{#each [[m.sm_k_pass(), score.pass, m.sm_k_of( { n: score.total } ), 'text-success-ink'], [m.sm_k_warn(), score.warn, m.sm_k_manual(), 'text-warning-ink'], [m.sm_k_fail(), score.fail, m.sm_k_daemon( { n: score.daemonFail } ), 'text-danger-ink'], [m.sm_k_na(), score.na + score.info, m.sm_k_na_hint(), 'text-[#6b7488]']] as [l, v, s, c] (l)}
				<section class="card flex flex-col gap-1.5 px-4 py-3.5">
					<span class="text-[12.5px] font-semibold text-ink-muted">{l}</span>
					<span class="font-display text-[26px] font-bold {c}">{v}</span>
					<span class="text-xs text-ink-faint">{s}</span>
				</section>
			{/each}
			<section class="card flex flex-col gap-1.5 px-4 py-3.5">
				<span class="flex items-center gap-2 text-[12.5px] font-semibold text-ink-muted">
					<Package class="size-3.5 text-brand-blue" aria-hidden="true" />{m.sm_k_quota()}
				</span>
				{#if info && info.licence.kind === 'packs'}
					<span class="font-display text-[26px] font-bold">
						{info.licence.remaining}<span class="font-sans text-[13px] font-medium text-ink-muted">
							{m.sm_k_of({ n: info.licence.quota })}
						</span>
					</span>
					<span class="text-xs text-ink-faint">{m.sm_k_quota_left()}</span>
				{:else}
					<span class="font-display text-[26px] font-bold">∞</span>
					<span class="text-xs text-ink-faint">{m.sm_k_quota_flat()}</span>
				{/if}
			</section>
		</div>

		<AssessmentCard
			kind="module"
			rev={excRev}
			id={run.id}
			question={m.assess_question_host({ host: envName(run.environmentId), id: run.id })}
		/>

		<div class="flex min-h-0 items-stretch gap-4">
			<section class="card min-w-0 flex-1 overflow-hidden">
				<table class="w-full text-[13px]">
					<caption class="sr-only">{m.sm_mod_host()}</caption>
					<tbody>
						{#each sections as s (s.id)}
							{@const isOpen = open === s.id}
							<tr class="border-b border-line-soft {isOpen ? 'bg-[#fafbfd]' : ''}">
								<td class="w-px py-2 pr-1.5 pl-3.5">
									<button
										type="button"
										class="grid size-5 place-items-center"
										aria-expanded={isOpen}
										aria-label={hostSection(s.id)}
										onclick={() => (open = isOpen ? '' : s.id)}
									>
										<ChevronRight
											class="size-3.5 text-ink-muted transition-transform {isOpen
												? 'rotate-90'
												: ''}"
										/>
									</button>
								</td>
								<td class="py-2 pr-3.5 pl-1">
									<button
										type="button"
										class="font-bold"
										onclick={() => (open = isOpen ? '' : s.id)}
									>
										{s.id} · {hostSection(s.id)}
									</button>
								</td>
								<td class="w-px px-3.5 py-2">
									<div class="w-[150px]">{@render bar(s.ok, s.warn, s.fail, s.other)}</div>
								</td>
								<td class="w-px px-3.5 py-2 text-xs whitespace-nowrap">
									{#if s.ok + s.warn + s.fail === 0}
										<span class="text-ink-faint">{m.sm_not_applicable()}</span>
									{:else}
										<span class="text-success-ink">{s.ok} ✓</span>
										<span class="ml-2 text-warning-ink">{s.warn} !</span>
										<span class="ml-2 text-danger-ink">{s.fail} ✕</span>
									{/if}
								</td>
							</tr>
							{#if isOpen}
								{@const visible = expanded[s.id] ? s.checks : s.checks.slice(0, 5)}
								{#each visible as c (c.seq)}
									{@const sel = current && current.seq === c.seq}
									<tr
										class="cursor-pointer border-b border-line-soft text-[12.8px] {sel
											? 'bg-[#f4f7fc] shadow-[inset_3px_0_0_var(--color-brand-blue)]'
											: ''}"
										onclick={() => (selected = `${c.runId}/${c.seq}`)}
									>
										<td></td>
										<td class="py-2 pr-3.5 pl-1">
											<span class="flex items-center gap-2.5">
												<span class="w-[34px] font-mono text-xs text-ink-faint">{c.ruleId}</span>
												<button
													type="button"
													class="text-left"
													onclick={() => (selected = `${c.runId}/${c.seq}`)}
												>
													{c.title}
												</button>
											</span>
										</td>
										<td colspan="2" class="px-3.5 py-2 text-right">
											<span
												class="rounded-full px-2 py-0.5 text-[11px] font-bold tracking-[.03em] uppercase {badge[
													c.result ?? 'info'
												]}"
											>
												{resultLabel(c.result)}{c.excepted ? ' · ' + m.sm_exception_short() : ''}
											</span>
										</td>
									</tr>
								{/each}
								{#if s.checks.length > 5 && !expanded[s.id]}
									<tr class="border-b border-line-soft">
										<td></td>
										<td colspan="3" class="py-2 pl-12 text-xs">
											<button
												type="button"
												class="font-semibold text-brand-blue"
												onclick={() => (expanded[s.id] = true)}
											>
												{m.sm_more_checks({ n: s.checks.length - 5 })}
											</button>
										</td>
									</tr>
								{/if}
							{/if}
						{/each}
					</tbody>
				</table>
			</section>

			{#if current}
				{@const f = current}
				<aside
					class="card flex w-[420px] shrink-0 flex-col overflow-hidden"
					aria-label={m.sm_details()}
				>
					<div class="flex flex-col gap-2 border-b border-line-soft px-4 py-3.5">
						<div class="flex items-center justify-between gap-2">
							<span class="flex items-center gap-2">
								<span
									class="rounded-full px-2 py-0.5 text-[11px] font-bold uppercase {badge[
										f.result ?? 'info'
									]}"
								>
									{resultLabel(f.result)}
								</span>
								<span class="font-mono text-xs text-ink-faint">
									CIS {f.ruleId} · {f.detail.automated ? m.sm_auto_checked() : m.sm_manual_check()}
								</span>
							</span>
							<button
								type="button"
								class="btn-ghost grid size-7 place-items-center rounded-md"
								aria-label={m.common_close()}
								onclick={() => (selected = '-')}
							>
								<X class="size-3.5" />
							</button>
						</div>
						<h2 class="text-base font-bold">{f.title}</h2>
					</div>
					<div class="flex flex-col gap-3 px-4 py-3.5 text-[13px] leading-[1.5]">
						{#if f.detail.value}<span class="font-mono text-xs break-all text-ink-muted">
								{f.detail.value}
							</span>{/if}
						{#if f.detail.fix}<span>{f.detail.fix}</span>{/if}
						{#if f.detail.after?.length && f.result !== 'pass'}
							<div class="flex flex-col gap-1.5">
								<b>{m.sm_p_correction()}</b>
								<LinesDiff
									file="/etc/docker/daemon.json"
									note={envName(f.environmentId)}
									after={f.detail.after}
								/>
							</div>
							<div
								class="flex items-start gap-2 rounded-xl border border-[#f7d9a4] bg-chip-warn px-3 py-2.5 text-[12.5px]"
							>
								<TriangleAlert class="mt-0.5 size-4 shrink-0 text-warning-ink" aria-hidden="true" />
								<span>{liveRestore ? m.sm_p_restart_warn() : m.sm_p_restart_warn_nolr()}</span>
							</div>
						{/if}
						<span class="text-xs text-ink-faint">{m.sm_p_host_manual()}</span>
					</div>
					<div
						class="mt-auto flex flex-wrap gap-2 border-t border-line-soft bg-[#fafbfd] px-4 py-3"
					>
						{#if f.result === 'fail' || f.result === 'warn'}
							<button type="button" class="btn btn-primary btn-sm" onclick={() => askPlan(f)}>
								<Sparkles class="size-3.5" aria-hidden="true" />{m.sm_btn_plan_assistant()}
							</button>
						{/if}
						<span class="grow"></span>
						{#if !f.excepted && f.result !== 'pass' && f.result !== 'na'}
							<button
								type="button"
								class="btn btn-secondary btn-sm"
								onclick={() => (excOpen = true)}
							>
								<Flag class="size-3.5" aria-hidden="true" />{m.sm_btn_exception()}
							</button>
						{/if}
					</div>
				</aside>
			{/if}
		</div>
	{/if}
</div>

<ModuleExceptionDialog
	bind:open={excOpen}
	finding={current}
	onsaved={() => {
		excRev++;
		void refresh();
	}}
/>
