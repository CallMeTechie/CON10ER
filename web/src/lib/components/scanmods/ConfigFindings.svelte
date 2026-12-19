<script lang="ts">
	import { page } from '$app/state';
	import {
		ArrowRight,
		Check,
		Euro,
		Flag,
		Info,
		OctagonX,
		RefreshCw,
		Sparkles,
		X
	} from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type ConfigRule,
		type ModuleFinding,
		type ModuleFindingPage,
		type ModuleRun,
		type ScanModuleQuote,
		type ScanPolicy
	} from '#lib/api/client.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { SEVERITIES, euro, monthName, sevLabel, vulnTabHref } from '#lib/scanmods.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatRelative, m } from '#lib/i18n.ts';
	import EffectBadge from './EffectBadge.svelte';
	import LinesDiff from './LinesDiff.svelte';
	import ModuleExceptionDialog from './ModuleExceptionDialog.svelte';
	import FilterSelect from './FilterSelect.svelte';
	import SevBadge from './SevBadge.svelte';

	let { report = $bindable() }: { report?: ModuleRun | undefined } = $props();

	let data = $state<ModuleFindingPage | undefined>();
	let rules = $state<ConfigRule[]>([]);
	let policies = $state<ScanPolicy[]>([]);
	let failure = $state('');
	let stack = $state(page.url.searchParams.get('stack') ?? '');
	let severity = $state('');
	let effectFilter = $state('effective');
	let selected = $state(
		page.url.searchParams.get('run') && page.url.searchParams.get('seq')
			? `${page.url.searchParams.get('run')}/${page.url.searchParams.get('seq')}`
			: ''
	);
	let quote = $state<ScanModuleQuote | undefined>();
	let excOpen = $state(false);
	let busy = $state(false);

	async function load() {
		try {
			const [d, r, p] = await Promise.all([
				call(
					api.GET('/scan-modules/{module}/findings', {
						params: { path: { module: 'config' }, query: { limit: 1000 } }
					})
				),
				rules.length ? Promise.resolve(rules) : call(api.GET('/scan-modules/config/rules')),
				policies.length
					? Promise.resolve(policies)
					: call(api.GET('/scan-policies')).catch(() => [])
			]);
			data = d;
			rules = r;
			policies = p;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 20_000);

	interface Row {
		key: string;
		f: ModuleFinding;
		services: string[];
	}
	// One row per rule and stack (services together), like "Keine Speicherlimits · db, redis".
	const rows = $derived.by(() => {
		const out: Row[] = [];
		for (const f of data?.items ?? []) {
			if (stack && f.targetId !== stack) continue;
			if (severity && f.severity !== severity) continue;
			if (effectFilter === 'effective' && (f.action ?? 'show') === 'show') continue;
			if (effectFilter && effectFilter !== 'effective' && (f.action ?? 'show') !== effectFilter)
				continue;
			const k = `${f.targetId}/${f.ruleId}/${f.title}`;
			const r = out.find((x) => x.key === k);
			if (r) {
				if (f.service && !r.services.includes(f.service)) r.services.push(f.service);
			} else out.push({ key: k, f, services: f.service ? [f.service] : [] });
		}
		return out;
	});
	const fkey = (f: ModuleFinding) => `${f.runId}/${f.seq}`;
	const current = $derived(
		rows.find((r) => fkey(r.f) === selected || r.key === selected)?.f ??
			(selected === '-' ? undefined : rows[0]?.f)
	);
	$effect(() => {
		report = current ? data?.runs.find((r) => r.id === current.runId) : data?.runs[0];
	});
	const stacks = $derived((data?.runs ?? []).map((r) => ({ id: r.targetId, name: r.targetName })));
	const lastRun = $derived(
		(data?.runs ?? []).toSorted((a, b) => b.startedAt.localeCompare(a.startedAt))[0]
	);
	const policy = $derived(policies.find((p) => p.scope === 'default'));
	const blockedStacks = $derived.by(() => {
		const by = new Map<string, number>();
		for (const f of data?.items ?? [])
			if (f.action === 'block') by.set(f.targetName, (by.get(f.targetName) ?? 0) + 1);
		return [...by.entries()];
	});
	const actionOf = (r: ConfigRule) => policy?.configActions?.[r.id] ?? r.defaultAction;

	// Price of the re-check of the selected stack.
	$effect(() => {
		const f = current;
		if (!f) return;
		void call(
			api.GET('/scan-modules/{module}/quote', {
				params: {
					path: { module: 'config' },
					query: { environmentId: f.environmentId, stackId: f.targetId }
				}
			})
		)
			.then((q) => (quote = q))
			.catch(() => (quote = undefined));
	});

	const canApply = (f: ModuleFinding) =>
		session.canAny(['stack:write']) &&
		!!f.line &&
		f.detail.before?.length === 1 &&
		f.detail.after?.length === 1;

	const norm = (s: string) => s.replace(/["'\s]/g, '');

	/** Replaces the line of the finding in the stack's draft (the user deploys afterwards). */
	async function apply(f: ModuleFinding) {
		busy = true;
		try {
			const s = await call(
				api.GET('/stacks/{stackId}', { params: { path: { stackId: f.targetId } } })
			);
			const lines = s.draft.compose.split('\n');
			const cur = lines[(f.line ?? 0) - 1];
			if (cur === undefined || norm(cur) !== norm(f.detail.before![0]!)) {
				toasts.error(m.sm_apply_failed());
				return;
			}
			const indent = /^\s*/.exec(cur)?.[0] ?? '';
			lines[(f.line ?? 0) - 1] = indent + f.detail.after![0]!.trimStart();
			await call(
				api.PUT('/stacks/{stackId}/draft', {
					params: { path: { stackId: f.targetId } },
					body: { compose: lines.join('\n'), env: s.draft.env, version: s.draft.version }
				})
			);
			toasts.success(m.sm_apply_done({ stack: f.targetName }));
		} catch (err) {
			toasts.error(m.sm_apply_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	function askFix(f: ModuleFinding) {
		assistantDock.ask(m.sm_ask_config({ stack: f.targetName, title: f.title, rule: f.ruleId }));
	}
</script>

<div class="flex flex-col gap-3">
	<div class="flex flex-wrap items-center gap-2">
		<FilterSelect label={m.sm_f_stack()} bind:value={stack}>
			<option value="">{m.sm_f_stack_all({ n: stacks.length })}</option>
			{#each stacks as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
		</FilterSelect>
		<FilterSelect label={m.sm_f_severity()} bind:value={severity}>
			<option value="">{m.sm_f_all()}</option>
			{#each SEVERITIES as s (s)}<option value={s}>{sevLabel(s)}</option>{/each}
		</FilterSelect>
		<FilterSelect label={m.sm_f_effect()} bind:value={effectFilter}>
			<option value="effective">{m.sm_f_effective()}</option>
			<option value="">{m.sm_f_all()}</option>
			<option value="block">{m.sm_eff_block()}</option>
			<option value="warn">{m.sm_eff_warn()}</option>
			<option value="show">{m.sm_eff_show()}</option>
		</FilterSelect>
		<span class="grow"></span>
		{#if lastRun}
			<span class="text-xs text-ink-faint">
				{m.sm_cfg_checked({ stack: lastRun.targetName, when: formatRelative(lastRun.startedAt) })}
			</span>
		{/if}
	</div>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if !data}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else if data.runs.length === 0}
		<div class="card px-6 py-10 text-center text-sm text-ink-muted">{m.sm_no_runs()}</div>
	{:else}
		<div class="flex min-h-0 items-stretch gap-4">
			<div class="flex min-w-0 grow flex-col gap-3">
				<section class="card overflow-hidden">
					<table class="data-table">
						<caption class="sr-only">{m.sm_mod_config()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.sm_col_severity()}</th>
								<th scope="col">{m.sm_col_rule()}</th>
								<th scope="col">{m.sm_col_stack_service()}</th>
								<th scope="col">{m.sm_col_on_deploy()}</th>
							</tr>
						</thead>
						<tbody>
							{#each rows as r (r.key)}
								{@const sel = current && fkey(current) === fkey(r.f)}
								<tr
									class="cursor-pointer {sel
										? 'bg-[#f4f7fc] shadow-[inset_3px_0_0_var(--color-brand-blue)]'
										: ''}"
									onclick={() => (selected = fkey(r.f))}
								>
									<td><SevBadge sev={r.f.severity} /></td>
									<td>
										<button
											type="button"
											class="text-left text-[13px] font-semibold"
											onclick={() => (selected = fkey(r.f))}
										>
											{r.f.title}
										</button>
									</td>
									<td class="text-[13px]">
										<b>{r.f.targetName}</b>
										{#if r.services.length}<span class="text-ink-faint">
												· {r.services.join(', ')}
											</span>{/if}
									</td>
									<td><EffectBadge action={r.f.action} /></td>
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
				{#each blockedStacks as [name, n] (name)}
					<div
						class="flex items-start gap-2.5 rounded-xl border border-[#f7d9a4] bg-chip-warn px-3.5 py-2.5 text-[12.5px]"
					>
						<OctagonX
							class="mt-0.5 size-4 shrink-0 text-warning-ink"
							strokeWidth={2.2}
							aria-hidden="true"
						/>
						<span>
							{n === 1
								? m.sm_cfg_block_note_one({
										stack: name,
										policy: policy ? m.sm_policy_default() : ''
									})
								: m.sm_cfg_block_note({
										n,
										stack: name,
										policy: policy ? m.sm_policy_default() : ''
									})}
						</span>
					</div>
				{/each}
				{#if rules.length}
					<section class="card flex flex-col gap-2 px-4 py-3">
						<div class="flex items-center justify-between">
							<b class="text-[13px]">{m.sm_cfg_rules_title({ policy: m.sm_policy_default() })}</b>
							<a
								href={vulnTabHref('policies')}
								class="flex items-center gap-1 text-xs font-semibold text-brand-blue"
							>
								{m.sm_edit()}<ArrowRight class="size-3" aria-hidden="true" />
							</a>
						</div>
						<div class="grid grid-cols-2 gap-x-7">
							{#each rules as r (r.id)}
								<div
									class="flex items-center justify-between border-b border-[#f1f3f7] py-1.5 text-[13px]"
								>
									<span>{r.title}</span>
									<EffectBadge action={actionOf(r)} />
								</div>
							{/each}
						</div>
					</section>
				{/if}
			</div>

			{#if current}
				{@const f = current}
				<aside
					class="card flex w-[452px] shrink-0 flex-col overflow-hidden"
					aria-label={m.sm_details()}
				>
					<div class="flex flex-col gap-2 border-b border-line-soft px-4 py-3.5">
						<div class="flex items-center justify-between gap-2">
							<span class="flex items-center gap-2">
								<SevBadge sev={f.severity} /><EffectBadge action={f.action} long />
							</span>
							<span class="flex items-center gap-1.5">
								{#if !f.excepted}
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
							{m.sm_p_rule()} <span class="font-mono">{f.ruleId}</span> · {m.sm_p_stack()}
							<b class="text-ink">{f.targetName}</b>
							{#if f.service}
								· {m.sm_p_service()} <b class="text-ink">{f.service}</b>{/if}
							{#if f.line}
								· {m.sm_line({ n: f.line })}{/if}
						</span>
					</div>
					<div class="flex flex-col gap-3 px-4 py-3.5 text-[13px] leading-[1.55]">
						{#if f.detail.why}
							<div class="flex flex-col gap-1">
								<b>{m.sm_p_why()}</b>
								<span>{f.detail.why}</span>
								{#if f.detail.value}<span class="font-mono text-xs text-ink-muted">
										{f.detail.value}
									</span>{/if}
							</div>
						{/if}
						<div class="flex flex-col gap-1.5">
							<b>{m.sm_p_fix()}</b>
							{#if f.detail.after?.length}
								<LinesDiff
									file="{f.targetName} / compose.yaml"
									context={f.service ? 'services.' + f.service : undefined}
									before={f.detail.before}
									after={f.detail.after}
									line={f.detail.before?.length ? f.line : undefined}
								/>
							{/if}
							{#if f.detail.fix}<span class="text-xs text-ink-muted">{f.detail.fix}</span>{/if}
						</div>
						{#if f.ruleId === 'port-bind-all'}
							<span class="flex items-start gap-2 text-xs text-ink-muted">
								<Info class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />{m.sm_cfg_proxy_hint()}
							</span>
						{/if}
						<div
							class="flex flex-col gap-1.5 rounded-lg border border-line-soft bg-[#f8fafc] px-3 py-2.5"
						>
							<b class="text-xs tracking-[.05em] text-ink-muted uppercase">{m.sm_p_after()}</b>
							<span class="flex items-center gap-2">
								<RefreshCw
									class="size-3.5 text-brand-blue"
									aria-hidden="true"
								/>{m.sm_p_after_redeploy()}
							</span>
							{#if quote?.billable}
								<span class="flex items-center gap-2">
									<Euro class="size-3.5 text-brand-blue" aria-hidden="true" />{m.sm_p_cost({
										price: euro(quote.priceCents)
									})}
									<span class="text-xs text-ink-faint">
										· {m.sm_nth_scan({ n: quote.monthScans + 1, month: monthName() })}
									</span>
								</span>
							{/if}
						</div>
					</div>
					<div
						class="mt-auto flex flex-wrap gap-2 border-t border-line-soft bg-[#fafbfd] px-4 py-3"
					>
						{#if canApply(f)}
							<button
								type="button"
								class="btn btn-primary btn-sm"
								disabled={busy}
								onclick={() => apply(f)}
							>
								<Check class="size-3.5" aria-hidden="true" />{m.sm_btn_apply()}
							</button>
						{/if}
						<button type="button" class="btn btn-secondary btn-sm" onclick={() => askFix(f)}>
							<Sparkles class="size-3.5" aria-hidden="true" />{m.sm_btn_assistant_fix()}
						</button>
					</div>
				</aside>
			{/if}
		</div>
	{/if}
</div>

<ModuleExceptionDialog bind:open={excOpen} finding={current} onsaved={() => void refresh()} />
