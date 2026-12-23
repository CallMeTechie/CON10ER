<script lang="ts">
	import ViewAsButton from '#lib/components/viewas/ViewAsButton.svelte';
	import { page } from '$app/state';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import { session } from '#lib/session.svelte.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { tenantVerb } from '#lib/auditoutcome.ts';
	import { attemptStatus, tenantVerbInf, tenantVerbText } from '#lib/auditphrases.ts';
	import Notice from '#lib/components/Notice.svelte';
	import RuntimeBadge from '#lib/components/RuntimeBadge.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import AddressCheck from '#lib/components/tenants/AddressCheck.svelte';
	import AssignHostDialog from '#lib/components/tenants/AssignHostDialog.svelte';
	import InviteUserDialog from '#lib/components/tenants/InviteUserDialog.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import QuotaBar from '#lib/components/tenants/QuotaBar.svelte';
	import QuotaDialog from '#lib/components/tenants/QuotaDialog.svelte';
	import TenantBadge from '#lib/components/tenants/TenantBadge.svelte';
	import TenantStatus from '#lib/components/tenants/TenantStatus.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { formatRelative, m, roleLabel } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { switchTenant, type TenantDetail } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// One tenant from the platform view (TenantDetail): quotas, hosts, own IPs, zones,
	// people and the latest audit events of the tenant.
	const id = $derived(page.params.tenantId ?? '');
	let t = $state<TenantDetail | undefined>();
	let failure = $state('');
	let quotaOpen = $state(false);
	let assignOpen = $state(false);
	let inviteOpen = $state(false);
	let suspendOpen = $state(false);
	let busy = $state(false);

	useBreadcrumbs(() => [
		{ label: m.ten_nav(), href: '/settings/server/tenants' },
		{ label: t?.name ?? '…' }
	]);

	async function load() {
		if (!id) return;
		try {
			t = await call(api.GET('/tenants/{tenantId}', { params: { path: { tenantId: id } } }));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	usePolling(load, 30_000);

	const date = (v: string | undefined) =>
		v ? new Intl.DateTimeFormat('de-DE', { dateStyle: 'medium' }).format(new Date(v)) : '–';
	const time = (v: string) => {
		const d = new Date(v);
		const today = new Date().toDateString() === d.toDateString();
		return today
			? new Intl.DateTimeFormat('de-DE', { timeStyle: 'short' }).format(d)
			: formatRelative(v);
	};
	const hostsFull = $derived(!!t && t.quota.hosts > 0 && t.usage.hosts >= t.quota.hosts);
	const v4 = $derived(t?.addresses.filter((a) => a.family === 'ipv4') ?? []);
	const v6 = $derived(t?.addresses.filter((a) => a.family === 'ipv6') ?? []);

	async function setStatus() {
		if (!t) return;
		busy = true;
		const next = t.status === 'suspended' ? 'active' : 'suspended';
		try {
			await call(
				api.PATCH('/tenants/{tenantId}', {
					params: { path: { tenantId: t.id } },
					body: { status: next }
				})
			);
			toasts.success(
				next === 'suspended'
					? m.ten_suspended_done({ name: t.name })
					: m.ten_active_done({ name: t.name })
			);
			suspendOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.ten_status_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	// Remove a user of the tenant (platform administrators, from any view).
	let removeUser = $state<{ id: string; name: string } | undefined>();
	let removeOpen = $state(false);
	async function doRemoveUser() {
		if (!removeUser) return;
		busy = true;
		try {
			await call(api.DELETE('/users/{userId}', { params: { path: { userId: removeUser.id } } }));
			toasts.success(m.rel040_user_removed({ name: removeUser.name }));
			removeOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.rel040_user_remove_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	// Provider (0.6.0): the operator makes a tenant a provider with sub-tenants (Provider edition).
	async function setProvider(on: boolean) {
		if (!t) return;
		busy = true;
		try {
			await call(
				api.PATCH('/tenants/{tenantId}', {
					params: { path: { tenantId: t.id } },
					body: { provider: on }
				})
			);
			toasts.success(
				on ? m.vb06_provider_on({ name: t.name }) : m.vb06_provider_off({ name: t.name })
			);
			await load();
		} catch (err) {
			toasts.error(m.vb06_provider_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function viewAs(to = '/') {
		if (!t) return;
		try {
			await switchTenant(t.id, to);
		} catch (err) {
			toasts.error(m.ten_switch_failed(), errorMessage(err));
		}
	}

	const MARK = '\u0000';
	/** Audit line: done work ("hat … angelegt") or a refused/failed attempt ("wollte … anlegen"). */
	function auditLine(a: TenantDetail['audit'][number]) {
		const v = tenantVerb(a.action);
		const name = a.resourceName || (a.personal?.resource === 'deleted' ? m.audit_deleted() : '–');
		const st = attemptStatus(a.outcome, a.reason);
		if (st) {
			const [before = '', after = ''] = m
				.rel040_ten_try({ name: MARK, verb: tenantVerbInf(v, a.action) })
				.split(MARK);
			return { before, name, after, status: st };
		}
		if (m.rel040_audit_verb_first() === 'yes' && v === 'did')
			return { before: '', name, after: ' ' + tenantVerbText(v, a.action), status: undefined };
		if (m.rel040_audit_verb_first() === 'yes')
			return { before: tenantVerbText(v, a.action) + ' ', name, after: '', status: undefined };
		return {
			before: m.ten_audit_has() + ' ',
			name,
			after: ' ' + tenantVerbText(v, a.action),
			status: undefined
		};
	}
	const asEnv = (h: TenantDetail['hosts'][number]) =>
		({ runtime: h.runtime, connection: undefined, kind: 'agent' }) as unknown as Pick<
			Environment,
			'runtime' | 'connection' | 'kind'
		>;
</script>

<svelte:head><title>{t?.name ?? m.ten_nav()} · {m.ten_nav()} · CON10ER</title></svelte:head>

{#if failure && !t}
	<Notice kind="error" title={m.ten_load_failed()}>{failure}</Notice>
{:else if !t}
	<Spinner label={m.common_loading()} />
{:else}
	<div class="flex flex-col gap-5">
		<div class="flex flex-wrap items-center justify-between gap-4">
			<div class="flex items-center gap-3.5">
				<TenantBadge id={t.id} name={t.name} size="xl" />
				<div>
					<div class="flex flex-wrap items-center gap-3">
						<h1 class="font-display text-[28px] leading-tight font-bold">{t.name}</h1>
						<TenantStatus tenant={t} />
					</div>
					<p class="mt-1 text-sm text-ink-muted">
						{m.ten_since({ date: date(t.createdAt) })} · {m.ten_slug()}
						<span class="font-mono text-xs">t_{t.slug}</span>
					</p>
				</div>
			</div>
			<div class="flex flex-wrap gap-2">
				<button type="button" class="btn btn-neutral" onclick={() => viewAs()}>
					{m.ten_view_as()}
				</button>
				{#if !t.isDefault && session.can('support:viewas')}
					<ViewAsButton tenantId={t.id} tenantName={t.name} />
				{/if}
				{#if !t.isDefault && !t.parentId}
					<button
						type="button"
						class="btn btn-secondary text-lv-provider"
						disabled={busy}
						onclick={() => setProvider(!t?.provider)}
					>
						{t.provider ? m.vb06_provider_end() : m.vb06_provider_make()}
					</button>
				{/if}
				<button
					type="button"
					class="btn btn-secondary text-brand-blue"
					onclick={() => (quotaOpen = true)}
				>
					{m.ten_quota_change()}
				</button>
				{#if !t.isDefault}
					<button
						type="button"
						class="btn btn-secondary {t.status === 'suspended'
							? ''
							: 'border-[#f3b4b4] text-danger-strong'}"
						onclick={() => (t?.status === 'suspended' ? setStatus() : (suspendOpen = true))}
						disabled={busy}
					>
						{t.status === 'suspended' ? m.ten_unsuspend() : m.ten_suspend()}
					</button>
				{/if}
			</div>
		</div>

		<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
			<div class="flex min-w-0 flex-col gap-4">
				<section class="card flex flex-col gap-3 px-5 py-[18px]">
					<h2 class="font-display text-base font-bold">{m.ten_quotas()}</h2>
					<div class="grid gap-4 md:grid-cols-3">
						<QuotaBar label={m.ten_hosts()} used={t.usage.hosts} quota={t.quota.hosts} />
						<QuotaBar label={m.ten_stacks()} used={t.usage.stacks} quota={t.quota.stacks} />
						<QuotaBar
							label={m.ten_storage()}
							used={t.usage.storageBytes}
							quota={t.quota.storageBytes}
							bytes
						/>
					</div>
					{#if hostsFull}<span class="text-xs text-warning-ink">{m.ten_hosts_full()}</span>{/if}
				</section>

				<section class="card overflow-hidden">
					<div
						class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-3.5"
					>
						<div>
							<h2 class="font-display text-base font-bold">{m.ten_assigned_hosts()}</h2>
							<p class="mt-0.5 text-[13px] text-ink-muted">{m.ten_assigned_hosts_text()}</p>
						</div>
						<button
							type="button"
							class="btn btn-secondary text-brand-blue"
							onclick={() => (assignOpen = true)}
						>
							{m.ten_assign_host()}
						</button>
					</div>
					{#if t.hosts.length === 0}
						<p class="px-[18px] py-4 text-sm text-ink-muted">{m.ten_no_hosts()}</p>
					{:else}
						<div class="overflow-x-auto">
							<table class="data-table">
								<caption class="sr-only">{m.ten_assigned_hosts()}</caption>
								<thead>
									<tr>
										<th scope="col">{m.ten_col_host()}</th>
										<th scope="col">{m.ten_col_runtime()}</th>
										<th scope="col">{m.ten_col_location()}</th>
										<th scope="col">{m.ten_col_assigned()}</th>
										<th scope="col">{m.ten_col_status()}</th>
									</tr>
								</thead>
								<tbody>
									{#each t.hosts as h (h.id)}
										<tr>
											<th
												scope="row"
												class="border-b border-line-soft text-sm font-normal tracking-normal normal-case"
											>
												<b class="font-display">{h.name}</b>
											</th>
											<td><RuntimeBadge env={asEnv(h)} /></td>
											<td class="text-ink-muted">{h.location || '–'}</td>
											<td class="text-xs text-ink-muted">{date(h.assignedAt)}</td>
											<td>
												<span
													class="inline-flex items-center gap-1.5 text-xs font-semibold {h.status ===
													'online'
														? 'text-success-ink'
														: 'text-ink-muted'}"
												>
													<span
														class="size-[7px] rounded-full {h.status === 'online'
															? 'bg-dot-ok'
															: 'bg-dot-neutral'}"
														aria-hidden="true"
													></span>{h.status === 'online'
														? m.ten_online()
														: h.status === 'offline'
															? m.ten_offline()
															: m.ten_unknown()}
												</span>
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</section>

				<section class="card flex flex-col gap-3 px-5 py-[18px]">
					<h2 class="font-display text-base font-bold">{m.ten_public_ips()}</h2>
					{#if t.addresses.length === 0}
						<p class="text-[13px] text-ink-muted">{m.ten_no_ips()}</p>
					{:else}
						<div
							class="grid grid-cols-[48px_minmax(0,230px)_1fr] items-center gap-x-4 gap-y-2.5 text-[13px]"
						>
							{#each [...v4, ...v6] as a (a.id)}
								<b>{a.family === 'ipv4' ? 'IPv4' : 'IPv6'}</b>
								<span class="font-mono text-[13px]">{a.ip}</span>
								<span class="flex items-center gap-3"><AddressCheck status={a.checkStatus} /></span>
							{/each}
						</div>
					{/if}
					<span class="text-xs text-ink-muted">
						{m.ten_ips_note()}
						<a href="/settings/server/network" class="font-semibold text-brand-blue">
							{m.ten_ips_manage()}
						</a>
					</span>
				</section>

				<section class="card flex flex-col gap-1 px-5 py-[18px]">
					<h2 class="mb-2 font-display text-base font-bold">{m.ten_zones()}</h2>
					{#if t.zones.length === 0}
						<p class="text-[13px] text-ink-muted">{m.ten_no_zones()}</p>
					{/if}
					{#each t.zones as z, i (z.id)}
						<div
							class="flex flex-wrap justify-between gap-2 py-2.5 text-[13px] {i > 0
								? 'border-t border-line-soft'
								: ''}"
						>
							<span>
								<span class="font-mono">{z.name}</span> ·
								{z.mode === 'provider'
									? m.ten_zone_provider({ provider: (z.provider ?? '').toUpperCase() || '–' })
									: m.ten_zone_own()}
							</span>
							<span class="text-ink-muted">{m.ten_zone_hostnames({ count: z.hostnames })}</span>
						</div>
					{/each}
				</section>

				<section class="card overflow-hidden">
					<div
						class="flex items-center justify-between gap-3 border-b border-line px-[18px] py-3.5"
					>
						<h2 class="font-display text-base font-bold">{m.ten_users()}</h2>
						<button
							type="button"
							class="btn btn-secondary text-brand-blue"
							onclick={() => (inviteOpen = true)}
						>
							{m.ten_invite()}
						</button>
					</div>
					{#if t.users.length === 0}
						<p class="px-[18px] py-4 text-sm text-ink-muted">{m.ten_no_users()}</p>
					{:else}
						<div class="overflow-x-auto">
							<table class="data-table">
								<caption class="sr-only">{m.ten_users()}</caption>
								<thead>
									<tr>
										<th scope="col">{m.ten_col_name()}</th>
										<th scope="col">{m.ten_col_role()}</th>
										<th scope="col">{m.ten_col_last()}</th>
										<th scope="col"><span class="sr-only">{m.rel040_user_actions()}</span></th>
									</tr>
								</thead>
								<tbody>
									{#each t.users as u (u.id)}
										<tr>
											<th
												scope="row"
												class="border-b border-line-soft text-sm font-normal tracking-normal normal-case"
											>
												<span class="flex flex-col">
													<b class="text-[13px]">{u.displayName || u.username}</b>
													<span class="text-xs text-ink-muted">
														{u.kind === 'service' ? m.ten_service_account() : u.username}
													</span>
												</span>
											</th>
											<td class="text-[13px]">
												{u.admin ? m.ten_tenant_admin() : roleLabel(u.role)}
											</td>
											<td class="text-xs text-ink-muted">
												{u.lastLoginAt
													? time(u.lastLoginAt) +
														(u.authSource === 'external' ? ' · ' + m.ten_sso() : '')
													: m.ten_never()}
											</td>
											<td class="text-right">
												{#if u.kind !== 'service' && u.id !== session.user?.id}
													<button
														type="button"
														class="text-[13px] font-semibold text-danger-strong hover:underline"
														onclick={() => {
															removeUser = { id: u.id, name: u.displayName || u.username };
															removeOpen = true;
														}}
													>
														{m.rel040_user_remove()}
													</button>
												{/if}
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</section>

				<section class="card flex flex-col gap-2 px-5 py-[18px]">
					<div class="flex items-center justify-between gap-3">
						<h2 class="font-display text-base font-bold">{m.ten_audit()}</h2>
						<button
							type="button"
							class="text-[13px] font-semibold text-brand-blue"
							onclick={() => viewAs('/settings/tenant/audit')}
						>
							{m.ten_audit_open()}
						</button>
					</div>
					{#if t.audit.length === 0}<p class="text-[13px] text-ink-muted">
							{m.ten_audit_empty()}
						</p>{/if}
					{#each t.audit as a, i (i)}
						{@const l = auditLine(a)}
						<div class="flex gap-3 text-[13px]">
							<span class="w-14 shrink-0 font-mono text-xs text-ink-muted">{time(a.at)}</span>
							<span>
								{a.actorName ||
									(a.personal?.actor === 'deleted' ? m.audit_deleted() : '')}{a.platform
									? ' ' + m.ten_platform_suffix()
									: ''}
								{l.before}<b>{l.name}</b>{l.after}
								{#if l.status}
									<span class="ml-1 inline-block align-middle">
										<StatusChip small tone={l.status.tone} label={l.status.text} />
									</span>
								{/if}
							</span>
						</div>
					{/each}
				</section>
			</div>

			<LiveHelp
				text={m.ten_detail_help()}
				bullets={[m.ten_detail_help_b1(), m.ten_detail_help_b2()]}
				handbook="mandanten/verwalten"
				handbookLabel={m.ten_detail_help_link()}
				question={m.ten_detail_ai_q()}
				answer={m.ten_detail_ai_a({
					name: t.name,
					used: t.usage.hosts,
					quota: t.quota.hosts || '–'
				})}
				prompt={`${m.ten_detail_ai_q()} (${t.name})`}
			/>
		</div>
	</div>

	<QuotaDialog bind:open={quotaOpen} tenant={t} onsaved={load} />
	<AssignHostDialog bind:open={assignOpen} tenant={t} onassigned={load} />
	<InviteUserDialog bind:open={inviteOpen} tenant={t} oncreated={load} />
	<ConfirmDialog
		bind:open={removeOpen}
		title={m.rel040_user_remove_title({ name: removeUser?.name ?? '' })}
		description={m.rel040_user_remove_text({ tenant: t.name })}
		confirmLabel={m.rel040_user_remove()}
		danger
		{busy}
		onconfirm={doRemoveUser}
	/>
	<ConfirmDialog
		bind:open={suspendOpen}
		title={m.ten_suspend_title({ name: t.name })}
		description={m.ten_suspend_text()}
		confirmLabel={m.ten_suspend()}
		danger
		{busy}
		onconfirm={setStatus}
	/>
{/if}
