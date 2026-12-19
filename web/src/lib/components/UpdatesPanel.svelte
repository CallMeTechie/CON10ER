<script lang="ts">
	import { ShieldCheck, ShieldAlert } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import Toggle from './Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { runtimeLabel } from '#lib/hostlabels.ts';
	import {
		formatDay,
		formatWhen,
		shortIdentity,
		updateHint,
		type UpdateAgent,
		type UpdateHistoryEntry,
		type UpdateStatus
	} from '#lib/sysupdate.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let st = $state<UpdateStatus | undefined>();
	let failure = $state('');
	let checking = $state(false);
	let applying = $state(false);
	let backup = $state(true);
	let savingSettings = $state(false);
	let agentBusy = $state<string[]>([]);
	const uid = $props.id();

	function set(s: UpdateStatus) {
		st = s;
		updateHint.status = s;
		if (!s.backupConfigured) backup = false;
	}

	async function load() {
		try {
			set(await call(api.GET('/system/updates')));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	// Follow running updates; the server may restart in between.
	const busyRuns = $derived(
		!!st?.run ||
			!!st?.agents.some((a) => a.state === 'running' || (a.state === 'queued' && a.online))
	);
	$effect(() => {
		if (!busyRuns) return;
		const startVersion = st?.currentVersion;
		const t = setInterval(async () => {
			try {
				const s = await call(api.GET('/system/updates'));
				if (startVersion && s.currentVersion !== startVersion) {
					// New server version: reload the interface it ships.
					location.reload();
					return;
				}
				set(s);
			} catch {
				// restarting
			}
		}, 3000);
		return () => clearInterval(t);
	});

	async function check() {
		checking = true;
		try {
			set(await call(api.POST('/system/updates/check')));
			if (st?.lastCheckError) toasts.error(m.upd_check_error({ error: st.lastCheckError }));
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			checking = false;
		}
	}

	async function saveSettings(patch: Partial<UpdateStatus['settings']>) {
		if (!st) return;
		savingSettings = true;
		try {
			set(await call(api.PUT('/system/updates/settings', { body: { ...st.settings, ...patch } })));
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			savingSettings = false;
		}
	}

	async function apply() {
		if (!st?.latest) return;
		applying = true;
		try {
			await call(
				api.POST('/system/updates/apply', { body: { version: st.latest.version, backup } })
			);
			toasts.success(m.upd_started());
			await load();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			applying = false;
		}
	}

	function later() {
		if (!st?.latest) return;
		updateHint.dismiss(st.latest.version);
		toasts.success(m.upd_later_done());
	}

	async function updateAgents(ids: string[] | 'all') {
		const key = ids === 'all' ? ['*'] : ids;
		agentBusy = [...agentBusy, ...key];
		try {
			const runs = await call(
				api.POST('/system/updates/agents', {
					body: ids === 'all' ? { all: true } : { environmentIds: ids }
				})
			);
			toasts.success(
				runs.length === 1
					? m.fx050_agents_started_one()
					: m.upd_agents_started({ count: runs.length })
			);
			await load();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			agentBusy = agentBusy.filter((k) => !key.includes(k));
		}
	}

	const showUpdate = $derived(!!st?.updateAvailable && !!st.latest);
	const sig = $derived(st?.verification);
	const pending = $derived(
		st?.agents.filter(
			(a) => a.state === 'update' || a.state === 'failed' || a.state === 'offline'
		) ?? []
	);
	const lastFailedServer = $derived(
		st?.history.find((h) => h.kind === 'server' && h.status !== 'succeeded')
	);

	type Chip = { label: string; chip: string; dot: string };
	function stateChip(a: UpdateAgent): Chip {
		const run = a.run;
		if (a.state === 'running' && run)
			return {
				label: m.upd_state_running({ step: run.step, steps: run.steps }),
				chip: 'bg-[#f1f3f7] text-[#344054]',
				dot: 'bg-brand-blue'
			};
		if (a.state === 'offline' || (a.state === 'queued' && !a.online))
			return {
				label: m.upd_state_offline(),
				chip: 'bg-chip-error text-danger-ink',
				dot: 'bg-status-danger'
			};
		if (a.state === 'queued')
			return {
				label: m.upd_state_queued(),
				chip: 'bg-[#f1f3f7] text-[#344054]',
				dot: 'bg-brand-blue'
			};
		if (a.state === 'update')
			return {
				label: m.upd_state_update(),
				chip: 'bg-chip-warn text-[#92400e]',
				dot: 'bg-status-warning'
			};
		if (a.state === 'failed')
			return {
				label: m.upd_state_failed(),
				chip: 'bg-chip-error text-danger-ink',
				dot: 'bg-status-danger'
			};
		if (a.state === 'current')
			return {
				label: m.upd_state_current(),
				chip: 'bg-chip-ok text-success-ink',
				dot: 'bg-dot-ok'
			};
		return {
			label: m.upd_state_unknown(),
			chip: 'bg-chip-neutral text-ink-muted',
			dot: 'bg-dot-neutral'
		};
	}

	const runtimeChip: Record<string, string> = {
		docker: 'bg-select text-brand-blue',
		swarm: 'bg-chip-info text-[#075985]',
		podman: 'bg-[#f3eefc] text-[#5b21b6]',
		unknown: 'bg-chip-neutral text-ink-muted'
	};

	function historyText(h: UpdateHistoryEntry): string {
		return h.kind === 'agent'
			? m.upd_history_agents({ from: h.fromVersion || '?', to: h.toVersion })
			: `${h.fromVersion || '?'} → ${h.toVersion}`;
	}
	function historyMeta(h: UpdateHistoryEntry): string {
		const who =
			h.kind === 'agent'
				? h.hosts === 1
					? m.upd_history_one_host()
					: m.upd_history_hosts({ count: h.hosts })
				: h.actor || '–';
		return `${formatDay(h.at)} · ${who}`;
	}

	const types = [
		{ id: 'container', label: m.upd_type_container },
		{ id: 'binary', label: m.upd_type_binary },
		{ id: 'systemd', label: m.upd_type_systemd }
	] as const;
	const checkTime = $derived(`${String(st?.checkHour ?? 4).padStart(2, '0')}:00`);
</script>

{#if !st}
	{#if failure}
		<Notice kind="error">{failure}</Notice>
	{:else}
		<div class="p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
{:else}
	<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1.7fr)_minmax(300px,1fr)]">
		<div class="flex min-w-0 flex-col gap-4">
			<section
				class="flex flex-col gap-4 rounded-xl border border-line bg-card p-[22px]"
				aria-labelledby="{uid}-server"
			>
				<div class="flex flex-col gap-2.5">
					<div class="flex flex-col gap-1.5">
						<h2 id="{uid}-server" class="font-display text-base font-bold">
							{m.upd_server_title()}
						</h2>
						<div class="flex flex-wrap items-baseline gap-3">
							<span class="font-display text-[26px] font-bold">{st.currentVersion}</span>
							{#if showUpdate && st.latest}
								<span class="text-lg text-ink-muted" aria-hidden="true">→</span>
								<span class="font-display text-[26px] font-bold text-brand-blue">
									{st.latest.version}
								</span>
								<span class="text-[13px] text-ink-muted">
									{m.upd_published({
										date: formatDay(st.latest.publishedAt),
										channel:
											st.settings.channel === 'stable'
												? m.upd_channel_stable()
												: m.upd_channel_prerelease()
									})}
								</span>
							{:else}
								<span class="text-[13px] text-ink-muted">
									{st.latest ? m.upd_current_only() : m.upd_no_release()}
								</span>
							{/if}
						</div>
					</div>
					{#if showUpdate && sig}
						<div class="flex flex-wrap items-center gap-3">
							{#if sig.verified && sig.skipped}
								<span
									class="inline-flex items-center gap-1.5 rounded-full bg-chip-warn px-2.5 py-[5px] text-xs font-bold text-[#92400e]"
								>
									<ShieldAlert class="size-3.5" aria-hidden="true" />
									{m.upd_sig_skipped()}
								</span>
							{:else if sig.verified}
								<span
									class="inline-flex items-center gap-1.5 rounded-full bg-chip-ok px-2.5 py-[5px] text-xs font-bold text-success-ink"
								>
									<ShieldCheck class="size-3.5" aria-hidden="true" />
									{m.upd_sig_ok()}
								</span>
							{:else}
								<span
									class="inline-flex items-center gap-1.5 rounded-full bg-chip-error px-2.5 py-[5px] text-xs font-bold text-danger-ink"
									title={sig.message}
								>
									<ShieldAlert class="size-3.5" aria-hidden="true" />
									{m.upd_sig_bad()}
								</span>
							{/if}
							<span class="text-xs text-ink-muted" title={sig.identity}>
								{m.upd_identity()} <span class="font-mono">{shortIdentity(sig.identity)}</span>
							</span>
						</div>
						{#if !sig.verified}
							<p class="text-[13px] text-danger-ink">{sig.message}</p>
						{/if}
					{:else if showUpdate}
						<span
							class="inline-flex items-center gap-1.5 self-start rounded-full bg-chip-warn px-2.5 py-[5px] text-xs font-bold text-[#92400e]"
						>
							<ShieldAlert class="size-3.5" aria-hidden="true" />
							{m.upd_sig_unchecked()}
						</span>
					{/if}
				</div>

				{#if st.run}
					<Notice kind="info">
						{m.upd_running({ step: st.run.step, steps: st.run.steps, message: st.run.message })}
					</Notice>
				{:else if lastFailedServer && lastFailedServer.toVersion === st.latest?.version}
					<Notice kind="error">{m.upd_failed({ message: lastFailedServer.message ?? '' })}</Notice>
				{/if}

				{#if showUpdate && st.latest}
					<div class="grid gap-4 md:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)]">
						<div
							class="flex flex-col gap-2 rounded-[10px] border border-line-soft bg-brand-light p-3.5"
						>
							<b class="text-[13px]">{m.upd_new_in({ version: st.latest.version })}</b>
							{#if st.latest.notes.length}
								<ul class="list-disc pl-[18px] text-[13px] leading-[1.7]">
									{#each st.latest.notes as n, i (i)}<li>{n}</li>{/each}
								</ul>
							{:else}
								<p class="text-[13px] text-ink-muted">{m.upd_notes_none()}</p>
							{/if}
							<a
								href={st.latest.url}
								target="_blank"
								rel="noopener noreferrer"
								class="text-[13px] font-semibold text-brand-blue hover:underline"
							>
								{m.upd_notes_full()}
							</a>
						</div>
						<div class="flex flex-col gap-3">
							<div class="flex flex-col gap-1.5">
								<span class="text-xs font-semibold text-ink-muted">{m.upd_install_type()}</span>
								<div class="flex gap-1.5">
									{#each types as tp (tp.id)}
										<span
											class="rounded-lg text-[13px] {st.installType === tp.id
												? 'border-2 border-brand-blue bg-select px-2.5 py-1.5 font-semibold text-brand-blue'
												: 'border border-line px-[11px] py-[7px] text-ink-faint'}"
											aria-current={st.installType === tp.id ? 'true' : undefined}
										>
											{tp.label()}
										</span>
									{/each}
								</div>
								<span class="text-xs leading-normal break-words text-ink-muted">
									{#if st.installType === 'container'}
										{m.upd_container_before()}
										<span class="font-mono break-all">{st.installDetail}</span>
										{m.upd_container_after()}
									{:else}
										{m.upd_binary_before()}
										<span class="font-mono break-all">{st.installDetail}</span>
										{st.installType === 'systemd' ? m.upd_systemd_after() : m.upd_binary_after()}
									{/if}
								</span>
							</div>
							<label class="flex items-start gap-2.5 text-[13px] leading-normal">
								<input
									type="checkbox"
									class="mt-[3px] accent-brand-blue"
									bind:checked={backup}
									disabled={!st.backupConfigured}
								/>
								<span>
									{m.upd_backup_before()}
									<a href="/backups" class="font-semibold text-brand-blue hover:underline">
										{m.upd_backup_link()}
									</a>
									{m.upd_backup_after()}
									{#if !st.backupConfigured}
										<span class="block text-xs text-ink-muted">{m.upd_backup_missing()}</span>
									{/if}
								</span>
							</label>
							{#if !st.canUpdate && st.cannotUpdateReason && !st.run}
								<p class="text-xs text-warning-ink">
									{m.upd_cannot({ reason: st.cannotUpdateReason })}
								</p>
							{/if}
							<div class="flex gap-2">
								<button
									type="button"
									class="btn btn-primary text-[13px]"
									onclick={apply}
									disabled={!st.canUpdate || applying || !!st.run}
								>
									{#if applying}<Spinner />{/if}
									{m.upd_apply()}
								</button>
								<button type="button" class="upd-btn h-10" onclick={later}>{m.upd_later()}</button>
							</div>
						</div>
					</div>
				{/if}
			</section>

			<section
				class="overflow-hidden rounded-xl border border-line bg-card"
				aria-labelledby="{uid}-agents"
			>
				<div class="flex items-center justify-between gap-4 border-b border-line px-[18px] py-4">
					<div>
						<h2 id="{uid}-agents" class="font-display text-base font-bold">
							{m.upd_agents_title()}
						</h2>
						<p class="mt-1 text-[13px] text-ink-muted">
							{m.upd_agents_text({ server: st.currentVersion, agent: st.agentTarget })}
						</p>
					</div>
					{#if pending.length > 0}
						<button
							type="button"
							class="btn btn-primary h-9 shrink-0 text-[13px]"
							onclick={() => updateAgents('all')}
							disabled={agentBusy.includes('*')}
						>
							{m.upd_update_all({ count: pending.length })}
						</button>
					{/if}
				</div>
				<div class="overflow-x-auto">
					<table class="t w-full min-w-[640px]">
						<thead>
							<tr>
								<th scope="col" class="w-[22%]">{m.upd_col_host()}</th>
								<th scope="col" class="w-[14%]">{m.upd_col_runtime()}</th>
								<th scope="col" class="w-[14%]">{m.upd_col_version()}</th>
								<th scope="col" class="w-[14%]">{m.upd_col_target()}</th>
								<th scope="col" class="w-[18%]">{m.upd_col_status()}</th>
								<th scope="col" class="w-[18%] text-right">
									<span class="sr-only">{m.upd_col_actions()}</span>
								</th>
							</tr>
						</thead>
						<tbody>
							{#each st.agents as a (a.environmentId)}
								{@const chip = stateChip(a)}
								<tr>
									<th scope="row">
										<span class="font-display text-sm font-bold">{a.name}</span>
									</th>
									<td>
										{#if a.runtime !== 'unknown'}
											<span
												class="rounded-md px-2 py-0.5 text-xs whitespace-nowrap {runtimeChip[
													a.runtime
												]}"
											>
												{runtimeLabel(a.runtime)}
											</span>
										{:else}
											<span class="text-xs text-ink-muted">–</span>
										{/if}
									</td>
									<td>
										<span class="font-mono text-[13px] whitespace-nowrap">{a.version || '–'}</span>
									</td>
									<td>
										{#if a.state === 'current'}
											<span class="text-xs text-ink-muted">{m.upd_target_current()}</span>
										{:else}
											<span class="font-mono text-[13px] whitespace-nowrap text-success-ink">
												→ {a.target}
											</span>
										{/if}
									</td>
									<td>
										<span
											class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[0.04em] whitespace-nowrap uppercase {chip.chip}"
											title={a.run?.message}
										>
											<span class="size-1.5 rounded-full {chip.dot}" aria-hidden="true"></span>
											{chip.label}
										</span>
									</td>
									<td class="text-right">
										{#if a.state === 'running'}
											<span class="text-xs text-ink-muted">{a.run?.message}</span>
										{:else if a.state === 'queued'}
											<span class="text-xs text-ink-muted">{m.upd_when_online()}</span>
										{:else if a.state === 'update' || a.state === 'failed' || a.state === 'offline'}
											<button
												type="button"
												class="h-[30px] rounded-md border border-line-strong bg-card px-2.5 text-xs font-semibold whitespace-nowrap text-brand-blue hover:bg-select disabled:opacity-50"
												onclick={() => updateAgents([a.environmentId])}
												disabled={agentBusy.includes(a.environmentId)}
												title={a.state === 'failed' ? a.run?.message : undefined}
											>
												{m.upd_update_one()}
											</button>
										{:else}
											<span class="text-xs text-ink-muted">–</span>
										{/if}
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="6" class="py-8 text-center text-ink-muted">{m.upd_no_agents()}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</section>
		</div>

		<div class="flex flex-col gap-4">
			<section
				class="flex flex-col gap-4 rounded-xl border border-line bg-card p-5"
				aria-labelledby="{uid}-check"
			>
				<h2 id="{uid}-check" class="font-display text-base font-bold">{m.upd_check_title()}</h2>
				{#if !st.checkEnabled}
					<p class="text-[13px] text-ink-muted">{m.upd_check_disabled()}</p>
				{/if}
				<div class="flex flex-col gap-2">
					<span class="text-xs font-semibold text-ink-muted" id="{uid}-channel">
						{m.upd_channel()}
					</span>
					<div
						role="radiogroup"
						aria-labelledby="{uid}-channel"
						class="grid grid-cols-2 gap-0.5 rounded-[9px] bg-[#f1f3f7] p-[3px]"
					>
						{#each [{ id: 'stable', label: m.upd_channel_stable() }, { id: 'prerelease', label: m.upd_channel_prerelease() }] as ch (ch.id)}
							<button
								type="button"
								role="radio"
								aria-checked={st.settings.channel === ch.id}
								disabled={savingSettings}
								class="h-8 rounded-[7px] text-[13px] {st.settings.channel === ch.id
									? 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
									: 'font-medium text-ink-muted'}"
								onclick={() => saveSettings({ channel: ch.id as 'stable' | 'prerelease' })}
							>
								{ch.label}
							</button>
						{/each}
					</div>
				</div>
				<div class="flex items-start gap-3 text-[13px]">
					<Toggle
						checked={st.settings.autoCheck}
						label={m.upd_auto()}
						disabled={savingSettings || !st.checkEnabled}
						onchange={(v) => saveSettings({ autoCheck: v })}
					/>
					<span class="flex flex-col gap-0.5">
						<b>{m.upd_auto()}</b>
						<span class="text-ink-muted">{m.upd_auto_hint({ time: checkTime })}</span>
					</span>
				</div>
				<div class="flex items-start gap-3 text-[13px]">
					<Toggle
						checked={st.settings.notify}
						label={m.upd_notify()}
						disabled={savingSettings}
						onchange={(v) => saveSettings({ notify: v })}
					/>
					<span class="flex flex-col gap-0.5">
						<b>{m.upd_notify()}</b>
						<span class="text-ink-muted">{m.upd_notify_hint()}</span>
					</span>
				</div>
				<div class="border-t border-line-soft pt-3 text-xs text-ink-muted">
					{st.lastCheckAt
						? m.upd_last_checked({ when: formatWhen(st.lastCheckAt) })
						: m.upd_never_checked()}
					·
					<button
						type="button"
						class="font-semibold text-brand-blue hover:underline disabled:opacity-50"
						onclick={check}
						disabled={checking || !st.checkEnabled}
					>
						{m.upd_check_now()}
					</button>
					{#if st.lastCheckError}
						<span class="mt-1 block text-danger-ink">
							{m.upd_check_error({ error: st.lastCheckError })}
						</span>
					{/if}
				</div>
			</section>
			<section
				class="flex flex-col gap-2.5 rounded-xl border border-line bg-card p-5"
				aria-labelledby="{uid}-hist"
			>
				<h2 id="{uid}-hist" class="font-display text-base font-bold">{m.upd_history()}</h2>
				{#each st.history as h, i (i)}
					<div class="flex justify-between gap-2 text-[13px]">
						<span title={h.message}>
							{historyText(h)}
							{#if h.status === 'failed'}
								<span class="text-danger-ink">· {m.upd_history_failed()}</span>
							{:else if h.status === 'rolled_back'}
								<span class="text-warning-ink">· {m.upd_history_rolled_back()}</span>
							{/if}
						</span>
						<span class="whitespace-nowrap text-ink-muted">{historyMeta(h)}</span>
					</div>
				{:else}
					<p class="text-[13px] text-ink-muted">{m.upd_history_empty()}</p>
				{/each}
			</section>
		</div>
	</div>
{/if}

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
	.t thead th:last-child {
		text-align: right;
	}
	.t tbody th {
		text-align: left;
		font-weight: 400;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.t td {
		font-size: 13px;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.t tbody tr:last-child td,
	.t tbody tr:last-child th {
		border-bottom: 0;
	}
	.upd-btn {
		display: inline-flex;
		align-items: center;
		padding: 0 14px;
		border-radius: 8px;
		border: 1px solid var(--color-line);
		background: #fff;
		color: var(--color-ink);
		font-size: 13px;
		font-weight: 500;
		white-space: nowrap;
	}
	.upd-btn:hover {
		background: var(--color-line-soft);
	}
</style>
