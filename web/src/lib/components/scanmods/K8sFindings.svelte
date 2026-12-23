<script lang="ts">
	import { page } from '$app/state';
	import { Check, FileText, Flag, Info, Package, Sparkles, X } from '@lucide/svelte';
	import AssessmentCard from '#lib/components/AssessmentCard.svelte';
	import KubeManifestPanel from '#lib/components/KubeManifestPanel.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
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
	import { sevRank } from '#lib/scanmods.ts';
	import { session } from '#lib/session.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';
	import FilterSelect from './FilterSelect.svelte';
	import ModuleExceptionDialog from './ModuleExceptionDialog.svelte';
	import SevBadge from './SevBadge.svelte';

	/**
	 * Kubernetes check (scanner module "kubernetes"): findings of the newest check of a cluster
	 * by area, the detail of a finding with why it matters and the fix – a manifest goes through
	 * the manifest apply with its dry run, never automatically.
	 */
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

	const clusters = $derived(environments.filter((e) => e.runtime === 'kubernetes'));
	let envId = $state(page.url.searchParams.get('cluster') ?? '');
	let data = $state<ModuleFindingPage | undefined>();
	let failure = $state('');
	let namespace = $state('');
	let area = $state('');
	let selected = $state(
		page.url.searchParams.get('run') && page.url.searchParams.get('seq')
			? `${page.url.searchParams.get('run')}/${page.url.searchParams.get('seq')}`
			: ''
	);
	let schedule = $state<{ description: string } | undefined>();
	let afterApply = $state(false);
	let excOpen = $state(false);
	let excRev = $state(0);
	let applyOpen = $state(false);

	$effect(() => {
		if (!envId && clusters[0]) envId = clusters[0].id;
	});

	async function load() {
		if (!envId) return;
		try {
			const [d, sched, set] = await Promise.all([
				call(
					api.GET('/scan-modules/{module}/findings', {
						params: {
							path: { module: 'kubernetes' },
							query: { environmentId: envId, status: 'all', limit: 1000 }
						}
					})
				),
				call(api.GET('/schedules', { params: { query: { environmentId: envId } } })).catch(
					() => []
				),
				call(
					api.GET('/scan-modules/kubernetes/settings', {
						params: { query: { environmentId: envId } }
					})
				).catch(() => undefined)
			]);
			data = d;
			const s = sched.find(
				(x) =>
					x.jobType === 'module_scan' &&
					(x.target as Record<string, unknown>)?.module === 'kubernetes' &&
					x.enabled
			);
			schedule = s ? { description: s.description } : undefined;
			afterApply = set?.afterApply ?? false;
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
	const cluster = $derived(clusters.find((c) => c.id === envId));

	// The cards and the "Bereich" column fold images into resources and secrets into pods.
	const AREAS = ['rbac', 'pod', 'network', 'resources'] as const;
	const areaOf = (s: string | undefined) =>
		s === 'images' ? 'resources' : s === 'secrets' ? 'pod' : (s ?? 'pod');
	const areaLabel = (a: string) =>
		({
			rbac: m.k8x_area_rbac(),
			pod: m.k8x_area_pod(),
			network: m.k8x_area_network(),
			resources: m.k8x_area_resources()
		})[a] ?? a;

	const items = $derived(
		(data?.items ?? []).toSorted(
			(a, b) => Number(a.excepted) - Number(b.excepted) || sevRank(b.severity) - sevRank(a.severity)
		)
	);
	const namespaces = $derived(
		[...new Set(items.map((f) => f.detail.object?.namespace ?? '').filter(Boolean))].sort()
	);
	const rows = $derived(
		items.filter(
			(f) =>
				(!namespace || f.detail.object?.namespace === namespace) &&
				(!area || areaOf(f.section) === area)
		)
	);
	const open = $derived(items.filter((f) => !f.excepted));
	const areaCount = (a: string) => open.filter((f) => areaOf(f.section) === a).length;
	const worst = (a: string) =>
		Math.max(0, ...open.filter((f) => areaOf(f.section) === a).map((f) => sevRank(f.severity)));
	const barColor = (r: number) =>
		r >= 5
			? 'bg-danger-strong'
			: r === 4
				? 'bg-[#f97316]'
				: r === 3
					? 'bg-status-warning'
					: 'bg-[#5b8def]';

	const fkey = (f: ModuleFinding) => `${f.runId}/${f.seq}`;
	const current = $derived(
		rows.find((f) => fkey(f) === selected) ?? (selected === '-' ? undefined : rows[0])
	);

	const objectText = (f: ModuleFinding) => {
		const o = f.detail.object;
		if (!o) return f.service ?? '';
		if (o.kind === 'Namespace') return m.k8x_all_pods({ n: f.detail.affected ?? 0 });
		return `${kindShort(o.kind)} ${o.name}`;
	};
	const kindShort = (k: string) =>
		({ Deployment: 'Deploy', ServiceAccount: 'SA', DaemonSet: 'DS', StatefulSet: 'STS' })[k] ?? k;

	const lic = $derived(info?.licence);
	const canApply = $derived(session.canEnv('stack:deploy', envId));

	async function setAfterApply(on: boolean) {
		try {
			const r = await call(
				api.PUT('/scan-modules/kubernetes/settings', {
					body: { environmentId: envId, afterApply: on }
				})
			);
			afterApply = r.afterApply;
			toasts.success(m.k8x_after_apply_saved());
		} catch (err) {
			toasts.error(m.sm_set_save_failed(), errorMessage(err));
		}
	}

	function askCheck(f: ModuleFinding) {
		assistantDock.ask(
			m.k8x_ask({
				title: f.title,
				object: f.service ?? '',
				cluster: cluster?.name ?? '',
				rule: f.ruleId,
				run: f.runId,
				seq: f.seq
			})
		);
	}
</script>

{#if clusters.length === 0}
	<div class="card px-6 py-10 text-center text-sm text-ink-muted">{m.k8x_no_cluster()}</div>
{:else}
	<div class="flex flex-col gap-3">
		<div class="flex flex-wrap items-center gap-2">
			<FilterSelect label={m.k8x_cluster()} bind:value={envId}>
				{#each clusters as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
			</FilterSelect>
			{#if run?.cluster}
				<span class="text-[13px] text-ink-muted">
					{m.k8x_nodes({ n: run.cluster.nodes ?? 0 })}{run.cluster.version
						? ' · ' + run.cluster.version
						: ''}
				</span>
			{/if}
			<FilterSelect label={m.k8x_namespace()} bind:value={namespace}>
				<option value="">{m.k8x_ns_all({ n: namespaces.length })}</option>
				{#each namespaces as n (n)}<option value={n}>{n}</option>{/each}
			</FilterSelect>
			<FilterSelect label={m.k8x_area()} bind:value={area}>
				<option value="">{m.sm_f_all()}</option>
				{#each AREAS as a (a)}<option value={a}>{areaLabel(a)}</option>{/each}
			</FilterSelect>
			<span class="grow"></span>
			<span class="flex items-center gap-2 text-xs text-ink-faint">
				{#if schedule}{schedule.description}{:else}<a
						href="{SETTINGS.tenantScanning}?tab=schedule"
						class="text-brand-blue hover:underline"
					>
						{m.sm_no_schedule()}
					</a>{/if}
				{#if afterApply}· {m.k8x_and_after_apply()}{/if}
				{#if run}· {m.k8x_last({ when: formatRelative(run.startedAt) })}{/if}
			</span>
		</div>

		{#if failure}<Notice kind="error">{failure}</Notice>{/if}

		{#if !data}
			{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
		{:else if !run}
			<div
				class="card flex flex-col items-center gap-3 px-6 py-10 text-center text-sm text-ink-muted"
			>
				{m.k8x_no_run({ cluster: cluster?.name ?? '' })}
				{#if info?.usable}
					<button type="button" class="btn btn-primary btn-sm" onclick={() => onscan(envId)}>
						{m.k8x_check_now()}
					</button>
				{/if}
			</div>
		{:else}
			<div class="grid grid-cols-[repeat(4,minmax(0,1fr))_minmax(0,1.05fr)] items-stretch gap-3">
				{#each AREAS as a (a)}
					{@const n = areaCount(a)}
					<button
						type="button"
						class="card flex flex-col gap-1 px-4 py-3 text-left {area === a
							? 'border-brand-blue'
							: ''}"
						onclick={() => (area = area === a ? '' : a)}
					>
						<span class="text-[13px] font-semibold">{areaLabel(a)}</span>
						<span class="flex items-baseline gap-1.5">
							<b class="font-display text-[22px] leading-tight">{n}</b>
							<span class="text-xs text-ink-muted">{m.k8x_findings()}</span>
						</span>
						<div class="h-1.5 overflow-hidden rounded bg-line-soft" aria-hidden="true">
							<div
								class="h-1.5 rounded {barColor(worst(a))}"
								style="width:{open.length ? Math.max(8, (n / open.length) * 100) : 0}%"
							></div>
						</div>
					</button>
				{/each}
				<section class="card flex flex-col gap-1 px-4 py-3">
					<span class="flex items-center gap-1.5 text-[13px] font-semibold">
						<Package class="size-3.5 text-brand-blue" aria-hidden="true" />{m.k8x_quota()}
					</span>
					{#if lic && lic.kind === 'packs'}
						<span class="flex items-baseline gap-1.5">
							<b class="font-display text-[22px] leading-tight">{lic.remaining}</b>
							<span class="text-xs text-ink-muted">{m.k8x_of_checks({ n: lic.quota })}</span>
						</span>
						<div class="h-1.5 overflow-hidden rounded bg-line-soft" aria-hidden="true">
							<div
								class="h-1.5 rounded bg-brand-blue"
								style="width:{lic.quota ? (lic.remaining / lic.quota) * 100 : 0}%"
							></div>
						</div>
					{:else}
						<b class="text-[13px]">{m.sm_set_unlimited()}</b>
					{/if}
				</section>
			</div>

			<AssessmentCard
				kind="module"
				rev={excRev}
				id={run.id}
				question={m.assess_question_cluster({ host: cluster?.name ?? '', id: run.id })}
			/>

			{#if run.notes?.length}
				<Notice kind="info" title={m.k8x_notes_title()}>{run.notes.join(' · ')}</Notice>
			{/if}

			<div class="flex min-h-0 items-stretch gap-4">
				<section class="card min-w-0 grow self-start overflow-hidden">
					<table class="data-table">
						<caption class="sr-only">{m.sm_mod_kubernetes()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.sm_col_severity()}</th>
								<th scope="col">{m.sm_col_rule()}</th>
								<th scope="col">{m.k8x_area()}</th>
								<th scope="col">{m.k8x_col_object()}</th>
							</tr>
						</thead>
						<tbody>
							{#each rows as f (fkey(f))}
								{@const sel = current && fkey(current) === fkey(f)}
								<tr
									class="cursor-pointer {sel
										? 'bg-[#f4f7fc] shadow-[inset_3px_0_0_var(--color-brand-blue)]'
										: ''} {f.excepted ? 'opacity-70' : ''}"
									onclick={() => (selected = fkey(f))}
								>
									<td><SevBadge sev={f.severity} /></td>
									<td>
										<button
											type="button"
											class="text-left text-[13px] font-semibold"
											onclick={() => (selected = fkey(f))}
										>
											{f.title}
										</button>
										{#if f.excepted}
											<span
												class="ml-1 rounded-full bg-chip-neutral px-2 py-px text-[10px] font-bold text-ink-muted uppercase"
											>
												{m.k8x_exception()}
											</span>
										{/if}
									</td>
									<td class="text-[13px] text-ink-muted">{areaLabel(areaOf(f.section))}</td>
									<td class="text-[13px]">
										<b>{f.detail.object?.namespace ?? '–'}</b>
										<span class="text-ink-faint"> · {objectText(f)}</span>
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="4" class="py-10 text-center text-ink-muted">
										{m.sm_empty_findings()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</section>

				{#if current}
					{@const f = current}
					<aside
						class="card flex w-[452px] shrink-0 flex-col overflow-hidden"
						aria-label={m.sm_details()}
					>
						<div class="flex flex-col gap-2 border-b border-line-soft px-4 py-3.5">
							<div class="flex items-center justify-between gap-2">
								<span class="flex items-center gap-2">
									<SevBadge sev={f.severity} />
									<span
										class="rounded-full bg-[#fff7ed] px-2 py-0.5 text-[11px] font-bold text-[#c2410c] uppercase"
									>
										{areaLabel(areaOf(f.section))}
									</span>
								</span>
								<span class="flex items-center gap-1.5">
									{#if !f.excepted && session.canEnv('scan:run', envId)}
										<button
											type="button"
											class="btn btn-secondary btn-sm"
											onclick={() => (excOpen = true)}
										>
											<Flag class="size-3.5" aria-hidden="true" />{m.sm_btn_exception()}
										</button>
									{/if}
									<button
										type="button"
										class="btn-ghost grid size-7 place-items-center rounded-md"
										aria-label={m.common_close()}
										onclick={() => (selected = '-')}
									>
										<X class="size-3.5" />
									</button>
								</span>
							</div>
							<h2 class="text-[17px] font-bold">{f.title}</h2>
							<span class="text-xs text-ink-muted">
								{m.sm_p_rule()} <span class="font-mono">{f.ruleId}</span> · {m.k8x_cluster()}
								<b class="text-ink">{f.targetName}</b>
								{#if f.detail.affected}
									· {m.k8x_affected({ n: f.detail.affected })}{/if}
							</span>
						</div>
						<div class="flex flex-col gap-3 px-4 py-3.5 text-[13px] leading-[1.55]">
							{#if f.detail.why}
								<div class="flex flex-col gap-1">
									<b>{m.k8x_why()}</b>
									<span>{f.detail.why}</span>
									{#if f.detail.value}<span class="font-mono text-xs text-ink-muted">
											{f.detail.value}
										</span>{/if}
								</div>
							{/if}
							<div class="flex flex-col gap-1.5">
								<b>{m.k8x_fix()}</b>
								{#if f.detail.manifest || f.detail.patch}
									{@const lines = (f.detail.manifest ?? f.detail.patch ?? '').trimEnd().split('\n')}
									<div class="overflow-hidden rounded-lg border border-line">
										<div
											class="flex items-center justify-between gap-2 border-b border-line bg-[#fafbfd] px-3 py-1.5 text-xs"
										>
											<span class="flex items-center gap-1.5 font-semibold">
												<FileText class="size-3.5" aria-hidden="true" />
												{f.detail.manifestName
													? m.k8x_file_new({ name: f.detail.manifestName.replace('/', ' / ') })
													: m.k8x_patch_of({ object: f.service ?? '' })}
											</span>
											<span class="text-ink-faint">
												{f.detail.manifest ? 'kubectl apply' : m.k8x_patch()}
											</span>
										</div>
										<pre
											class="max-h-64 overflow-auto bg-[#effaf1] py-1.5 font-mono text-[12px] leading-[1.6]">{#each lines as l, i (i)}<span
													class="flex"
													><span class="w-8 shrink-0 pr-2 text-right text-ink-faint select-none"
														>{i + 1}</span
													><span class="pr-1 text-success-ink select-none"
														>{f.detail.manifest ? '+' : ' '}</span
													><span class="whitespace-pre">{l}</span></span
												>{/each}</pre>
									</div>
								{:else if f.detail.after?.length}
									<pre
										class="overflow-auto rounded-lg border border-line bg-[#f8fafc] p-2.5 font-mono text-[12px]">{f.detail.after.join(
											'\n'
										)}</pre>
								{/if}
								{#if f.detail.fix}<span class="text-xs text-ink-muted">{f.detail.fix}</span>{/if}
								{#if f.detail.manifest && f.ruleId === 'k8s-netpol-missing'}
									<span class="flex items-start gap-2 text-xs text-ink-muted">
										<Info
											class="mt-0.5 size-3.5 shrink-0"
											aria-hidden="true"
										/>{m.k8x_netpol_hint()}
									</span>
								{/if}
							</div>
							<span class="text-xs text-ink-faint">
								{m.k8x_checked_at({ when: formatDateTime(run.startedAt) })}
							</span>
						</div>
						<div
							class="mt-auto flex flex-wrap gap-2 border-t border-line-soft bg-[#fafbfd] px-4 py-3"
						>
							{#if f.detail.manifest && canApply}
								<button
									type="button"
									class="btn btn-primary btn-sm"
									onclick={() => (applyOpen = true)}
								>
									<Check class="size-3.5" aria-hidden="true" />{m.k8x_apply()}
								</button>
							{/if}
							<button type="button" class="btn btn-secondary btn-sm" onclick={() => askCheck(f)}>
								<Sparkles class="size-3.5" aria-hidden="true" />{m.k8x_ask_btn()}
							</button>
						</div>
					</aside>
				{/if}
			</div>

			{#if session.canEnv('scan:run', envId)}
				<div class="card flex items-center gap-3 px-4 py-2.5">
					<Toggle checked={afterApply} label={m.k8x_after_apply()} onchange={setAfterApply} />
					<div class="flex flex-col gap-px">
						<b class="text-[13px]">{m.k8x_after_apply()}</b>
						<span class="text-xs text-ink-faint">{m.k8x_after_apply_hint()}</span>
					</div>
				</div>
			{/if}
		{/if}
	</div>
{/if}

<ModuleExceptionDialog
	bind:open={excOpen}
	finding={current}
	onsaved={() => {
		excRev++;
		void refresh();
	}}
/>

{#if current?.detail.manifest && cluster}
	<Modal bind:open={applyOpen} title={m.k8x_apply_title({ cluster: cluster.name })} size="lg">
		<p class="mb-3 text-sm text-ink-muted">{m.k8x_apply_text()}</p>
		{#key fkey(current)}
			<KubeManifestPanel
				envId={cluster.id}
				envName={cluster.name}
				namespace={current.detail.object?.namespace ?? ''}
				{canApply}
				initialManifest={current.detail.manifest}
				onapplied={() => {
					toasts.success(m.k8x_applied());
					void refresh();
				}}
			/>
		{/key}
	</Modal>
{/if}
