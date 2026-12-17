<script lang="ts">
	import { BookOpen, Info } from '@lucide/svelte';
	import AssistantIcon from '#lib/components/icons/AssistantIcon.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import LicensePlans from './LicensePlans.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import {
		editionName,
		featureLabel,
		featureRows,
		licenseInfo,
		plans,
		type LicenseFeature,
		type LicenseStatus
	} from '#lib/license.svelte.ts';
	import { formatDay, formatWhen } from '#lib/sysupdate.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { view = 'overview', onview }: { view?: string; onview: (v: string) => void } = $props();

	let st = $state<LicenseStatus | undefined>();
	let failure = $state('');
	let checking = $state(false);
	let activating = $state(false);
	let removing = $state(false);
	let confirmRemove = $state(false);
	let newKey = $state('');
	let keyInput: HTMLInputElement | undefined = $state();
	let fileInput: HTMLInputElement | undefined = $state();
	const uid = $props.id();

	function set(s: LicenseStatus) {
		st = s;
		void licenseInfo.refresh();
	}

	async function load() {
		try {
			set(await call(api.GET('/license')));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	async function check() {
		checking = true;
		try {
			const s = await call(api.POST('/license/check'));
			set(s);
			if (s.lastError && s.lastCheckAt !== s.lastCheckOk)
				toasts.error(m.lic_check_error({ error: s.lastError }));
			else toasts.success(m.lic_checked_ok());
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			checking = false;
		}
	}

	async function activate(e: SubmitEvent) {
		e.preventDefault();
		if (!newKey.trim()) return;
		activating = true;
		try {
			const s = await call(api.PUT('/license/key', { body: { key: newKey.trim() } }));
			set(s);
			newKey = '';
			toasts.success(m.lic_activated({ edition: editionName(s.licensedEdition) }));
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			activating = false;
		}
	}

	async function remove() {
		removing = true;
		try {
			const s = await call(api.DELETE('/license/key'));
			set(s);
			confirmRemove = false;
			if (s.warning) toasts.error(s.warning);
			else toasts.success(m.lic_removed());
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			removing = false;
		}
	}

	async function upload(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		input.value = '';
		if (!file) return;
		try {
			const content = await file.text();
			set(await call(api.POST('/license/file', { body: { content } })));
			toasts.success(m.lic_file_imported());
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	const feature = (key: string): LicenseFeature | undefined =>
		st?.features.find((f) => f.key === key);

	const locked = $derived(!!st && (st.state === 'expired' || st.state === 'invalid'));

	const stateChip = $derived.by(() => {
		switch (st?.state) {
			case 'valid':
				return { label: m.lic_state_valid(), cls: 'bg-chip-ok text-success-ink', dot: 'bg-dot-ok' };
			case 'grace':
				return {
					label: m.lic_state_grace(),
					cls: 'bg-chip-warn text-warning-ink',
					dot: 'bg-status-warning'
				};
			case 'expired':
				return {
					label: m.lic_state_expired(),
					cls: 'bg-chip-error text-danger-ink',
					dot: 'bg-status-danger'
				};
			case 'invalid':
				return {
					label: m.lic_state_invalid(),
					cls: 'bg-chip-error text-danger-ink',
					dot: 'bg-status-danger'
				};
			case 'unverified':
				return {
					label: m.lic_state_unverified(),
					cls: 'bg-chip-warn text-warning-ink',
					dot: 'bg-status-warning'
				};
			default:
				return {
					label: m.lic_state_none(),
					cls: 'bg-chip-neutral text-ink',
					dot: 'bg-dot-neutral'
				};
		}
	});

	/** "jährlich · 25 Mandanten", "monatlich · bis 20 Hosts", "kostenlos · bis 3 Hosts". */
	const subtitle = $derived.by(() => {
		if (!st) return '';
		const parts: string[] = [];
		const plan = st.plan ?? '';
		if (st.edition === 'community' && st.state === 'none') parts.push(m.lic_sub_free());
		else if (st.offline) parts.push(m.lic_sub_offline());
		else if (plan.includes('monthly')) parts.push(m.lic_sub_monthly());
		else if (plan.includes('yearly')) parts.push(m.lic_sub_yearly());
		else if (st.planType === 'lifetime' || plan.includes('lifetime'))
			parts.push(m.lic_sub_lifetime());
		const tenants = feature('max_tenants');
		const hosts = feature('max_hosts');
		const ed = st.licensedEdition;
		if ((ed === 'provider' || ed === 'operator') && tenants) {
			parts.push(
				tenants.licensed === -1
					? m.lic_sub_tenants_unlimited()
					: m.lic_sub_tenants({ count: tenants.licensed })
			);
		} else if (hosts) {
			parts.push(
				hosts.licensed === -1
					? m.lic_sub_hosts_unlimited()
					: m.lic_sub_hosts({ count: hosts.licensed })
			);
		}
		return parts.join(' · ');
	});

	function nextCheckText(at: string | undefined): string {
		if (!at) return '–';
		const ms = new Date(at).getTime() - Date.now();
		if (ms <= 0) return m.lic_due();
		if (ms < 3_600_000) return m.lic_in_minutes({ minutes: Math.max(1, Math.round(ms / 60_000)) });
		return m.lic_in_hours({ hours: Math.round(ms / 3_600_000) });
	}

	const lastCheckText = $derived.by(() => {
		if (!st) return '–';
		if (st.offline) return m.lic_offline_nocheck();
		if (!st.lastCheckAt) return m.lic_never();
		if (st.lastCheckOk && st.lastCheckOk === st.lastCheckAt)
			return m.lic_check_ok({ when: formatWhen(st.lastCheckAt) });
		return m.lic_check_failed({ when: formatWhen(st.lastCheckAt) });
	});

	const graceText = $derived.by(() => {
		if (!st) return '–';
		if (st.state === 'grace') return m.lic_grace_running({ date: formatDay(st.graceUntil) });
		if (st.state === 'expired') return m.lic_grace_over({ date: formatDay(st.graceUntil) });
		if (st.state === 'invalid') return m.lic_grace_invalid();
		return m.lic_grace_not_needed({ days: st.graceDays });
	});

	function usage(f: LicenseFeature | undefined): { used: number; limit: string; pct: number } {
		const used = f?.used ?? 0;
		const lim = f?.value ?? 0;
		if (lim === -1)
			return { used, limit: m.lic_unlimited(), pct: Math.min(100, Math.max(4, used)) };
		return {
			used,
			limit: String(lim),
			pct: lim > 0 ? Math.min(100, Math.round((used / lim) * 100)) : 100
		};
	}
	const hostUse = $derived(usage(feature('max_hosts')));
	const tenantUse = $derived(usage(feature('max_tenants')));
</script>

{#if view === 'plans' && st}
	<LicensePlans status={st} onback={() => onview('overview')} onchange={set} />
{:else}
	<div class="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_320px]">
		<div class="flex min-w-0 flex-col gap-4">
			<div
				class="flex items-start gap-2.5 rounded-[10px] border border-chip-info-line bg-chip-info px-3.5 py-3 text-[13px] leading-[1.55]"
			>
				<Info class="mt-0.5 size-4 shrink-0 text-[#075985]" strokeWidth={2} aria-hidden="true" />
				<span>
					<b>{m.lic_info_strong()}</b>
					{m.lic_info_text({ days: st?.graceDays ?? 14, hosts: plans.community.hosts })}
				</span>
			</div>

			{#if failure}
				<Notice kind="error">{failure}</Notice>
			{:else if !st}
				<div class="card flex justify-center p-8"><Spinner /></div>
			{:else}
				<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-ed">
					<div class="flex items-start justify-between gap-3">
						<div class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold tracking-[.06em] text-ink-muted uppercase">
								{m.lic_current()}
							</span>
							<span class="flex flex-wrap items-center gap-2.5">
								<span id="{uid}-ed" class="font-display text-[26px] font-bold">
									{editionName(st.edition)}
								</span>
								<EditionBadge edition={st.edition} />
								<span class="text-[13px] text-ink-muted">{subtitle}</span>
								{#if st.edition !== st.licensedEdition}
									<span class="text-[13px] text-ink-muted">
										· {m.lic_sub_licensed_as({ edition: editionName(st.licensedEdition) })}
									</span>
								{/if}
							</span>
						</div>
						<span
							class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] whitespace-nowrap uppercase {stateChip.cls}"
						>
							<span class="size-1.5 rounded-full {stateChip.dot}" aria-hidden="true"></span>
							{stateChip.label}
						</span>
					</div>

					<dl
						class="grid grid-cols-[170px_minmax(0,1fr)] gap-x-3.5 gap-y-2.5 rounded-[10px] border border-line-soft bg-brand-light p-3.5 text-[13px] xl:grid-cols-[170px_minmax(0,1fr)_170px_minmax(0,1fr)]"
					>
						<dt class="text-ink-muted">{m.lic_valid_until()}</dt>
						<dd>
							{#if st.validUntil}
								<b>{formatDay(st.validUntil)}</b>
								{#if st.state === 'valid' && st.planType === 'subscription'}· {m.lic_renews()}{/if}
							{:else if st.state === 'none'}
								–
							{:else}
								<b>{m.lic_no_end()}</b>
							{/if}
						</dd>
						<dt class="text-ink-muted">{m.lic_last_check()}</dt>
						<dd>{lastCheckText}</dd>
						<dt class="text-ink-muted">{m.lic_next_check()}</dt>
						<dd>{st.hasKey && !st.offline ? nextCheckText(st.nextCheckAt) : '–'}</dd>
						<dt class="text-ink-muted">{m.lic_grace()}</dt>
						<dd>{graceText}</dd>
					</dl>
					{#if st.lastError && st.lastCheckAt !== st.lastCheckOk}
						<p class="text-[13px] text-danger-ink">{m.lic_last_error({ error: st.lastError })}</p>
					{/if}

					<div class="flex flex-wrap gap-2">
						<button
							type="button"
							class="btn btn-secondary h-9 px-3.5 text-[13px]"
							onclick={() => onview('plans')}
						>
							{m.lic_compare()}
						</button>
						{#if st.hasKey && !st.offline}
							<button
								type="button"
								class="btn btn-neutral h-9 px-3.5 text-[13px]"
								disabled={checking}
								onclick={check}
							>
								{#if checking}<Spinner />{/if}{m.lic_check_now()}
							</button>
						{/if}
						<a
							href={st.customerUrl}
							target="_blank"
							rel="noopener noreferrer"
							class="ml-auto self-center text-[13px] font-semibold text-brand-blue"
						>
							{m.lic_invoices()}
						</a>
					</div>
				</section>

				<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-val">
					<h2 id="{uid}-val" class="font-display text-base font-bold">{m.lic_values_title()}</h2>
					<div class="grid gap-4 sm:grid-cols-2">
						{#each [{ label: m.lic_usage_tenants(), u: tenantUse, bar: 'lic-blue' }, { label: m.lic_usage_hosts(), u: hostUse, bar: 'lic-teal' }] as row (row.label)}
							<div class="flex flex-col gap-[5px]">
								<div class="flex justify-between text-[13px]">
									<span class="text-ink-muted">{row.label}</span>
									<b>
										{row.u.used}
										<span class="font-medium text-ink-muted">
											{m.lic_of({ limit: row.u.limit })}
										</span>
									</b>
								</div>
								<!-- A native progress bar: the fill needs no inline style (CSP). -->
								<progress
									class="lic-bar {row.bar}"
									max="100"
									value={row.u.pct}
									aria-label={row.label}
								></progress>
							</div>
						{/each}
					</div>
					<ul class="flex flex-col">
						{#each featureRows as key (key)}
							{@const f = feature(key)}
							{@const on = (f?.value ?? 0) !== 0}
							{@const lockedHere = !on && (f?.licensed ?? 0) !== 0}
							<li class="flex justify-between gap-2 border-t border-line-soft py-[7px] text-[13px]">
								<span class="flex items-center gap-2 {on ? '' : 'text-ink-muted'}">
									{#if on}
										<svg
											width="15"
											height="15"
											viewBox="0 0 24 24"
											fill="none"
											stroke="#0F766E"
											stroke-width="2.6"
											stroke-linecap="round"
											role="img"
											aria-label={m.lic_f_included()}
										>
											<path d="M5 12.5l4.5 4.5L19 7.5" />
										</svg>
									{:else}
										<span
											class="inline-block w-[15px] text-center text-dot-neutral"
											role="img"
											aria-label={lockedHere ? m.lic_f_locked() : m.lic_f_missing()}
										>
											–
										</span>
									{/if}
									{featureLabel(key)}
									{#if !on}
										<EditionBadge
											edition={key === 'custom_branding' ||
											key === 'priority_support' ||
											key === 'tenant_ips'
												? 'provider'
												: 'pro'}
										/>
									{/if}
								</span>
								<span class="text-ink-muted">{key}</span>
							</li>
						{/each}
					</ul>
					{#if locked}
						<p class="text-xs text-ink-muted">{m.lic_f_locked()}</p>
					{/if}
				</section>

				<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-key">
					<h2 id="{uid}-key" class="font-display text-base font-bold">{m.lic_key_title()}</h2>
					{#if st.keyMasked}
						<div class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-end gap-2">
							<label class="flex flex-col gap-1.5">
								<span class="text-xs font-semibold text-ink-muted">
									{st.offline ? m.lic_key_offline_active() : m.lic_key_active()}
								</span>
								<input
									value={st.keyMasked}
									readonly
									class="input h-10 border-line-strong bg-brand-light font-mono"
								/>
							</label>
							{#if !st.offline}
								<button
									type="button"
									class="btn btn-neutral h-10 px-3.5 text-[13px]"
									onclick={() => keyInput?.focus()}
								>
									{m.lic_key_replace()}
								</button>
							{/if}
							<button
								type="button"
								class="btn btn-neutral h-10 px-3.5 text-[13px] text-danger-ink"
								onclick={() => (confirmRemove = true)}
							>
								{m.lic_key_remove()}
							</button>
						</div>
					{/if}
					<form class="flex flex-col gap-1.5" onsubmit={activate}>
						<label for="{uid}-new" class="text-xs font-semibold text-ink-muted">
							{m.lic_key_new()}
						</label>
						<span class="flex gap-2">
							<input
								id="{uid}-new"
								bind:this={keyInput}
								bind:value={newKey}
								placeholder="CNTR-XXXX-XXXX-XXXX-XXXX"
								autocomplete="off"
								spellcheck="false"
								class="input h-10 min-w-0 flex-1 border-line-strong font-mono"
							/>
							<button
								type="submit"
								class="btn btn-primary h-10 px-4 text-[13px]"
								disabled={activating || !newKey.trim()}
							>
								{#if activating}<Spinner />{/if}{m.lic_key_activate()}
							</button>
						</span>
						<span class="text-xs text-ink-muted">
							{m.lic_key_hint()}
							<button
								type="button"
								class="font-semibold text-brand-blue"
								onclick={() => fileInput?.click()}
							>
								{m.lic_key_upload()}
							</button>
						</span>
						<input
							bind:this={fileInput}
							type="file"
							accept=".license,application/json"
							class="hidden"
							onchange={upload}
						/>
					</form>
					<div
						class="flex items-center justify-between gap-2.5 rounded-lg bg-page px-3 py-2.5 text-[13px]"
					>
						<span class="min-w-0 break-all">
							{m.lic_install_id()}
							<span class="font-mono text-xs">{st.installationId}</span>
						</span>
						<CopyButton
							text={st.installationId}
							class="btn btn-neutral h-[30px] px-3.5 text-[13px]"
						/>
					</div>
					{#if st.maxActivations && st.activeActivations !== undefined}
						<p class="text-xs text-ink-muted">
							{m.lic_activations({ active: st.activeActivations, max: st.maxActivations })}
						</p>
					{/if}
				</section>
			{/if}
		</div>

		<aside aria-label={m.lic_help_title()} class="flex flex-col gap-4">
			<section class="card flex flex-col gap-2.5 rounded-xl px-[18px] py-4">
				<b class="flex items-center gap-2 text-sm text-brand-blue">
					<BookOpen class="size-4" strokeWidth={1.9} aria-hidden="true" />{m.lic_help_title()}
				</b>
				<p class="text-[13px] leading-[1.65] text-[#1f2937]">{m.lic_help_text()}</p>
				<ul class="list-disc pl-[18px] text-[13px] leading-[1.65] text-[#1f2937]">
					<li>{m.lic_help_b1()}</li>
					<li>{m.lic_help_b2()}</li>
				</ul>
				<a
					href={handbookHref('lizenz/editionen')}
					class="text-[13px] font-semibold text-brand-blue"
				>
					{m.lic_help_handbook()}
				</a>
			</section>
			<section
				class="flex flex-col gap-2.5 rounded-xl border border-line-strong bg-[#f4f7fc] px-[18px] py-4"
			>
				<b class="flex items-center gap-2 text-sm">
					<AssistantIcon class="size-4 text-brand-blue" />{m.lic_ai_title()}
				</b>
				<div class="flex flex-col gap-1.5 text-[12.5px] leading-[1.5]">
					<p
						class="max-w-[85%] self-end rounded-[10px] rounded-br-[3px] bg-brand-blue px-2.5 py-[7px] text-white"
					>
						{m.lic_ai_q()}
					</p>
					<p
						class="max-w-[92%] rounded-[10px] rounded-bl-[3px] border border-line bg-white px-2.5 py-[7px]"
					>
						{m.lic_ai_a()}
					</p>
				</div>
				{#if session.canAny(['assistant:use'])}
					<a
						href={`/assistant?prompt=${encodeURIComponent(m.lic_ai_q())}`}
						class="btn btn-primary btn-sm self-start"
					>
						{m.lic_ai_ask()}
					</a>
				{/if}
			</section>
		</aside>
	</div>
{/if}

<ConfirmDialog
	bind:open={confirmRemove}
	title={m.lic_remove_title()}
	description={m.lic_remove_text()}
	confirmLabel={m.lic_remove_confirm()}
	danger
	busy={removing}
	onconfirm={remove}
/>

<style>
	.lic-bar {
		display: block;
		width: 100%;
		height: 6px;
		border: 0;
		border-radius: 3px;
		overflow: hidden;
		appearance: none;
		background: var(--color-line-soft);
		--bar: var(--color-brand-blue);
	}
	.lic-teal {
		--bar: var(--color-dot-ok);
	}
	.lic-bar::-webkit-progress-bar {
		background: var(--color-line-soft);
		border-radius: 3px;
	}
	.lic-bar::-webkit-progress-value {
		background: var(--bar);
		border-radius: 3px;
	}
	.lic-bar::-moz-progress-bar {
		background: var(--bar);
		border-radius: 3px;
	}
</style>
