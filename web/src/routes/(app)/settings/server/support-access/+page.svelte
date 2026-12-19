<script lang="ts">
	import { Building2, Headset, Network, UserRound } from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import LevelBadge from '#lib/components/settings/LevelBadge.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { LEVELS } from '#lib/settings-nav.ts';
	import { tenantInitials } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import {
		minutesLeft,
		viewLevel,
		viewRoleLabel,
		type SupportAccessRules,
		type ViewSession
	} from '#lib/viewas.svelte.ts';

	// Server › Support-Zugänge (0.6.0): the views operators work in right now and the rules for
	// "Ansicht übernehmen", and whether the vendor's remote support may be granted (Fernsupport).
	useBreadcrumbs(() => [{ label: m.ia06_s_support_access() }]);

	let views = $state<ViewSession[] | undefined>();
	let rules = $state<SupportAccessRules | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let now = $state(Date.now());

	async function loadViews() {
		try {
			views = await call(api.GET('/view-sessions'));
			now = Date.now();
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	usePolling(loadViews, 30_000);
	$effect(() => {
		call(api.GET('/support-access'))
			.then((r) => (rules = r))
			.catch((err) => (failure = errorMessage(err)));
	});

	async function end(v: ViewSession) {
		try {
			await call(api.DELETE('/view-sessions/{viewId}', { params: { path: { viewId: v.id } } }));
			toasts.success(m.vb06_sa_ended({ name: v.targetName }));
			await loadViews();
		} catch (err) {
			toasts.error(m.vb06_sa_end_failed(), errorMessage(err));
		}
	}

	async function save() {
		if (!rules) return;
		busy = true;
		try {
			rules = await call(api.PUT('/support-access', { body: rules }));
			toasts.success(m.vb06_sa_saved());
		} catch (err) {
			toasts.error(m.vb06_sa_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const time = (v: string) =>
		new Intl.DateTimeFormat(m.vb06_locale(), { timeStyle: 'short' }).format(new Date(v));
	const kindIcon = { user: UserRound, tenant: Building2, provider: Network, vendor: Headset };

	// Fernsupport switches save at once (only these two values change).
	let remoteBusy = $state(false);
	async function saveRemote(patch: Partial<SupportAccessRules>) {
		if (!rules) return;
		remoteBusy = true;
		try {
			rules = await call(api.PUT('/support-access', { body: { ...rules, ...patch } }));
			toasts.success(m.vb06_sa_saved());
		} catch (err) {
			toasts.error(m.vb06_sa_save_failed(), errorMessage(err));
		} finally {
			remoteBusy = false;
		}
	}
	function seenAs(v: ViewSession): string {
		return v.kind === 'user' ? `${viewRoleLabel(v)} ${v.targetName}` : viewRoleLabel(v);
	}
	const durations = [15, 30, 60, 240];
	const dur = (d: number) => (d < 60 ? m.vb06_minutes({ n: d }) : m.vb06_hours({ n: d / 60 }));
	const required = [
		{ key: 'reasonRequired', title: m.vb06_sa_reason, text: m.vb06_sa_reason_text },
		{ key: 'allowChanges', title: m.vb06_sa_changes, text: m.vb06_sa_changes_text }
	] as const;
	const notify = [
		{ key: 'notifyUser', title: m.vb06_sa_notify_user, text: m.vb06_sa_notify_user_text },
		{ key: 'notifyAdmins', title: m.vb06_sa_notify_admins, text: m.vb06_sa_notify_admins_text }
	] as const;
</script>

<svelte:head><title>{m.ia06_s_support_access()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_support_access()} subtitle={m.vb06_sa_subtitle()} />
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	<section class="card overflow-hidden" aria-labelledby="sa-views">
		<div class="flex flex-wrap items-center justify-between gap-2 px-5 py-4">
			<h2 id="sa-views" class="font-display text-base font-bold">{m.vb06_sa_active()}</h2>
			<span class="text-xs text-ink-muted">{m.vb06_sa_active_note()}</span>
		</div>
		{#if !views}
			<div class="px-5 pb-5"><Spinner label={m.common_loading()} /></div>
		{:else if views.length === 0}
			<p class="border-t border-line-soft px-5 py-4 text-sm text-ink-muted">{m.vb06_sa_none()}</p>
		{:else}
			<div class="overflow-x-auto">
				<table class="data-table min-w-[760px]">
					<caption class="sr-only">{m.vb06_sa_active()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.vb06_sa_col_who()}</th>
							<th scope="col">{m.vb06_sa_col_as()}</th>
							<th scope="col">{m.ten_label()}</th>
							<th scope="col">{m.vb06_dlg_mode()}</th>
							<th scope="col">{m.vb06_sa_col_time()}</th>
							<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
						</tr>
					</thead>
					<tbody>
						{#each views as v (v.id)}
							{@const level = viewLevel(v)}
							{@const Icon = kindIcon[v.kind as keyof typeof kindIcon]}
							<tr>
								<td>
									<span class="flex items-center gap-2.5">
										<span
											class="grid size-7 shrink-0 place-items-center rounded-full text-[11px] font-semibold text-white {v.kind ===
											'vendor'
												? 'bg-lv-vendor'
												: 'bg-lv-server'}"
											aria-hidden="true"
										>
											{tenantInitials(v.operatorName)}
										</span>
										<span class="text-sm">{v.operatorName}</span>
									</span>
								</td>
								<td>
									<span
										class="inline-flex items-center gap-1.5 rounded-full border py-1 pr-3 pl-1 text-[13px] font-semibold {LEVELS[
											level
										].bg} {LEVELS[level].line} {LEVELS[level].text}"
									>
										<span
											class="grid size-5 place-items-center rounded-full text-white {LEVELS[level]
												.fill}"
										>
											<Icon class="size-3" aria-hidden="true" />
										</span>
										{seenAs(v)}
									</span>
								</td>
								<td class="text-sm">{v.activeTenantName ?? v.tenantName}</td>
								<td>
									<span
										class="rounded px-2 py-0.5 text-[11px] font-bold tracking-wide uppercase {v.mode ===
										'read'
											? 'bg-chip-ok text-success-ink'
											: 'bg-chip-info text-brand-blue'}"
									>
										{v.mode === 'read' ? m.vb06_mode_read() : m.vb06_mode_write()}
									</span>
								</td>
								<td class="text-[13px] text-ink-muted">
									{m.vb06_sa_since({ time: time(v.startedAt), minutes: minutesLeft(v, now) })}
								</td>
								<td class="text-right">
									<button
										type="button"
										class="btn btn-secondary h-8 border-[#f3b4b4] text-danger-strong"
										onclick={() => end(v)}
									>
										{m.vb06_sa_end()}
									</button>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>

	<section class="card flex flex-col gap-4 px-5 py-5" aria-labelledby="sa-rules">
		<h2 id="sa-rules" class="font-display text-base font-bold">{m.vb06_sa_rules_title()}</h2>
		{#if !rules}
			<Spinner label={m.common_loading()} />
		{:else}
			<div class="grid gap-5 @main-lg:grid-cols-2">
				<fieldset class="flex flex-col gap-2">
					<legend class="mb-2 text-sm font-semibold">{m.vb06_sa_who_may()}</legend>
					{#each [false, true] as providers (providers)}
						<label
							class="flex cursor-pointer items-start gap-3 rounded-[10px] border p-3.5 {rules.providersMay ===
							providers
								? 'border-2 border-brand-blue'
								: 'border-line'}"
						>
							<input
								type="radio"
								name="sa-who"
								class="mt-1 size-4 accent-brand-blue"
								checked={rules.providersMay === providers}
								onchange={() => rules && (rules.providersMay = providers)}
							/>
							<span class="flex flex-col gap-0.5">
								<b class="text-sm">
									{providers ? m.vb06_sa_who_providers() : m.vb06_sa_who_operators()}
								</b>
								<span class="text-[13px] text-ink-muted">
									{providers ? m.vb06_sa_who_providers_text() : m.vb06_sa_who_operators_text()}
								</span>
							</span>
						</label>
					{/each}
				</fieldset>
				<div class="flex flex-col gap-4">
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-2 text-sm font-semibold">{m.vb06_sa_max()}</legend>
						<div class="flex gap-0.5 rounded-[9px] border border-line bg-[#f1f3f7] p-[3px]">
							{#each durations as d (d)}
								<button
									type="button"
									class="flex-1 rounded-[7px] px-3 py-1.5 text-[13px] {rules.maxMinutes === d
										? 'bg-white font-semibold text-ink shadow-sm'
										: 'font-medium text-ink-muted'}"
									aria-pressed={rules.maxMinutes === d}
									onclick={() => rules && (rules.maxMinutes = d)}
								>
									{dur(d)}
								</button>
							{/each}
						</div>
					</fieldset>
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-2 text-sm font-semibold">{m.vb06_sa_required()}</legend>
						{#each required as box (box.key)}
							<label
								class="flex cursor-pointer items-start gap-3 rounded-[10px] border p-3.5 {rules[
									box.key
								]
									? 'border-2 border-brand-blue'
									: 'border-line'}"
							>
								<input
									type="checkbox"
									class="mt-1 size-4 accent-brand-blue"
									bind:checked={rules[box.key]}
								/>
								<span class="flex flex-col gap-0.5">
									<b class="text-sm">{box.title()}</b>
									<span class="text-[13px] text-ink-muted">{box.text()}</span>
								</span>
							</label>
						{/each}
					</fieldset>
				</div>
			</div>
			<fieldset class="flex flex-col gap-2">
				<legend class="mb-2 text-sm font-semibold">{m.vb06_sa_notify()}</legend>
				<div class="grid gap-3 md:grid-cols-3">
					{#each notify as box (box.key)}
						<label
							class="flex cursor-pointer items-start gap-3 rounded-[10px] border p-3.5 {rules[
								box.key
							]
								? 'border-2 border-brand-blue'
								: 'border-line'}"
						>
							<input
								type="checkbox"
								class="mt-1 size-4 accent-brand-blue"
								bind:checked={rules[box.key]}
							/>
							<span class="flex flex-col gap-0.5">
								<b class="text-sm">{box.title()}</b>
								<span class="text-[13px] text-ink-muted">{box.text()}</span>
							</span>
						</label>
					{/each}
					<div class="flex items-start gap-3 rounded-[10px] border border-line p-3.5">
						<input
							type="checkbox"
							class="mt-1 size-4"
							disabled
							aria-label={m.vb06_sa_tenant_off()}
						/>
						<span class="flex flex-col gap-0.5">
							<b class="text-sm">{m.vb06_sa_tenant_off()}</b>
							<span class="text-[13px] text-ink-muted">{m.vb06_sa_tenant_off_text()}</span>
						</span>
					</div>
				</div>
			</fieldset>
			<div>
				<button type="button" class="btn btn-primary" disabled={busy} onclick={save}>
					{m.common_save()}
				</button>
			</div>
		{/if}
	</section>

	<section class="card flex flex-col gap-3 px-5 py-5" aria-labelledby="sa-remote">
		<div class="flex flex-wrap items-center justify-between gap-3">
			<h2 id="sa-remote" class="font-display text-base font-bold">{m.ia06_sa_remote_title()}</h2>
			<LevelBadge level="vendor" text={m.ia06_remote()} />
		</div>
		<p class="text-[13px] text-ink-muted">
			{m.rs06_sa_text()}
			<a href="/help/remote" class="text-brand-blue hover:underline">{m.rs06_sa_link()}</a>.
		</p>
		{#if rules}
			<div class="flex flex-wrap items-center gap-2.5 text-sm">
				<Toggle
					checked={rules.vendorEnabled}
					label={m.vb06_sa_remote_switch()}
					disabled={remoteBusy}
					onchange={(on: boolean) => saveRemote({ vendorEnabled: on })}
				/>
				<span>
					<b>{m.vb06_sa_remote_switch()}</b> –
					{rules.vendorTenantAdmins ? m.rs06_sa_who_admins() : m.vb06_sa_remote_switch_text()}
				</span>
			</div>
			{#if rules.vendorEnabled}
				<label class="flex cursor-pointer items-start gap-2.5 text-[13px]">
					<input
						type="checkbox"
						class="mt-0.5 size-4 accent-brand-blue"
						checked={rules.vendorTenantAdmins}
						disabled={remoteBusy}
						onchange={(ev) =>
							saveRemote({ vendorTenantAdmins: (ev.currentTarget as HTMLInputElement).checked })}
					/>
					<span>
						<b>{m.rs06_sa_admins()}</b>
						<span class="block text-ink-muted">{m.rs06_sa_admins_text()}</span>
					</span>
				</label>
			{/if}
		{/if}
	</section>
</div>
