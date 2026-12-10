<script lang="ts">
	import HelpButton from './HelpButton.svelte';
	import PageHelpButton from './PageHelpButton.svelte';
	import { Ban, Check, Info, Rocket, TriangleAlert } from '@lucide/svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import ScanExceptionDialog from './ScanExceptionDialog.svelte';
	import Spinner from './Spinner.svelte';
	import StackPlanSummary from './StackPlanSummary.svelte';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type ScanCheck,
		type ScanCheckItem,
		type ScanExceptionInput,
		type StackDetail,
		type StackOperation,
		type StackPlan,
		type ValidationResult
	} from '#lib/api/client.ts';
	import { scannerLabel, scanHref } from '#lib/jobs.ts';
	import { policyTitle, severityBadge } from '#lib/scanpolicies.ts';
	import { session } from '#lib/session.svelte.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		stack,
		dirty,
		plan,
		validation,
		busy,
		onsave,
		onstarted,
		ondraftchanged
	}: {
		open?: boolean;
		stack: StackDetail;
		/** The editor has unsaved changes; they are saved before the deploy. */
		dirty: boolean;
		/** Prediction for the editor contents (from the editor panel). */
		plan?: StackPlan;
		validation?: ValidationResult;
		busy: boolean;
		/** Saves the editor; resolves to false if that failed. */
		onsave: () => Promise<boolean>;
		onstarted: (op: StackOperation) => void;
		/** The draft was changed here (suggested tag taken over); reload it. */
		ondraftchanged?: () => Promise<void> | void;
	} = $props();

	const stackId = $derived(stack.id ?? '');

	let comment = $state('');
	let pull = $state(false);
	let deploying = $state(false);
	let failure = $state('');

	// Scan policy check
	let check = $state<ScanCheck | undefined>();
	let checking = $state(false);
	let scanning = $state(false);
	let checkFailure = $state('');
	let overrideReason = $state('');
	let overrideError = $state('');
	let overrideInput = $state<HTMLInputElement | undefined>();
	let checkSeq = 0;

	$effect(() => {
		if (open) {
			failure = '';
			overrideReason = '';
			overrideError = '';
			void runCheck(true);
		}
	});

	/** Evaluates the policy; with `scan`, missing or old results are scanned first. */
	async function runCheck(scan: boolean) {
		const seq = ++checkSeq;
		checking = true;
		checkFailure = '';
		try {
			const canScan = scan && session.canEnv('scan:run', stack.environmentId);
			let c = await call(
				api.POST('/stacks/{stackId}/scan-check', {
					params: { path: { stackId } },
					body: { scan: canScan }
				})
			);
			if (seq !== checkSeq) return;
			if (c.scanJobId) {
				check = c;
				scanning = true;
				await waitForJob(c.scanJobId);
				if (seq !== checkSeq) return;
				c = await call(
					api.POST('/stacks/{stackId}/scan-check', {
						params: { path: { stackId } },
						body: { scan: false }
					})
				);
			}
			if (seq === checkSeq) check = c;
		} catch (err) {
			if (seq === checkSeq) checkFailure = errorMessage(err);
		} finally {
			if (seq === checkSeq) {
				checking = false;
				scanning = false;
			}
		}
	}

	async function waitForJob(jobId: string) {
		const until = Date.now() + 20 * 60_000;
		while (open && Date.now() < until) {
			await new Promise((r) => setTimeout(r, 2000));
			const d = await call(api.GET('/jobs/{jobId}', { params: { path: { jobId } } }));
			if (d.job.status !== 'queued' && d.job.status !== 'running') return;
		}
	}

	const invalid = $derived(validation != null && !validation.valid);
	const missing = $derived(validation?.missingVariables ?? []);
	const blocked = $derived(check?.decision === 'block');
	const blockItems = $derived((check?.items ?? []).filter((i) => i.action === 'block'));
	const warnItems = $derived((check?.items ?? []).filter((i) => i.action === 'warn'));
	const canException = $derived(session.can('scan:policy'));

	/** Findings grouped per image and class, e.g. "3 × High". */
	function groupItems(items: ScanCheckItem[]) {
		const groups = new Map<string, { image: string; items: ScanCheckItem[] }>();
		for (const it of items) {
			const key = `${it.image}\u0000${it.class}`;
			const g = groups.get(key) ?? { image: it.image, items: [] };
			g.items.push(it);
			groups.set(key, g);
		}
		return [...groups.values()];
	}

	// Long lists: the first blocking findings one by one, the rest grouped.
	const blockShown = $derived(blockItems.length > 6 ? blockItems.slice(0, 4) : blockItems);
	const blockGroups = $derived(groupItems(blockItems.slice(blockShown.length)));
	const warnGroups = $derived(groupItems(warnItems));

	/** Services named in the block text ("Das Image von api …"). */
	const blockServices = $derived([...new Set(blockItems.map((i) => i.service))]);

	const blockText = $derived.by(() => {
		const services = blockServices.join(', ');
		const n = blockItems.length;
		const fixed = blockItems.every((i) => i.class === 'critical_fixed');
		if (fixed) {
			return n === 1
				? m.scan2_blocked_fixed_one({ services, name: stack.name })
				: m.scan2_blocked_fixed({ services, count: n, name: stack.name });
		}
		return n === 1
			? m.scan2_blocked_text_one({ services, name: stack.name })
			: m.scan2_blocked_text({ services, count: n, name: stack.name });
	});

	const newest = $derived.by(() => {
		const scanned = (check?.images ?? []).filter((i) => i.scannedAt);
		scanned.sort((a, b) => (b.scannedAt ?? '').localeCompare(a.scannedAt ?? ''));
		return scanned[0];
	});
	const allScanned = $derived(!!check && check.images.every((i) => i.state === 'fresh'));
	const changedServices = $derived(
		(plan?.services ?? []).filter((s) => s.action === 'create' || s.action === 'recreate').length
	);
	const subtitle = $derived(
		[
			m.scan2_deploy_revision({ rev: (stack.activeRevision ?? 0) + 1 }),
			plan?.services
				? changedServices === 1
					? m.scan2_deploy_services_one()
					: m.scan2_deploy_services({ count: changedServices })
				: ''
		]
			.filter(Boolean)
			.join(' · ')
	);

	/** "high" → "High" as in the scan pages. */
	const sevName = (s: string | undefined) =>
		s ? s.charAt(0).toUpperCase() + s.slice(1).toLowerCase() : '';

	const scanLink = (image: string) => {
		const i = check?.images.find((x) => x.image === image && x.scanId);
		return i?.scanId ? scanHref(i.scanId) : '/scans?tab=policies';
	};

	async function deploy(override = false) {
		if (override && !overrideReason.trim()) {
			overrideError = m.scan2_override_reason_missing();
			overrideInput?.focus();
			return;
		}
		deploying = true;
		failure = '';
		try {
			if (dirty && !(await onsave())) {
				failure = m.stk_deploy_save_failed();
				return;
			}
			const op = await call(
				api.POST('/stacks/{stackId}/deploy', {
					params: { path: { stackId } },
					body: {
						comment: comment.trim() || undefined,
						pull,
						overrideReason: override ? overrideReason.trim() : undefined
					}
				})
			);
			comment = '';
			pull = false;
			open = false;
			onstarted(op);
		} catch (err) {
			if (err instanceof ApiFailure && err.code === 'scan_policy_blocked') {
				await runCheck(false);
			} else {
				failure = errorMessage(err);
			}
		} finally {
			deploying = false;
		}
	}

	// Exceptions from the dialog
	let exOpen = $state(false);
	let exPreset = $state<Partial<ScanExceptionInput>>({});

	function addException(it: ScanCheckItem) {
		exPreset = {
			vulnId: it.vulnId,
			image: it.image,
			package: it.pkgName,
			severity: it.severity.toUpperCase()
		};
		exOpen = true;
	}

	// Suggested newer tag: replace the image in the saved draft.
	let replacing = $state(false);

	async function takeTag(from: string, to: string) {
		replacing = true;
		failure = '';
		try {
			if (dirty && !(await onsave())) {
				failure = m.stk_deploy_save_failed();
				return;
			}
			const s = await call(api.GET('/stacks/{stackId}', { params: { path: { stackId } } }));
			const esc = from.replace(/[.*+?^${}()|[\]\\/]/g, '\\$&');
			const re = new RegExp(`^(\\s*image:\\s*["']?)${esc}(["']?\\s*(#.*)?)$`, 'gm');
			const next = s.draft.compose.replace(re, `$1${to}$2`);
			if (next === s.draft.compose) {
				failure = m.scan2_suggest_not_found({ image: from });
				return;
			}
			await call(
				api.PUT('/stacks/{stackId}/draft', {
					params: { path: { stackId } },
					body: { compose: next, env: s.draft.env, version: s.draft.version }
				})
			);
			await ondraftchanged?.();
			await runCheck(true);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			replacing = false;
		}
	}
</script>

{#snippet checkRow(state: 'ok' | 'fail' | 'warn' | 'busy', label: string, detail: string)}
	<div class="flex items-center justify-between gap-3">
		<span
			class="flex items-center gap-2 {state === 'fail'
				? 'font-semibold text-danger-ink'
				: state === 'warn'
					? 'font-semibold text-[#92400e]'
					: ''}"
		>
			{#if state === 'ok'}
				<Check class="size-3.5 text-success-ink" strokeWidth={2.6} aria-hidden="true" />
			{:else if state === 'fail'}
				<Ban class="size-3.5" strokeWidth={2.4} aria-hidden="true" />
			{:else if state === 'warn'}
				<TriangleAlert class="size-3.5" aria-hidden="true" />
			{:else}
				<span class="size-3.5 animate-pulse rounded-full bg-line-strong" aria-hidden="true"></span>
			{/if}
			{label}
		</span>
		<span class="text-right text-ink-muted">{detail}</span>
	</div>
{/snippet}

<Modal
	bind:open
	title={m.stk_deploy_title({ name: stack.name })}
	description={subtitle || undefined}
	size="dialog"
>
	<div class="flex flex-col gap-4">
		<div class="-mt-1 flex items-center justify-end gap-2">
			<HelpButton id="stacks.deploy.scan" label={m.scan2_check_scanned()} />
			<PageHelpButton id="stacks.deploy" compact />
		</div>
		{#if failure}
			<Notice kind="error" title={m.deploy_failed_start()}>{failure}</Notice>
		{/if}
		{#if dirty}
			<Notice kind="info">{m.stk_deploy_saves_first()}</Notice>
		{/if}
		{#if invalid}
			<Notice kind="error" title={m.editor_invalid()}>{m.stk_deploy_invalid()}</Notice>
		{:else if missing.length}
			<Notice kind="warning">{m.stk_check_vars_missing({ names: missing.join(', ') })}</Notice>
		{/if}

		<div class="flex flex-col gap-2 text-[13px]" aria-live="polite">
			{@render checkRow(
				invalid ? 'fail' : validation ? 'ok' : 'busy',
				invalid ? m.scan2_check_syntax_failed() : m.scan2_check_syntax(),
				'compose.yaml'
			)}
			{#if checkFailure}
				{@render checkRow('warn', m.scan2_check_failed(), checkFailure)}
			{:else if scanning}
				{@render checkRow('busy', m.scan2_check_scanning(), '')}
			{:else if check}
				{@render checkRow(
					allScanned ? 'ok' : 'warn',
					allScanned ? m.scan2_check_scanned() : m.scan2_check_not_scanned(),
					newest
						? `${scannerLabel(newest.scanner)}${newest.scannerVersion ? ' ' + newest.scannerVersion : ''} · ${formatRelative(newest.scannedAt)}`
						: ''
				)}
				{@render checkRow(
					blocked ? 'fail' : check.decision === 'warn' ? 'warn' : 'ok',
					blocked
						? m.scan2_check_policy_violated()
						: check.decision === 'warn'
							? m.scan2_check_policy_warn()
							: m.scan2_check_policy_ok(),
					m.scan2_check_policy_name({ name: policyTitle(check.policy) })
				)}
			{:else if checking}
				{@render checkRow('busy', m.scan2_check_running(), '')}
			{/if}
		</div>

		{#if check && (blockItems.length || warnItems.length)}
			<div
				class="overflow-hidden rounded-[10px] border {blocked
					? 'border-[#f5b5b5]'
					: 'border-[#f6d79c]'}"
			>
				{#if blocked}
					<div class="flex flex-col gap-1 bg-chip-error px-3.5 py-3">
						<b class="text-sm text-danger-ink">{m.scan2_blocked_title()}</b>
						<span class="text-[13px] leading-normal text-[#7f1d1d]">
							{blockText}
						</span>
					</div>
				{:else}
					<div class="flex flex-col gap-1 bg-chip-warn px-3.5 py-3">
						<b class="text-sm text-[#92400e]">{m.scan2_warn_title()}</b>
						<span class="text-[13px] leading-normal text-[#78350f]">{m.scan2_warn_text()}</span>
					</div>
				{/if}
				<ul class="flex flex-col">
					{#each blockShown as it (it.vulnId + it.image + it.pkgName)}
						<li
							class="grid grid-cols-[150px_minmax(0,1fr)_auto] items-center gap-3 border-t border-[#f5d0d0] px-3.5 py-3 text-[13px]"
						>
							<span class="flex flex-col items-start gap-1">
								<span class="font-mono font-medium">{it.vulnId}</span>
								<span
									class="rounded px-1.5 py-px text-[11px] font-bold {severityBadge(it.severity)}"
								>
									{it.severity.toUpperCase()}
								</span>
							</span>
							<span class="flex min-w-0 flex-col gap-0.5">
								<span class="break-words">
									{it.pkgName} <span class="font-mono">{it.installedVersion}</span>
									{#if it.fixedVersion}
										→ {m.scan2_fix_in()}
										<span class="font-mono text-success-ink">{it.fixedVersion}</span>
									{/if}
								</span>
								<span class="truncate text-xs text-ink-muted">{it.image}</span>
							</span>
							{#if canException}
								<button
									type="button"
									class="h-[30px] rounded-md border border-line bg-card px-2.5 text-xs font-medium whitespace-nowrap hover:border-line-strong"
									onclick={() => addException(it)}
								>
									{m.scan2_exception_add()}
								</button>
							{:else}
								<span></span>
							{/if}
						</li>
					{/each}
					{#each blockGroups as g (g.image + g.items[0]?.class)}
						{@const first = g.items[0]}
						<li
							class="grid grid-cols-[150px_minmax(0,1fr)_auto] items-center gap-3 border-t border-[#f5d0d0] px-3.5 py-3 text-[13px]"
						>
							<span class="flex flex-col items-start gap-1">
								<span class="font-semibold">{g.items.length} × {sevName(first?.severity)}</span>
								<span
									class="rounded px-1.5 py-px text-[11px] font-bold {severityBadge(
										first?.severity
									)}"
								>
									{m.scan2_blocked_badge()}
								</span>
							</span>
							<span class="flex min-w-0 flex-col gap-0.5">
								<span class="break-words">
									{g.image} ·
									{first?.class === 'critical_unfixed'
										? m.scan2_no_fix_yet()
										: m.scan2_fix_available()}
								</span>
								<span class="text-xs text-ink-muted">{m.scan2_more_blocking()}</span>
							</span>
							<a
								href={scanLink(g.image)}
								class="text-xs font-semibold whitespace-nowrap text-brand-blue hover:underline"
							>
								{m.scan2_details()}
							</a>
						</li>
					{/each}
					{#each warnGroups as g (g.image + g.items[0]?.class)}
						{@const first = g.items[0]}
						<li
							class="grid grid-cols-[150px_minmax(0,1fr)_auto] items-center gap-3 border-t border-[#f5d0d0] bg-[#fffaf0] px-3.5 py-3 text-[13px]"
						>
							<span class="flex flex-col items-start gap-1">
								<span class="font-semibold">
									{g.items.length} × {sevName(first?.severity)}
								</span>
								<span
									class="rounded bg-chip-warn px-1.5 py-px text-[11px] font-bold text-[#92400e]"
								>
									{m.scan2_warning_badge()}
								</span>
							</span>
							<span class="flex min-w-0 flex-col gap-0.5">
								<span class="break-words">
									{g.image} ·
									{first?.class === 'critical_unfixed'
										? m.scan2_no_fix_yet()
										: m.scan2_fix_available()}
								</span>
								<span class="text-xs text-ink-muted">{m.scan2_policy_warns_only()}</span>
							</span>
							<a
								href={scanLink(g.image)}
								class="text-xs font-semibold whitespace-nowrap text-brand-blue hover:underline"
							>
								{m.scan2_details()}
							</a>
						</li>
					{/each}
				</ul>
			</div>
		{/if}

		{#each check?.suggestions ?? [] as sg (sg.image)}
			<div
				class="flex items-start gap-3 rounded-[10px] border border-chip-info-line bg-chip-info px-3.5 py-3 text-[13px] leading-normal"
			>
				<Info class="mt-0.5 size-4 shrink-0 text-brand-blue" aria-hidden="true" />
				<span class="flex-1">
					<b>{m.scan2_suggest_label()}</b>
					{#if sg.kind === 'newer_tag' && sg.newImage}
						{m.scan2_suggest_tag_before()}
						<span class="font-mono">{sg.newImage}</span>
						{m.scan2_suggest_tag_after({ service: sg.service })}
					{:else}
						{m.scan2_suggest_digest({ image: sg.image })}
					{/if}
				</span>
				{#if sg.kind === 'newer_tag' && sg.newImage}
					<button
						type="button"
						class="h-[30px] shrink-0 rounded-md border border-chip-info-line bg-card px-2.5 text-xs font-semibold text-brand-blue disabled:opacity-50"
						disabled={replacing || !session.canEnv('stack:write', stack.environmentId)}
						onclick={() => sg.newImage && takeTag(sg.image, sg.newImage)}
					>
						{m.scan2_suggest_take()}
					</button>
				{:else}
					<button
						type="button"
						class="h-[30px] shrink-0 rounded-md border border-chip-info-line bg-card px-2.5 text-xs font-semibold text-brand-blue"
						aria-pressed={pull}
						onclick={() => (pull = true)}
					>
						{pull ? m.scan2_suggest_pull_on() : m.scan2_suggest_pull()}
					</button>
				{/if}
			</div>
		{/each}

		{#if blocked && check}
			<details open={check.canOverride} class="rounded-[10px] border border-line px-3.5 py-3">
				<summary class="cursor-pointer text-[13px] font-semibold">
					{check.overrideNeedsPermission
						? m.scan2_override_title_admin()
						: m.scan2_override_title()}
				</summary>
				<div class="mt-2.5 flex flex-col gap-2">
					{#if check.canOverride}
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.scan2_override_reason()}</span>
							<input
								bind:this={overrideInput}
								class="input h-[38px] text-[13px]"
								maxlength={500}
								bind:value={overrideReason}
								aria-invalid={overrideError ? 'true' : undefined}
								placeholder={m.scan2_override_placeholder()}
								oninput={() => (overrideError = '')}
							/>
							{#if overrideError}
								<span class="text-xs font-medium text-danger-ink">{overrideError}</span>
							{/if}
						</label>
					{:else}
						<p class="text-[13px] text-ink-muted">{m.scan2_override_not_allowed()}</p>
					{/if}
				</div>
			</details>
		{:else}
			<section class="flex flex-col gap-2" aria-labelledby="stk-deploy-plan">
				<h3 id="stk-deploy-plan" class="text-sm font-semibold">{m.stk_plan_title()}</h3>
				{#if plan}
					<StackPlanSummary {plan} activeRevision={stack.activeRevision} />
				{:else if !invalid}
					<Spinner label={m.stk_plan_running()} />
				{/if}
			</section>
			<div class="flex flex-col gap-1.5">
				<label for="stk-deploy-comment" class="text-sm font-medium">{m.deploy_comment()}</label>
				<textarea
					id="stk-deploy-comment"
					class="input h-20 resize-y py-2"
					maxlength={500}
					placeholder={m.deploy_comment_placeholder()}
					bind:value={comment}></textarea>
			</div>
			<label class="flex items-start gap-3 text-sm">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={pull} />
				<span>
					<span class="flex items-center gap-1.5 font-medium">
						{m.deploy_pull()}
						<HelpButton id="stacks.deploy.pull" label={m.deploy_pull()} />
					</span>
					<span class="block text-ink-muted">{m.deploy_pull_hint()}</span>
				</span>
			</label>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		{#if blocked}
			<button
				type="button"
				class="btn border border-[#f5b5b5] bg-card text-danger-ink hover:bg-chip-error"
				disabled={busy || deploying || invalid || !check?.canOverride}
				onclick={() => deploy(true)}
			>
				{m.scan2_deploy_anyway()}
			</button>
		{/if}
		<button
			type="button"
			class="btn {blocked ? 'bg-line text-ink-faint' : 'btn-primary'}"
			disabled={busy || deploying || invalid || blocked || scanning}
			onclick={() => deploy(false)}
		>
			{#if !blocked}<Rocket class="size-4" aria-hidden="true" />{/if}{m.deploy_button()}
		</button>
	{/snippet}
</Modal>

<ScanExceptionDialog bind:open={exOpen} preset={exPreset} onsaved={() => runCheck(false)} />
