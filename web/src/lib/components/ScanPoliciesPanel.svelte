<script lang="ts">
	import { ownHosts } from '#lib/cloudenv.ts';
	import HelpButton from './HelpButton.svelte';
	import Notice from './Notice.svelte';
	import ScanExceptionDialog from './ScanExceptionDialog.svelte';
	import Spinner from './Spinner.svelte';
	import Toggle from './Toggle.svelte';
	import {
		api,
		call,
		errorMessage,
		type HostLabelSummary,
		type ScanException,
		type ScanPolicy,
		type ScanPolicyAction,
		type ScanPolicyInput
	} from '#lib/api/client.ts';
	import {
		ACTIONS,
		actionBadge,
		actionInk,
		actionLabel,
		daysLeft,
		formatDay,
		policyTitle,
		severityBadge
	} from '#lib/scanpolicies.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		createRequest = 0
	}: { /** Bumped by the page's "Richtlinie anlegen" button. */ createRequest?: number } = $props();

	const canManage = $derived(session.can('scan:policy'));

	let policies = $state<ScanPolicy[] | undefined>();
	let exceptions = $state<ScanException[] | undefined>();
	let failure = $state('');
	let labelSummary = $state<HostLabelSummary | undefined>();
	let stacks = $state<{ id: string; name: string; env: string }[]>([]);

	async function load() {
		try {
			const [p, x] = await Promise.all([
				call(api.GET('/scan-policies')),
				call(api.GET('/scan-exceptions'))
			]);
			policies = p;
			exceptions = x;
			failure = '';
			if (!selectedId || (!creating && !p.some((q) => q.id === selectedId))) {
				const first = p.find((q) => q.scope === 'label') ?? p[0];
				if (first && !creating) select(first);
			}
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	// ---- editor ----
	let selectedId = $state('');
	let creating = $state(false);
	let scope = $state<'stack' | 'label'>('label');
	let stackId = $state('');
	let labelText = $state('');
	let enabled = $state(true);
	let critFixed = $state<ScanPolicyAction>('block');
	let critUnfixed = $state<ScanPolicyAction>('warn');
	let highFixed = $state<ScanPolicyAction>('warn');
	let threshold = $state(1);
	let rescan = $state(true);
	let rescanHours = $state(24);
	let adminOverride = $state(true);
	let busy = $state(false);
	let editFailure = $state('');

	const selected = $derived(policies?.find((p) => p.id === selectedId));

	function select(p: ScanPolicy) {
		creating = false;
		selectedId = p.id;
		enabled = p.enabled;
		critFixed = p.criticalFixed;
		critUnfixed = p.criticalUnfixed;
		highFixed = p.highFixed;
		threshold = p.highThreshold;
		rescan = p.rescanHours > 0;
		rescanHours = p.rescanHours > 0 ? p.rescanHours : 24;
		adminOverride = p.adminOverride;
		labelText = p.label.join(', ');
		editFailure = '';
	}

	async function startCreate() {
		creating = true;
		selectedId = '';
		scope = 'label';
		stackId = '';
		labelText = '';
		enabled = true;
		critFixed = 'block';
		critUnfixed = 'warn';
		highFixed = 'warn';
		threshold = 5;
		rescan = true;
		rescanHours = 24;
		adminOverride = true;
		editFailure = '';
		try {
			labelSummary = await call(api.GET('/host-labels'));
			const envs = ownHosts(await call(api.GET('/environments')));
			const lists = await Promise.all(
				envs
					.filter((e) => e.status === 'online' && session.canEnv('stack:read', e.id))
					.map((e) =>
						call(
							api.GET('/environments/{envId}/stacks', { params: { path: { envId: e.id } } })
						).then(
							(l) =>
								l.filter((s) => s.id).map((s) => ({ id: s.id ?? '', name: s.name, env: e.name })),
							() => []
						)
					)
			);
			stacks = lists.flat().sort((a, b) => a.name.localeCompare(b.name));
		} catch {
			// The pickers stay empty; saving reports the problem.
		}
	}

	let lastCreate = 0;
	$effect(() => {
		if (createRequest && createRequest !== lastCreate) {
			lastCreate = createRequest;
			void startCreate();
		}
	});

	function cancel() {
		if (creating) {
			creating = false;
			const first = policies?.find((q) => q.scope === 'label') ?? policies?.[0];
			if (first) select(first);
		} else if (selected) {
			select(selected);
		}
	}

	async function save() {
		busy = true;
		editFailure = '';
		const body: ScanPolicyInput = {
			enabled,
			criticalFixed: critFixed,
			criticalUnfixed: critUnfixed,
			highFixed,
			highThreshold: Math.max(1, Math.round(threshold) || 1),
			rescanHours: rescan ? rescanHours : 0,
			adminOverride,
			label: labelText
				.split(/[,\s]+/)
				.map((s) => s.trim())
				.filter(Boolean)
		};
		try {
			let saved: ScanPolicy;
			if (creating) {
				body.scope = scope;
				if (scope === 'stack') body.stackId = stackId;
				saved = await call(api.POST('/scan-policies', { body }));
			} else if (selected) {
				saved = await call(
					api.PUT('/scan-policies/{policyId}', {
						params: { path: { policyId: selected.id } },
						body
					})
				);
			} else {
				return;
			}
			toasts.success(m.scan2_policy_saved({ name: policyTitle(saved) }));
			creating = false;
			selectedId = saved.id;
			await load();
			const fresh = policies?.find((p) => p.id === saved.id);
			if (fresh) select(fresh);
		} catch (err) {
			editFailure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function remove() {
		if (!selected || selected.scope === 'default') return;
		busy = true;
		try {
			await call(
				api.DELETE('/scan-policies/{policyId}', { params: { path: { policyId: selected.id } } })
			);
			toasts.success(m.scan2_policy_deleted({ name: policyTitle(selected) }));
			selectedId = '';
			await load();
		} catch (err) {
			editFailure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const affectedText = (p: ScanPolicy) =>
		`${p.affectedStacks === 1 ? m.scan2_stacks_one() : m.scan2_stacks({ count: p.affectedStacks })} · ${
			p.affectedImages === 1 ? m.scan2_images_one() : m.scan2_images({ count: p.affectedImages })
		}`;

	const scopeText = (p: ScanPolicy) => {
		switch (p.scope) {
			case 'stack':
				return m.scan2_scope_stack_row({ env: p.environmentName ?? '–' });
			case 'label':
				return p.affectedEnvironments === 1
					? m.scan2_scope_label_row_one()
					: m.scan2_scope_label_row({ count: p.affectedEnvironments });
			default:
				return m.scan2_scope_default_row();
		}
	};

	// The hours are bold inside the sentence.
	const rescanParts = $derived(m.scan2_rescan_text({ hours: '\u0000' }).split('\u0000'));

	// ---- exceptions ----
	let exOpen = $state(false);
	let exTarget = $state<ScanException | undefined>();
	let exExtend = $state(false);

	function openException(x?: ScanException, extend = false) {
		exTarget = x;
		exExtend = extend;
		exOpen = true;
	}

	const groups: { key: 'cf' | 'cu' | 'hf'; label: () => string; short: boolean }[] = [
		{ key: 'cf', label: () => m.scan2_class_critical_fixed_long(), short: false },
		{ key: 'cu', label: () => m.scan2_class_critical_unfixed(), short: false }
	];

	function getAction(k: 'cf' | 'cu' | 'hf'): ScanPolicyAction {
		return k === 'cf' ? critFixed : k === 'cu' ? critUnfixed : highFixed;
	}

	function setAction(k: 'cf' | 'cu' | 'hf', a: ScanPolicyAction) {
		if (k === 'cf') critFixed = a;
		else if (k === 'cu') critUnfixed = a;
		else highFixed = a;
	}
</script>

{#snippet segmented(k: 'cf' | 'cu' | 'hf', label: string, short: boolean)}
	<div
		role="radiogroup"
		aria-label={label}
		class="grid grid-cols-3 gap-0.5 rounded-[9px] bg-[#f1f3f7] p-[3px]"
	>
		{#each ACTIONS as a (a)}
			{@const on = getAction(k) === a}
			<button
				type="button"
				role="radio"
				aria-checked={on}
				disabled={!canManage}
				class="h-[30px] rounded-[7px] {short ? 'text-xs' : 'text-[13px]'} {on
					? `bg-card font-semibold shadow-[0_1px_2px_rgba(16,24,40,0.12)] ${actionInk(a)}`
					: 'font-medium text-ink-muted hover:text-ink'}"
				onclick={() => setAction(k, a)}
			>
				{actionLabel(a, short)}
			</button>
		{/each}
	</div>
{/snippet}

{#if failure}
	<Notice kind="error" title={m.scan2_load_failed()}>{failure}</Notice>
{/if}

{#if !policies}
	{#if !failure}<Spinner label={m.common_loading()} />{/if}
{:else}
	<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1.55fr)_minmax(340px,1fr)]">
		<section
			aria-labelledby="scan2-policies-title"
			class="overflow-hidden rounded-xl border border-line bg-card"
		>
			<div
				class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-4"
			>
				<h2
					id="scan2-policies-title"
					class="flex items-center gap-2 font-display text-base font-bold"
				>
					{m.scan2_policies_title()}
					<HelpButton id="scans.policies" label={m.scan2_policies_title()} />
				</h2>
				<span class="text-xs text-ink-muted">{m.scan2_policies_rule()}</span>
			</div>
			<div class="overflow-x-auto">
				<table class="t w-full">
					<thead>
						<tr>
							<th scope="col" class="w-[30%]">{m.scan2_col_scope()}</th>
							<th scope="col" class="w-[24%]">{m.scan2_class_critical_fixed()}</th>
							<th scope="col" class="w-[24%]">{m.scan2_col_high()}</th>
							<th scope="col" class="w-[22%]">{m.scan2_col_affected()}</th>
						</tr>
					</thead>
					<tbody>
						{#each policies as p (p.id)}
							{@const sel = p.id === selectedId && !creating}
							<tr
								class="{sel ? 'bg-select' : 'hover:bg-brand-light'} {p.enabled ? '' : 'opacity-60'}"
							>
								<th scope="row" class={sel ? 'shadow-[inset_3px_0_0_var(--color-brand-blue)]' : ''}>
									<button
										type="button"
										class="flex flex-col items-start gap-1 text-left"
										aria-pressed={sel}
										onclick={() => select(p)}
									>
										{#if p.scope === 'label'}
											<span
												class="rounded-md px-2 py-0.5 font-mono text-xs {sel
													? 'border border-line-strong bg-card text-brand-blue'
													: 'bg-[#f1f3f7] text-[#344054]'}"
											>
												{p.label.join(', ')}
											</span>
										{:else}
											<b class="text-sm">
												{p.scope === 'stack' ? (p.stackName ?? '–') : m.scan2_scope_default()}
											</b>
										{/if}
										<span class="text-xs font-normal text-ink-muted">
											{scopeText(p)}{p.enabled ? '' : ` · ${m.scan2_policy_off()}`}
										</span>
									</button>
								</th>
								<td>
									<span
										class="inline-flex rounded-md px-2 py-[3px] text-xs font-bold {actionBadge(
											p.criticalFixed
										)}"
									>
										{actionLabel(p.criticalFixed)}
									</span>
								</td>
								<td>
									<div class="flex flex-col items-start gap-1">
										<span
											class="rounded-md px-2 py-[3px] text-xs font-bold {actionBadge(p.highFixed)}"
										>
											{actionLabel(p.highFixed)}
										</span>
										{#if p.highFixed !== 'show'}
											<span class="text-xs text-ink-muted">
												{m.scan2_high_threshold_row({ count: p.highThreshold })}
											</span>
										{/if}
									</div>
								</td>
								<td><span class="text-xs text-ink-muted">{affectedText(p)}</span></td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		</section>

		{#if creating || selected}
			<aside
				aria-labelledby="scan2-editor-title"
				class="flex flex-col rounded-xl border border-line-strong bg-card"
			>
				<div class="flex items-center justify-between gap-3 border-b border-line px-[18px] py-4">
					<h2 id="scan2-editor-title" class="font-display text-base font-bold">
						{#if creating}
							{m.scan2_policy_new()}
						{:else if selected?.scope === 'label'}
							{m.scan2_policy_heading()}
							<span class="font-mono text-sm text-brand-blue">{selected.label.join(', ')}</span>
						{:else if selected}
							{m.scan2_policy_heading()} {policyTitle(selected)}
						{/if}
					</h2>
					<Toggle
						checked={enabled}
						label={m.scan2_policy_enabled()}
						disabled={!canManage}
						onchange={(on) => (enabled = on)}
					/>
				</div>
				<div class="flex flex-col gap-4 px-[18px] py-4">
					{#if editFailure}<Notice kind="error">{editFailure}</Notice>{/if}
					{#if creating}
						<fieldset class="flex flex-col gap-2">
							<legend class="mb-2 flex items-center gap-1.5 text-[13px] font-semibold">
								{m.scan2_col_scope()}
								<HelpButton id="scans.policies.scope" label={m.scan2_col_scope()} />
							</legend>
							<div class="flex gap-4 text-[13px]">
								<label class="flex items-center gap-2">
									<input type="radio" class="accent-brand-blue" value="label" bind:group={scope} />
									{m.scan2_scope_label()}
								</label>
								<label class="flex items-center gap-2">
									<input type="radio" class="accent-brand-blue" value="stack" bind:group={scope} />
									{m.scan2_scope_stack()}
								</label>
							</div>
							{#if scope === 'stack'}
								<select class="input h-9" bind:value={stackId} aria-label={m.scan2_scope_stack()}>
									<option value="">{m.scan2_pick_stack()}</option>
									{#each stacks as s (s.id)}
										<option value={s.id}>{s.name} · {s.env}</option>
									{/each}
								</select>
							{:else}
								<input
									class="input h-9 font-mono text-[13px]"
									bind:value={labelText}
									placeholder="env=prod"
									aria-label={m.scan2_scope_label()}
									list="scan2-label-list"
								/>
								<datalist id="scan2-label-list">
									{#each labelSummary?.labels ?? [] as l (l.value)}
										<option value={l.value}></option>
									{/each}
								</datalist>
								<span class="text-xs text-ink-muted">{m.scan2_label_hint()}</span>
							{/if}
						</fieldset>
					{/if}
					{#each groups as g (g.key)}
						<div class="flex flex-col gap-2">
							<span class="flex items-center gap-1.5 text-[13px] font-semibold">
								{g.label()}
								<HelpButton id="scans.policies.action" label={g.label()} />
							</span>
							{@render segmented(g.key, g.label(), g.short)}
						</div>
					{/each}
					<div class="flex flex-col gap-2">
						<span class="text-[13px] font-semibold">{m.scan2_class_high_fixed()}</span>
						<div class="grid grid-cols-[minmax(0,1fr)_150px] gap-2">
							{@render segmented('hf', m.scan2_class_high_fixed(), true)}
							<label
								class="flex h-9 items-center gap-1.5 rounded-lg border border-line-strong px-2.5 text-[13px]"
							>
								<span class="text-ink-muted">{m.scan2_threshold_from()}</span>
								<input
									type="number"
									min="1"
									max="10000"
									class="w-[42px] border-0 bg-transparent font-semibold outline-none"
									aria-label={m.scan2_threshold_label()}
									bind:value={threshold}
									disabled={!canManage}
								/>
								<span class="text-ink-muted">{m.scan2_threshold_findings()}</span>
							</label>
						</div>
					</div>
					<label class="flex items-start gap-2.5 text-[13px] leading-normal">
						<input
							type="checkbox"
							class="mt-[3px] accent-brand-blue"
							bind:checked={rescan}
							disabled={!canManage}
						/>
						<span>
							{rescanParts[0]}<b>{rescanHours} h</b>{rescanParts[1] ?? ''}
						</span>
					</label>
					<label class="flex items-start gap-2.5 text-[13px] leading-normal">
						<input
							type="checkbox"
							class="mt-[3px] accent-brand-blue"
							bind:checked={adminOverride}
							disabled={!canManage}
						/>
						<span>{m.scan2_admin_override()}</span>
					</label>
					{#if canManage}
						<div class="flex items-center justify-end gap-2">
							{#if selected && selected.scope !== 'default' && !creating}
								<button
									type="button"
									class="btn btn-ghost btn-sm mr-auto h-9 text-danger-ink"
									disabled={busy}
									onclick={remove}
								>
									{m.common_delete()}
								</button>
							{/if}
							<button type="button" class="btn btn-ghost h-9 text-[13px]" onclick={cancel}>
								{m.common_cancel()}
							</button>
							<button
								type="button"
								class="btn btn-primary h-9 text-[13px]"
								disabled={busy || (creating && scope === 'stack' && !stackId)}
								onclick={save}
							>
								{m.common_save()}
							</button>
						</div>
					{/if}
				</div>
			</aside>
		{/if}
	</div>

	<section
		aria-labelledby="scan2-ex-title"
		class="overflow-hidden rounded-xl border border-line bg-card"
	>
		<div
			class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-4"
		>
			<div>
				<h2 id="scan2-ex-title" class="flex items-center gap-1.5 font-display text-base font-bold">
					{m.scan2_exceptions_title()}
					<HelpButton id="scans.exceptions" label={m.scan2_exceptions_title()} />
				</h2>
				<p class="mt-1 text-xs text-ink-muted">{m.scan2_exceptions_text()}</p>
			</div>
			{#if canManage}
				<button
					type="button"
					class="h-[34px] rounded-lg border border-line-strong bg-card px-3 text-[13px] font-semibold text-brand-blue hover:bg-select"
					onclick={() => openException()}
				>
					+ {m.scan2_exception_add()}
				</button>
			{/if}
		</div>
		<div class="overflow-x-auto">
			<table class="t w-full min-w-[860px]">
				<thead>
					<tr>
						<th scope="col" class="w-[16%]">{m.scan2_col_cve()}</th>
						<th scope="col" class="w-[22%]">{m.scan2_col_image()}</th>
						<th scope="col" class="w-[30%]">{m.scan2_col_reason()}</th>
						<th scope="col" class="w-[14%]">{m.scan2_col_created()}</th>
						<th scope="col" class="w-[12%]">{m.scan2_col_expires()}</th>
						<th scope="col" class="w-[6%]"><span class="sr-only">{m.scan2_col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each exceptions ?? [] as x (x.id)}
						{@const left = daysLeft(x.expiresAt)}
						<tr>
							<th scope="row">
								<div class="flex flex-col items-start gap-1">
									<span
										class="font-mono text-[13px] font-medium {x.expired ? 'text-ink-muted' : ''}"
									>
										{x.vulnId}
									</span>
									{#if x.severity}
										<span
											class="rounded px-1.5 py-px text-[11px] font-bold {severityBadge(x.severity)}"
										>
											{x.severity}
										</span>
									{/if}
								</div>
							</th>
							<td>
								<div class="flex flex-col gap-0.5">
									<span class="font-mono text-xs break-all">{x.image}</span>
									{#if x.package}<span class="text-xs text-ink-muted">{x.package}</span>{/if}
								</div>
							</td>
							<td class={x.expired ? 'text-ink-muted' : ''}>{x.reason}</td>
							<td>
								<div class="flex flex-col gap-0.5">
									<span>{x.createdBy}</span>
									<span class="text-xs text-ink-muted">{formatDay(x.createdAt)}</span>
								</div>
							</td>
							<td>
								{#if x.expired}
									<span
										class="inline-flex rounded-full bg-chip-error px-2 py-0.5 text-[11px] font-bold text-danger-ink"
									>
										{m.scan2_expired()}
									</span>
								{:else if left <= 14}
									<span class="font-semibold text-[#92400e]">
										{left <= 1 ? m.scan2_expires_tomorrow() : m.scan2_expires_in({ days: left })}
									</span>
								{:else}
									{formatDay(x.expiresAt)}
								{/if}
							</td>
							<td class="text-right">
								{#if canManage}
									<button
										type="button"
										class="font-semibold text-brand-blue hover:underline"
										onclick={() => openException(x, x.expired || left <= 14)}
									>
										{x.expired || left <= 14 ? m.scan2_extend() : m.scan2_change()}
									</button>
								{/if}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="6" class="py-8 text-center text-ink-muted">
								{m.scan2_exceptions_empty()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</section>
{/if}

<ScanExceptionDialog
	bind:open={exOpen}
	exception={exTarget}
	extend={exExtend}
	onsaved={() => load()}
/>

<style>
	.t {
		border-collapse: separate;
		border-spacing: 0;
	}
	.t thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: var(--color-brand-light);
		border-bottom: 1px solid var(--color-line);
	}
	.t tbody th {
		text-align: left;
		font-weight: 400;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: top;
	}
	.t td {
		font-size: 13px;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: top;
	}
	.t tbody tr:last-child td,
	.t tbody tr:last-child th {
		border-bottom: 0;
	}
</style>
