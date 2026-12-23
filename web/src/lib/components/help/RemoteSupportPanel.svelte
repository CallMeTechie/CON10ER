<script lang="ts">
	import { Eye, Pencil, X } from '@lucide/svelte';
	import ConfirmDialog from '../ConfirmDialog.svelte';
	import CopyButton from '../CopyButton.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import LevelBadge from '../settings/LevelBadge.svelte';
	import { api, call, errorMessage, ApiFailure } from '#lib/api/client.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import {
		durationLabel,
		eventParts,
		historyDuration,
		modeLabel,
		REMOTE_DURATIONS,
		scopeLabel,
		type RemoteSupportGrant,
		type RemoteSupportState
	} from '#lib/remotesupport.ts';
	import { page } from '$app/state';
	import { session } from '#lib/session.svelte.ts';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// Hilfe & Support › Fernsupport (0.6.0): grant the vendor's support access, see the code,
	// what the support does right now (live, also in the audit log) and disconnect at once.
	let state_ = $state<RemoteSupportState | undefined>();
	let failure = $state('');
	/** The operator of CON10ER Cloud keeps remote support to themselves. */
	let denied = $state(false);
	let now = $state(Date.now());

	async function load() {
		if (denied) return;
		try {
			state_ = await call(api.GET('/remote-support'));
			failure = '';
			now = Date.now();
		} catch (err) {
			denied = !!meCloud() && err instanceof ApiFailure && err.status === 403;
			failure = denied ? '' : errorMessage(err);
		}
	}
	const refresh = usePolling(load, 4000);

	// A request of the vendor in a support request (0.6.0) opens this form prefilled; the
	// operator still decides and grants.
	const ask = page.url.searchParams;
	const askMinutes = Number(ask.get('minutes'));
	const ticket = ask.get('ticket') ?? '';
	let minutes = $state<number>(
		(REMOTE_DURATIONS as readonly number[]).includes(askMinutes) ? askMinutes : 60
	);
	let mode = $state<'read' | 'write'>(ask.get('mode') === 'write' ? 'write' : 'read');
	let picked = $state<string[] | undefined>(
		ask.get('tenants') ? ask.get('tenants')!.split(',').filter(Boolean) : undefined
	);
	let codeSent = $state('');
	async function sendCode(code: string) {
		busy = true;
		try {
			await call(
				api.POST('/support/requests/{number}/messages', {
					params: { path: { number: ticket } },
					body: {
						kind: 'vendor',
						text: m.sr06_code_text({ code, duration: durationLabel(minutes) })
					}
				})
			);
			codeSent = code;
			toasts.success(m.sr06_code_sent({ number: ticket }));
		} catch (err) {
			toasts.error(m.rs06_grant_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
	const tenants = $derived(state_?.tenants ?? []);
	// Preselect the active tenant (or the only one); tenants named by the vendor must exist here.
	$effect(() => {
		if (picked && tenants.length && picked.some((id) => !tenants.some((t) => t.id === id)))
			picked = picked.filter((id) => tenants.some((t) => t.id === id));
		if ((picked && picked.length) || tenants.length === 0) return;
		const active = session.me?.tenant?.activeId;
		picked = [tenants.find((t) => t.id === active)?.id ?? tenants[0]!.id];
	});
	let busy = $state(false);

	async function grant() {
		if (!picked?.length) return;
		busy = true;
		try {
			await call(
				api.POST('/remote-support/grants', { body: { minutes, mode, tenantIds: picked } })
			);
			await refresh();
		} catch (err) {
			toasts.error(m.rs06_grant_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	let confirmEnd = $state<RemoteSupportGrant | undefined>();
	let confirmOpen = $state(false);
	async function end(g: RemoteSupportGrant) {
		busy = true;
		try {
			await call(
				api.DELETE('/remote-support/grants/{grantId}', { params: { path: { grantId: g.id } } })
			);
			toasts.success(g.connectedSince ? m.rs06_disconnected() : m.rs06_withdrawn());
			confirmOpen = false;
		} catch (err) {
			const out = err instanceof ApiFailure && err.code === 'remote_end_failed';
			toasts.error(out ? m.rs06_end_unsaved_title() : m.rs06_end_failed(), errorMessage(err));
		} finally {
			// Also after an error: the support is out, only the end may not be stored yet.
			await refresh();
			busy = false;
		}
	}

	const connected = $derived(state_?.active.find((g) => g.connectedSince));
	const current = $derived(connected ?? state_?.active[0]);
	const me = $derived(session.user?.displayName || session.user?.username);

	const clock = (v: string) =>
		new Intl.DateTimeFormat(m.vb06_locale(), { timeStyle: 'short' }).format(new Date(v));
	const date = (v: string) =>
		new Intl.DateTimeFormat(m.vb06_locale(), { dateStyle: 'medium' }).format(new Date(v));
	function validUntil(g: RemoteSupportGrant): string {
		const end = new Date(g.expiresAt);
		const today = new Date(now).toDateString() === end.toDateString();
		const when = today
			? m.rs06_today({ time: clock(g.expiresAt) })
			: new Intl.DateTimeFormat(m.vb06_locale(), {
					dateStyle: 'medium',
					timeStyle: 'short'
				}).format(end);
		return `${when} (${durationLabel(g.minutes)})`;
	}
	const left = (g: RemoteSupportGrant) =>
		Math.max(0, Math.ceil((new Date(g.expiresAt).getTime() - now) / 60_000));
	function leftText(g: RemoteSupportGrant): string {
		const min = left(g);
		if (min < 120) return m.rs06_left_min({ n: min });
		if (min < 48 * 60) return m.rs06_left_hours({ n: Math.floor(min / 60) });
		return m.rs06_left_days({ n: Math.floor(min / 1440) });
	}
	const auditBase = $derived(
		isPlatformAdmin() ? '/settings/server/audit' : '/settings/tenant/audit'
	);
	function auditLink(g: RemoteSupportGrant): string {
		// Without audit:reveal the log cannot be searched for a person's name.
		return g.vendorName && session.can('audit:reveal')
			? `${auditBase}?actor=${encodeURIComponent(m.rs06_actor({ name: g.vendorName }))}`
			: `${auditBase}?action=support.remote`;
	}
	const steps = [
		meCloud() ? m.cloud_rs06_how_1 : m.rs06_how_1,
		meCloud() ? m.cloud_rs06_how_2 : m.rs06_how_2,
		m.rs06_how_3,
		meCloud() ? m.cloud_rs06_how_4 : m.rs06_how_4
	];
</script>

{#if failure}<Notice kind="error">{failure}</Notice>{/if}
{#if denied}
	<Notice kind="info">
		{m.cloud_rs06_denied()}
		<a href="/help/contact" class="font-semibold text-brand-blue underline">
			{m.cloud_rs06_denied_link()}
		</a>
	</Notice>
{:else if !state_}
	{#if !failure}<Spinner label={m.common_loading()} />{/if}
{:else}
	{#if !state_.available}
		<Notice kind="warning">
			{meCloud() ? m.cloud_rs06_unavailable() : m.rs06_unavailable({ host: state_.relayHost })}
		</Notice>
	{:else if !state_.enabled}
		<Notice kind="warning">
			{meCloud() ? m.cloud_rs06_disabled() : m.rs06_disabled()}
			{#if isPlatformAdmin()}<a
					class="font-semibold text-brand-blue hover:underline"
					href="/settings/server/support-access"
				>
					{m.ia06_s_support_access()}
				</a>{/if}
		</Notice>
	{/if}

	{#if connected}
		<section
			class="card overflow-hidden border-2 border-lv-vendor"
			aria-labelledby="rs-connected"
			aria-live="polite"
		>
			<div
				class="view-stripes flex flex-wrap items-center gap-3 bg-lv-vendor px-[18px] py-3.5 text-white"
			>
				<span
					class="size-2.5 shrink-0 rounded-full bg-white ring-4 ring-white/30"
					aria-hidden="true"
				></span>
				<div class="flex min-w-0 flex-1 flex-col">
					<b id="rs-connected" class="text-[15px]">
						{m.rs06_connected_title({ name: connected.vendorName ?? '' })}
					</b>
					<span class="text-[12.5px] opacity-90">
						{m.rs06_connected_meta({
							since: clock(connected.connectedSince ?? connected.createdAt),
							scope: scopeLabel(connected),
							left: leftText(connected)
						})}
					</span>
				</div>
				<button
					type="button"
					class="btn border-white bg-white text-lv-vendor hover:bg-white/90"
					disabled={busy}
					onclick={() => end(connected)}
				>
					<X class="size-4" strokeWidth={2.4} aria-hidden="true" />{m.rs06_disconnect_now()}
				</button>
			</div>
			<div class="flex flex-wrap items-center justify-between gap-2 px-[18px] py-3">
				<b class="text-[13px]">{m.rs06_log_title()}</b>
				<span class="text-xs text-ink-muted">{m.rs06_log_note()}</span>
			</div>
			<div class="overflow-x-auto">
				<table class="data-table">
					<caption class="sr-only">{m.rs06_log_title()}</caption>
					<tbody>
						{#each connected.events.slice(-40) as e, i (i)}
							<tr>
								<td class="w-20 font-mono text-xs text-ink-faint">{clock(e.at)}</td>
								<td class="text-[13px]">
									{#each eventParts(e) as part, j (j)}{#if part.code}<span
												class="rounded border border-line bg-brand-light px-1.5 py-0.5 font-mono text-xs"
											>
												{part.text}
											</span>{:else if part.bold}<b>{part.text}</b>{:else}{part.text}{/if}{/each}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		</section>
	{/if}

	<div class="grid items-start gap-4 @main-lg:grid-cols-2">
		<div class="flex flex-col gap-4">
			{#if state_.canGrant}
				<section class="card flex flex-col gap-4 p-5" aria-labelledby="rs-grant">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<h2 id="rs-grant" class="font-display text-base font-bold">{m.rs06_grant_title()}</h2>
						<LevelBadge level="vendor" text={m.ia06_remote()} />
					</div>
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-2 text-[13px] font-semibold">{m.rs06_how_long()}</legend>
						<div
							class="flex gap-0.5 rounded-[9px] border border-line bg-[#f1f3f7] p-[3px]"
							role="group"
						>
							{#each REMOTE_DURATIONS as d (d)}
								<button
									type="button"
									class="rounded-[7px] px-3.5 py-1.5 text-[13px] {minutes === d
										? 'bg-white font-semibold text-ink shadow-sm'
										: 'font-medium text-ink-muted'}"
									aria-pressed={minutes === d}
									onclick={() => (minutes = d)}
								>
									{durationLabel(d)}
								</button>
							{/each}
						</div>
					</fieldset>
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-2 text-[13px] font-semibold">{m.rs06_what()}</legend>
						{#each [{ v: 'read', icon: Eye, title: m.rs06_mode_read(), text: meCloud() ? m.cloud_rs06_mode_read_text() : m.rs06_mode_read_text() }, { v: 'write', icon: Pencil, title: m.rs06_mode_write(), text: state_.allowChanges ? m.rs06_mode_write_text() : meCloud() ? m.cloud_rs06_mode_write_off() : m.rs06_mode_write_off() }] as o (o.v)}
							{@const off = o.v === 'write' && !state_.allowChanges}
							<label
								class="flex items-start gap-3 rounded-[10px] border p-3.5 {mode === o.v
									? 'border-2 border-brand-blue'
									: 'border-line'} {off ? 'cursor-not-allowed opacity-55' : 'cursor-pointer'}"
							>
								<input
									type="radio"
									name="rs-mode"
									class="mt-1 accent-brand-blue"
									value={o.v}
									disabled={off}
									checked={mode === o.v}
									onchange={() => (mode = o.v as 'read' | 'write')}
								/>
								<span class="flex flex-col gap-1">
									<b class="inline-flex items-center gap-1.5 text-[13px]">
										<o.icon class="size-3.5" strokeWidth={2} aria-hidden="true" />{o.title}
									</b>
									<span class="text-[13px] text-ink-muted">{o.text}</span>
								</span>
							</label>
						{/each}
					</fieldset>
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-2 text-[13px] font-semibold">{m.rs06_which_tenants()}</legend>
						<span class="flex flex-wrap gap-x-4 gap-y-2 text-[13px]">
							{#each tenants as t (t.id)}
								<label class="inline-flex cursor-pointer items-center gap-2">
									<input
										type="checkbox"
										class="size-4 accent-brand-blue"
										checked={picked?.includes(t.id)}
										onchange={(ev) => {
											const on = (ev.currentTarget as HTMLInputElement).checked;
											picked = on
												? [...(picked ?? []), t.id]
												: (picked ?? []).filter((x) => x !== t.id);
										}}
									/>{t.name}
								</label>
							{/each}
						</span>
						<span class="text-[13px] text-ink-muted">
							{meCloud() ? m.cloud_rs06_never_server() : m.rs06_never_server()}
						</span>
					</fieldset>
					<div>
						<button
							type="button"
							class="btn border-lv-vendor bg-lv-vendor text-white hover:bg-lv-vendor/90"
							disabled={busy || !picked?.length}
							onclick={grant}
						>
							{m.rs06_grant()}
						</button>
					</div>
				</section>
			{/if}
			<section class="card flex flex-col gap-2.5 p-5" aria-labelledby="rs-how">
				<h2 id="rs-how" class="font-display text-base font-bold">{m.rs06_how_title()}</h2>
				<ol class="flex flex-col gap-2 text-[13px] leading-relaxed">
					{#each steps as step, i (i)}
						<li class="flex items-start gap-2.5">
							<span
								class="grid size-[22px] shrink-0 place-items-center rounded-full bg-lv-vendor-bg text-xs font-bold text-lv-vendor"
								aria-hidden="true"
							>
								{i + 1}
							</span>
							<span>
								{#if i === 0}
									{meCloud() ? m.cloud_rs06_how_1_a() : m.rs06_how_1_a()}
									<b>{m.rs06_how_1_self()}</b>
									{m.rs06_how_1_b({ host: state_.relayHost })}
								{:else}
									{step()}
								{/if}
							</span>
						</li>
					{/each}
				</ol>
			</section>
		</div>

		<div class="flex flex-col gap-4">
			{#if current}
				<section class="card flex flex-col gap-3 p-5" aria-labelledby="rs-code">
					<h2 id="rs-code" class="font-display text-base font-bold">{m.rs06_code_title()}</h2>
					<p class="text-[13px] text-ink-muted">{m.rs06_code_text()}</p>
					<div
						class="flex flex-wrap items-center gap-3 rounded-[10px] border border-dashed border-[#c9d4e8] bg-brand-light px-4 py-3.5"
					>
						{#if current.code}
							<span class="font-mono text-[28px] font-medium tracking-[.08em]">{current.code}</span>
							<span class="ml-auto"><CopyButton text={current.code} label={m.rs06_copy()} /></span>
							{#if ticket && codeSent !== current.code}
								<button
									type="button"
									class="btn btn-sm border border-lv-vendor bg-lv-vendor text-white"
									disabled={busy}
									onclick={() => current?.code && sendCode(current.code)}
								>
									{m.sr06_code_send({ number: ticket })}
								</button>
							{/if}
						{:else if current.endUnsaved}
							<span class="text-[13px] text-danger-strong">{m.rs06_end_unsaved_box()}</span>
						{:else if current.status === 'error'}
							<span class="text-[13px] text-danger-strong">
								{meCloud()
									? m.cloud_rs06_relay_error({ host: state_.relayHost })
									: m.rs06_relay_error({ host: state_.relayHost })}
								{#if current.relayError}<span class="block text-xs text-ink-muted">
										{current.relayError}
									</span>{/if}
							</span>
						{:else}
							<Spinner label={m.rs06_connecting({ host: state_.relayHost })} />
						{/if}
					</div>
					<dl class="grid grid-cols-[120px_1fr] gap-x-2.5 gap-y-1.5 text-[13px]">
						<dt class="text-ink-muted">{m.rs06_valid_until()}</dt>
						<dd>{validUntil(current)}</dd>
						<dt class="text-ink-muted">{m.rs06_scope()}</dt>
						<dd>{scopeLabel(current)}</dd>
						<dt class="text-ink-muted">{m.rs06_granted_by()}</dt>
						<dd>
							{m.rs06_granted_at({ name: current.createdByName, time: clock(current.createdAt) })}
						</dd>
						{#if !current.connectedSince && current.code}
							<dt class="text-ink-muted">{m.rs06_status()}</dt>
							<dd>{current.vendorName ? m.rs06_status_idle() : m.rs06_status_waiting()}</dd>
						{/if}
					</dl>
					<div>
						<button
							type="button"
							class="btn btn-secondary btn-sm border-[#f3b4b4] text-danger-strong"
							disabled={busy}
							onclick={() => {
								confirmEnd = current;
								confirmOpen = true;
							}}
						>
							{m.rs06_withdraw()}
						</button>
					</div>
				</section>
			{/if}
			<section class="card overflow-hidden" aria-labelledby="rs-history">
				<h2 id="rs-history" class="px-5 pt-5 pb-3 font-display text-base font-bold">
					{m.rs06_history_title()}
				</h2>
				{#if state_.history.length === 0}
					<p class="border-t border-line-soft px-5 py-4 text-sm text-ink-muted">
						{m.rs06_history_none()}
					</p>
				{:else}
					<div class="overflow-x-auto">
						<table class="data-table">
							<caption class="sr-only">{m.rs06_history_title()}</caption>
							<thead>
								<tr>
									<th scope="col">{m.rs06_col_when()}</th>
									<th scope="col">{m.rs06_col_who()}</th>
									<th scope="col">{m.rs06_col_scope()}</th>
									<th scope="col">{m.rs06_col_duration()}</th>
									<th scope="col"><span class="sr-only">{m.rs06_col_log()}</span></th>
								</tr>
							</thead>
							<tbody>
								{#each state_.history as g (g.id)}
									<tr>
										<td class="text-[13px] whitespace-nowrap">{date(g.createdAt)}</td>
										<td class="text-[13px]">
											{g.vendorName ? m.rs06_vendor_label({ name: g.vendorName }) : '–'}
										</td>
										<td class="text-[13px]">{modeLabel(g.mode)}</td>
										<td class="text-[13px]">{historyDuration(g, me)}</td>
										<td class="text-right">
											<a
												class="text-[13px] font-semibold text-brand-blue hover:underline"
												href={auditLink(g)}
											>
												{m.rs06_col_log()}
											</a>
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				{/if}
			</section>
		</div>
	</div>
{/if}

<ConfirmDialog
	bind:open={confirmOpen}
	title={m.rs06_withdraw_title()}
	description={confirmEnd?.connectedSince
		? m.rs06_withdraw_text_connected()
		: meCloud()
			? m.cloud_rs06_withdraw_text()
			: m.rs06_withdraw_text()}
	confirmLabel={m.rs06_withdraw()}
	danger
	{busy}
	onconfirm={() => confirmEnd && end(confirmEnd)}
/>
