<script lang="ts">
	import HelpButton from './HelpButton.svelte';
	import { ChevronDown, Plus, Trash2, X } from '@lucide/svelte';
	import ActionMeter from './ActionMeter.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import {
		assistantUsage,
		nextText,
		weekdays,
		weekdayShort,
		windowText,
		type AssistantRules,
		type MaintenanceWindow,
		type Weekday
	} from '#lib/approvals.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	type Repo = components['schemas']['BackupRepository'];

	const canManage = $derived(session.can('assistant:manage'));

	let rules = $state<AssistantRules | undefined>();
	let windows = $state<MaintenanceWindow[] | undefined>();
	let environments = $state<Environment[]>([]);
	let repos = $state<Repo[] | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let now = $state(Date.now());

	// Window editor: id of the window ('' = new) or undefined when closed.
	let editing = $state<string | undefined>();
	let fName = $state('');
	let fStart = $state('');
	let fEnd = $state('');
	let fDays = $state<Weekday[]>([]);
	let fWeek = $state(0);
	let fLabels = $state<string[]>([]);
	let fLabel = $state('');
	let fError = $state('');
	let deleteOpen = $state(false);

	// Rules form
	let limit = $state('200');
	let showBackup = $state(false);
	let repoId = $state('');
	let days = $state('14');

	const zones =
		typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : [];

	function edit(w?: MaintenanceWindow) {
		editing = w?.id ?? '';
		fName = w?.name ?? '';
		fStart = w?.start ?? '22:00';
		fEnd = w?.end ?? '02:00';
		fDays = w ? [...w.weekdays] : [...weekdays];
		fWeek = w?.weekOfMonth ?? 0;
		fLabels = w ? [...w.labels] : [];
		fLabel = '';
		fError = '';
	}

	async function load() {
		try {
			const [r, w, envs] = await Promise.all([
				call(api.GET('/assistant/rules')),
				call(api.GET('/assistant/windows')),
				call(api.GET('/environments')).catch(() => [] as Environment[]),
				assistantUsage.refresh()
			]);
			rules = r;
			windows = w;
			environments = envs;
			limit = String(r.dailyLimit);
			repoId = r.backupRepositoryId ?? '';
			days = String(r.backupRetentionDays);
			if (editing === undefined && w[0] && canManage) edit(w[0]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
		if (session.can('backup:read')) {
			repos = await call(api.GET('/backup-repositories')).catch(() => []);
		}
	}

	$effect(() => {
		void load();
		const t = setInterval(() => (now = Date.now()), 30000);
		return () => clearInterval(t);
	});

	async function putRules(body: components['schemas']['AssistantRulesUpdate']) {
		busy = true;
		try {
			rules = await call(api.PUT('/assistant/rules', { body }));
			limit = String(rules.dailyLimit);
			repoId = rules.backupRepositoryId ?? '';
			days = String(rules.backupRetentionDays);
			toasts.success(m.ai_settings_saved());
			void assistantUsage.refresh();
			return true;
		} catch (err) {
			toasts.error(m.ai_settings_save_failed(), errorMessage(err));
			if (rules) limit = String(rules.dailyLimit);
			return false;
		} finally {
			busy = false;
		}
	}

	function saveLimit() {
		const n = Number(limit);
		if (!rules || n === rules.dailyLimit) return;
		if (!Number.isInteger(n) || n < 1) {
			limit = String(rules.dailyLimit);
			toasts.error(m.asst2_limit_invalid());
			return;
		}
		void putRules({ dailyLimit: n });
	}

	function toggleBackup() {
		if (!rules) return;
		if (!rules.backupBeforeChange && !rules.backupRepositoryId) {
			showBackup = true;
			return;
		}
		void putRules({ backupBeforeChange: !rules.backupBeforeChange });
	}

	async function saveBackup(e: SubmitEvent) {
		e.preventDefault();
		if (!repoId) return;
		if (
			await putRules({
				backupRepositoryId: repoId,
				backupRetentionDays: Number(days),
				backupBeforeChange: true
			})
		) {
			showBackup = false;
		}
	}

	function addLabel() {
		const l = fLabel.trim().replace(/,$/, '');
		if (l && !fLabels.includes(l)) fLabels = [...fLabels, l];
		fLabel = '';
	}

	function labelKey(e: KeyboardEvent) {
		if (e.key === 'Enter' || e.key === ',') {
			e.preventDefault();
			addLabel();
		} else if (e.key === 'Backspace' && !fLabel && fLabels.length) {
			fLabels = fLabels.slice(0, -1);
		}
	}

	async function saveWindow(e: SubmitEvent) {
		e.preventDefault();
		addLabel();
		const body = {
			name: fName.trim(),
			start: fStart.trim(),
			end: fEnd.trim(),
			weekdays: weekdays.filter((d) => fDays.includes(d)),
			weekOfMonth: fWeek,
			labels: fLabels
		};
		if (!body.name) {
			fError = m.asst2_window_name_required();
			return;
		}
		busy = true;
		try {
			const w = editing
				? await call(
						api.PUT('/assistant/windows/{windowId}', {
							params: { path: { windowId: editing } },
							body: { ...body, enabled: windows?.find((x) => x.id === editing)?.enabled ?? true }
						})
					)
				: await call(api.POST('/assistant/windows', { body: { ...body, enabled: true } }));
			windows = await call(api.GET('/assistant/windows'));
			edit(w);
			toasts.success(m.asst2_window_saved());
		} catch (err) {
			fError = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function setEnabled(w: MaintenanceWindow) {
		busy = true;
		try {
			await call(
				api.PUT('/assistant/windows/{windowId}', {
					params: { path: { windowId: w.id } },
					body: {
						name: w.name,
						start: w.start,
						end: w.end,
						weekdays: w.weekdays,
						weekOfMonth: w.weekOfMonth,
						labels: w.labels,
						enabled: !w.enabled
					}
				})
			);
			windows = await call(api.GET('/assistant/windows'));
		} catch (err) {
			toasts.error(m.ai_settings_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function removeWindow() {
		if (!editing) return;
		busy = true;
		try {
			await call(
				api.DELETE('/assistant/windows/{windowId}', { params: { path: { windowId: editing } } })
			);
			deleteOpen = false;
			windows = await call(api.GET('/assistant/windows'));
			editing = undefined;
			toasts.success(m.asst2_window_deleted());
		} catch (err) {
			toasts.error(m.ai_settings_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const envLabels = (e: Environment) => [...(e.labels ?? []), `name=${e.name}`, `kind=${e.kind}`];
	const matches = $derived(
		environments.filter((e) => fLabels.every((l) => envLabels(e).includes(l))).map((e) => e.name)
	);
	const editedName = $derived(windows?.find((w) => w.id === editing)?.name ?? '');
	const usage = $derived(assistantUsage.usage);
	const repoName = $derived(
		rules?.backupRepositoryName ?? repos?.find((r) => r.id === rules?.backupRepositoryId)?.name
	);
	const dayBtn = (on: boolean) =>
		on
			? 'border-brand-blue bg-[#eaf1fc] text-brand-blue'
			: 'border-line-strong bg-white text-ink-muted';
</script>

{#snippet toggle(on: boolean, label: string, onclick: () => void, small = false)}
	<button
		type="button"
		role="switch"
		aria-checked={on}
		aria-label={label}
		class="relative h-[22px] w-10 flex-none rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-60 {on
			? 'bg-brand-blue'
			: 'bg-line-strong'} {small ? 'align-middle' : ''}"
		disabled={!canManage || busy}
		{onclick}
	>
		<span
			class="absolute top-[3px] left-[3px] size-4 rounded-full bg-white transition-transform {on
				? 'translate-x-[18px]'
				: ''}"
		></span>
	</button>
{/snippet}

{#snippet labelChip(l: string)}
	<span
		class="rounded-md bg-[#eaf1fc] px-2 py-0.5 font-mono text-xs whitespace-nowrap text-brand-blue"
	>
		{l}
	</span>
{/snippet}

{#if !session.can('assistant:manage')}
	<Notice kind="info">{m.asst2_rules_no_permission()}</Notice>
{:else if failure}
	<Notice kind="error" title={m.ai_settings_load_failed()}>{failure}</Notice>
{:else if !rules || !windows}
	<Spinner label={m.common_loading()} />
{:else}
	<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1.6fr)_minmax(320px,1fr)]">
		<section class="card overflow-hidden" aria-labelledby="asst2-windows">
			<div class="flex items-start justify-between gap-4 px-5 pt-[18px] pb-3.5">
				<div>
					<h2 id="asst2-windows" class="flex items-center gap-1.5 font-display text-base font-bold">
						{m.asst2_windows_title()}
						<HelpButton id="assistant.settings.rules" label={m.asst2_windows_title()} />
					</h2>
					<p class="mt-1 text-[13px] text-ink-muted">{m.asst2_windows_text()}</p>
				</div>
				<button
					type="button"
					class="btn btn-sm h-[34px] flex-none border border-line-strong bg-white px-3 text-brand-blue hover:bg-page"
					disabled={busy}
					onclick={() => edit()}
				>
					<Plus class="size-3.5" aria-hidden="true" />{m.asst2_window_add()}
				</button>
			</div>
			<table class="wt w-full table-fixed border-collapse">
				<thead>
					<tr>
						<th scope="col" class="w-[20%]">{m.asst2_col_name()}</th>
						<th scope="col" class="w-[30%]">{m.asst2_col_time()}</th>
						<th scope="col" class="w-[30%]">{m.asst2_col_scope()}</th>
						<th scope="col" class="right w-[20%]">{m.asst2_col_active()}</th>
					</tr>
				</thead>
				<tbody>
					{#each windows as w (w.id)}
						<tr class={editing === w.id ? 'bg-[#f4f7fc]' : ''}>
							<td>
								<button
									type="button"
									class="text-left font-bold hover:text-brand-blue hover:underline"
									onclick={() => edit(w)}
								>
									{w.name}
								</button>
							</td>
							<td>
								<div class="flex flex-col gap-0.5">
									<span>{windowText(w)}</span>
									{#if w.nextStart}
										<span class="text-xs text-ink-muted">
											{w.active
												? m.asst2_active_now()
												: m.asst2_next({ when: nextText(w.nextStart, now, rules.timezone) })}
										</span>
									{/if}
								</div>
							</td>
							<td>
								{#if w.labels.length === 0}
									<span class="text-xs text-ink-muted">{m.asst2_scope_all_envs()}</span>
								{:else}
									<span class="inline-flex flex-wrap gap-1.5">
										{#each w.labels as l (l)}{@render labelChip(l)}{/each}
									</span>
								{/if}
							</td>
							<td class="text-right">
								{@render toggle(
									w.enabled,
									m.asst2_window_active({ name: w.name }),
									() => setEnabled(w),
									true
								)}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="4" class="text-ink-muted">{m.asst2_windows_none()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
			{#if editing !== undefined}
				<form
					class="flex flex-col gap-3.5 border-t border-line bg-[#fbfcfe] px-5 py-4"
					onsubmit={saveWindow}
					novalidate
				>
					<div class="flex items-center justify-between gap-3">
						<h3 class="text-sm font-semibold">
							{editing ? m.asst2_window_edit({ name: editedName }) : m.asst2_window_new()}
						</h3>
						<label class="flex items-center gap-1 text-xs text-ink-muted">
							<span>{m.asst2_timezone_label()}</span>
							<span class="relative inline-flex">
								<select
									class="field-sizing-content cursor-pointer appearance-none bg-transparent pr-4 text-xs text-ink-muted"
									value={rules.timezone}
									disabled={busy}
									onchange={(e) => putRules({ timezone: e.currentTarget.value })}
								>
									{#if !zones.includes(rules.timezone)}
										<option value={rules.timezone}>{rules.timezone}</option>
									{/if}
									{#each zones as z (z)}<option value={z}>{z}</option>{/each}
								</select>
								<ChevronDown
									class="pointer-events-none absolute top-1/2 right-0 size-3 -translate-y-1/2"
									aria-hidden="true"
								/>
							</span>
						</label>
					</div>
					<div class="grid grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_minmax(0,1fr)] gap-3">
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.asst2_col_name()}</span>
							<input class="input h-[38px] border-line-strong" maxlength="60" bind:value={fName} />
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.asst2_start()}</span>
							<input
								class="input h-[38px] border-line-strong"
								inputmode="numeric"
								placeholder="HH:MM"
								bind:value={fStart}
							/>
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.asst2_end()}</span>
							<input
								class="input h-[38px] border-line-strong"
								inputmode="numeric"
								placeholder="HH:MM"
								bind:value={fEnd}
							/>
						</label>
					</div>
					<div class="flex flex-wrap items-end justify-between gap-3">
						<div class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted" id="asst2-days">
								{m.asst2_days()}
							</span>
							<div class="flex gap-1.5" role="group" aria-labelledby="asst2-days">
								{#each weekdays as d (d)}
									<button
										type="button"
										class="h-[34px] w-11 rounded-lg border text-[13px] font-semibold {dayBtn(
											fDays.includes(d)
										)}"
										aria-pressed={fDays.includes(d)}
										onclick={() =>
											(fDays = fDays.includes(d) ? fDays.filter((x) => x !== d) : [...fDays, d])}
									>
										{weekdayShort(d)}
									</button>
								{/each}
							</div>
						</div>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.asst2_week_of_month()}</span>
							<select class="input h-[34px] border-line-strong py-0 text-[13px]" bind:value={fWeek}>
								<option value={0}>{m.asst2_week_every()}</option>
								{#each [1, 2, 3, 4] as k (k)}
									<option value={k}>{m.asst2_week_nth({ n: k })}</option>
								{/each}
								<option value={5}>{m.asst2_week_last()}</option>
							</select>
						</label>
					</div>
					<div class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted" id="asst2-labels">
							{m.asst2_labels()}
						</span>
						<div
							class="flex min-h-[38px] flex-wrap items-center gap-1.5 rounded-lg border border-line-strong bg-white px-2 py-1 focus-within:border-brand-blue"
						>
							{#each fLabels as l (l)}
								<span
									class="inline-flex items-center gap-1.5 rounded-md bg-[#eaf1fc] px-2 py-[3px] font-mono text-xs text-brand-blue"
								>
									{l}
									<button
										type="button"
										class="hover:text-danger-ink"
										aria-label={m.asst2_label_remove({ label: l })}
										onclick={() => (fLabels = fLabels.filter((x) => x !== l))}
									>
										<X class="size-2.5" strokeWidth={3} aria-hidden="true" />
									</button>
								</span>
							{/each}
							<input
								class="min-w-[140px] flex-1 bg-transparent text-[13px] outline-none placeholder:text-ink-faint"
								aria-labelledby="asst2-labels"
								placeholder={m.asst2_label_add()}
								bind:value={fLabel}
								onkeydown={labelKey}
								onblur={addLabel}
							/>
						</div>
						<span class="text-xs text-ink-muted">
							{fLabels.length === 0
								? m.asst2_applies_all()
								: matches.length
									? m.asst2_applies_to({ list: matches.join(', ') })
									: m.asst2_applies_none()}
						</span>
					</div>
					{#if fError}<p class="text-sm text-danger-ink" role="alert">{fError}</p>{/if}
					<div class="flex items-center justify-between gap-2">
						<span>
							{#if editing}
								<button
									type="button"
									class="btn btn-ghost btn-sm h-9 text-danger-ink"
									disabled={busy}
									onclick={() => (deleteOpen = true)}
								>
									<Trash2 class="size-3.5" aria-hidden="true" />{m.asst2_window_delete()}
								</button>
							{/if}
						</span>
						<span class="flex gap-2">
							<button
								type="button"
								class="btn btn-sm h-9 bg-transparent px-3.5 text-ink-muted hover:bg-page"
								onclick={() => (editing = undefined)}
							>
								{m.common_cancel()}
							</button>
							<button type="submit" class="btn btn-primary btn-sm h-9 px-4" disabled={busy}>
								{m.common_save()}
							</button>
						</span>
					</div>
				</form>
			{/if}
		</section>

		<div class="flex flex-col gap-4">
			<section class="card flex flex-col gap-3.5 p-5" aria-labelledby="asst2-limit">
				<h2 id="asst2-limit" class="font-display text-base font-bold">{m.asst2_limit_title()}</h2>
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.asst2_limit_label()}</span>
					<input
						class="input h-10 border-line-strong"
						type="number"
						min="1"
						max="100000"
						bind:value={limit}
						onchange={saveLimit}
						disabled={busy}
					/>
				</label>
				{#if usage}
					<div class="flex flex-col gap-1.5 text-[13px]">
						<div class="flex justify-between">
							<span class="text-ink-muted">{m.asst2_used_today()}</span>
							<b class="tabular-nums">{m.asst2_of({ used: usage.used, limit: usage.limit })}</b>
						</div>
						<ActionMeter barOnly used={usage.used} limit={usage.limit} />
						<span class="text-xs text-ink-muted">{m.asst2_limit_hint()}</span>
					</div>
				{/if}
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.asst2_on_limit()}</span>
					<span class="relative">
						<select
							class="input h-10 w-full cursor-pointer appearance-none border-line-strong pr-9"
							value={rules.onLimit}
							disabled={busy}
							onchange={(e) =>
								putRules({ onLimit: e.currentTarget.value as AssistantRules['onLimit'] })}
						>
							<option value="pause_notify">{m.asst2_on_limit_pause()}</option>
							<option value="fail_notify">{m.asst2_on_limit_fail()}</option>
						</select>
						<ChevronDown
							class="pointer-events-none absolute top-1/2 right-3.5 size-3 -translate-y-1/2 text-ink-muted"
							aria-hidden="true"
						/>
					</span>
				</label>
			</section>

			<section class="card flex flex-col gap-3.5 p-5" aria-labelledby="asst2-nets">
				<h2 id="asst2-nets" class="font-display text-base font-bold">{m.asst2_nets_title()}</h2>
				<div class="flex items-start gap-3">
					{@render toggle(rules.backupBeforeChange, m.asst2_backup_before(), toggleBackup)}
					<span class="flex flex-col gap-1 text-[13px]">
						<b class="font-semibold">{m.asst2_backup_before()}</b>
						<span class="leading-normal text-ink-muted">{m.asst2_backup_text()}</span>
						{#if rules.backupRepositoryId && !showBackup}
							<span class="text-ink-muted">
								{m.asst2_backup_target()}
								<b class="font-semibold text-ink">{repoName ?? rules.backupRepositoryId}</b>
								· {m.asst2_backup_keep()}
								<b class="font-semibold text-ink">
									{m.asst2_days_count({ count: rules.backupRetentionDays })}
								</b>
								{#if canManage}
									·
									<button
										type="button"
										class="font-semibold text-brand-blue hover:underline"
										onclick={() => (showBackup = true)}
									>
										{m.asst2_change()}
									</button>
								{/if}
							</span>
						{:else if !showBackup}
							<button
								type="button"
								class="self-start font-semibold text-brand-blue hover:underline"
								disabled={!canManage}
								onclick={() => (showBackup = true)}
							>
								{m.asst2_backup_choose()}
							</button>
						{/if}
						{#if showBackup}
							<form class="mt-1 flex flex-wrap items-end gap-2" onsubmit={saveBackup}>
								<label class="flex flex-col gap-1">
									<span class="text-xs font-semibold text-ink-muted">
										{m.asst2_backup_target()}
									</span>
									<select class="input h-9 border-line-strong text-[13px]" bind:value={repoId}>
										<option value="" disabled>{m.asst2_backup_choose()}</option>
										{#each repos ?? [] as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
									</select>
								</label>
								<label class="flex flex-col gap-1">
									<span class="text-xs font-semibold text-ink-muted">{m.asst2_backup_days()}</span>
									<input
										class="input h-9 w-20 border-line-strong text-[13px]"
										type="number"
										min="1"
										max="3650"
										bind:value={days}
									/>
								</label>
								<button type="submit" class="btn btn-primary btn-sm h-9" disabled={busy || !repoId}>
									{m.common_save()}
								</button>
								<button
									type="button"
									class="btn btn-ghost btn-sm h-9"
									onclick={() => (showBackup = false)}
								>
									{m.common_cancel()}
								</button>
								{#if repos && repos.length === 0}
									<span class="w-full text-xs text-ink-muted">{m.asst2_backup_no_repos()}</span>
								{/if}
							</form>
						{/if}
					</span>
				</div>
				<div class="flex items-start gap-3">
					{@render toggle(rules.rollbackOnFailure, m.asst2_rollback(), () =>
						putRules({ rollbackOnFailure: !rules?.rollbackOnFailure })
					)}
					<span class="flex flex-col gap-1 text-[13px]">
						<b class="font-semibold">{m.asst2_rollback()}</b>
						<span class="text-ink-muted">{m.asst2_rollback_text()}</span>
					</span>
				</div>
				<div class="flex items-start gap-3">
					{@render toggle(rules.onlyInWindows, m.asst2_only_windows(), () =>
						putRules({ onlyInWindows: !rules?.onlyInWindows })
					)}
					<span class="flex flex-col gap-1 text-[13px]">
						<b class="font-semibold">{m.asst2_only_windows()}</b>
						<span class="text-ink-muted">{m.asst2_only_windows_text()}</span>
					</span>
				</div>
				<div class="flex items-start gap-3">
					{@render toggle(rules.immediateSecondApproval, m.asst2_second(), () =>
						putRules({ immediateSecondApproval: !rules?.immediateSecondApproval })
					)}
					<span class="flex flex-col gap-1 text-[13px]">
						<b class="font-semibold">{m.asst2_second()}</b>
						<span class="text-ink-muted">{m.asst2_second_text()}</span>
					</span>
				</div>
				<div class="flex items-start gap-3">
					{@render toggle(rules.selfApproveChat, m.asst2_self_chat(), () =>
						putRules({ selfApproveChat: !rules?.selfApproveChat })
					)}
					<span class="flex flex-col gap-1 text-[13px]">
						<b class="font-semibold">{m.asst2_self_chat()}</b>
						<span class="text-ink-muted">{m.asst2_self_chat_text()}</span>
					</span>
				</div>
			</section>
		</div>
	</div>

	<ConfirmDialog
		bind:open={deleteOpen}
		title={m.asst2_window_delete()}
		confirmLabel={m.asst2_window_delete()}
		danger
		{busy}
		onconfirm={removeWindow}
	>
		{m.asst2_window_delete_text({ name: editedName })}
	</ConfirmDialog>
{/if}

<style>
	.wt th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: #f8fafc;
		border-bottom: 1px solid var(--color-line);
	}
	.wt td {
		font-size: 13px;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.wt th.right {
		text-align: right;
	}
	.wt tbody tr:last-child td {
		border-bottom: 0;
	}
</style>
