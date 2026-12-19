<script lang="ts">
	import {
		Archive,
		ArrowRight,
		Bot,
		Check,
		Database,
		Globe,
		Headset,
		KeyRound,
		Server,
		ShieldCheck,
		SlidersHorizontal,
		TriangleAlert,
		Upload
	} from '@lucide/svelte';
	import FullBackupCreateDialog from '#lib/components/fullbackup/FullBackupCreateDialog.svelte';
	import FullBackupFilesTable from '#lib/components/fullbackup/FullBackupFilesTable.svelte';
	import FullBackupHistory from '#lib/components/fullbackup/FullBackupHistory.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		bytes,
		dayTime,
		shortDuration,
		type FullBackupOverview,
		type FullBackupTenantStatus
	} from '#lib/fullbackup.ts';
	import { tenantInitials } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.fb_srv_title() }]);

	let overview = $state<FullBackupOverview | undefined>();
	let tenants = $state<FullBackupTenantStatus[]>([]);
	let failure = $state('');
	let createOpen = $state(false);
	let exportTenant = $state<FullBackupTenantStatus | undefined>();
	let exportOpen = $state(false);

	async function load() {
		try {
			const [o, t] = await Promise.all([
				call(api.GET('/full-backups', { params: { query: { scope: 'server' } } })),
				call(api.GET('/full-backups/tenants'))
			]);
			overview = o;
			tenants = t;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void load();
		const t = setInterval(() => {
			if (overview?.files.some((f) => f.status === 'running')) void load();
		}, 3000);
		return () => clearInterval(t);
	});

	const sched = $derived(overview?.schedule);
	const files = $derived(overview?.files ?? []);
	const last = $derived(files.find((f) => f.status !== 'running'));
	const target = $derived(overview?.targets.find((t) => t.id === sched?.repositoryId)?.name ?? '');
	const second = $derived(
		overview?.targets.find((t) => t.id === sched?.secondRepositoryId)?.name ?? ''
	);
	const info = $derived(
		(overview?.server ?? {}) as {
			domains?: string[];
			hosts?: { kind: string }[];
			tenants?: number;
			counts?: Record<string, number>;
		}
	);
	const roots = $derived(tenants.filter((t) => !t.parentId));
	const childrenOf = (id: string) => tenants.filter((t) => t.parentId === id);

	async function remind(t: FullBackupTenantStatus) {
		try {
			const r = await call(
				api.POST('/full-backups/tenants/{tenantId}/remind', {
					params: { path: { tenantId: t.tenantId } }
				})
			);
			toasts.success(m.fb_reminded({ name: t.tenantName, n: r.notified }));
		} catch (err) {
			toasts.error(m.fb_remind_failed(), errorMessage(err));
		}
	}

	const serverRows = $derived([
		{
			icon: SlidersHorizontal,
			label: m.fb_srv_settings(),
			hint: m.fb_srv_settings_hint(),
			included: true
		},
		{ icon: KeyRound, label: m.fb_srv_certs(), hint: m.fb_srv_certs_hint(), included: false },
		{
			icon: ShieldCheck,
			label: m.fb_srv_license(),
			hint: m.fb_srv_license_hint(),
			included: false
		},
		{
			icon: Globe,
			label: m.fb_srv_edge(),
			hint: m.fb_srv_edge_hint({ n: info.domains?.length ?? 0 }),
			included: true
		},
		{
			icon: Server,
			label: m.fb_srv_hosts(),
			hint: m.fb_srv_hosts_hint({ n: info.hosts?.length ?? 0 }),
			included: true
		},
		{ icon: Bot, label: m.fb_srv_assistant(), hint: m.fb_srv_assistant_hint(), included: true },
		{ icon: Headset, label: m.fb_srv_support(), hint: m.fb_srv_support_hint(), included: true },
		{ icon: Database, label: m.fb_srv_db(), hint: m.fb_srv_db_hint(), included: true }
	]);
</script>

<svelte:head><title>{m.fb_srv_title()} · CON10ER</title></svelte:head>

<div class="flex min-w-0 flex-col gap-5">
	<div class="flex flex-col gap-2">
		<h1 class="font-display text-[28px] leading-tight font-bold">{m.fb_srv_title()}</h1>
		<p class="max-w-[900px] text-sm text-ink-muted">{m.fb_srv_sub()}</p>
	</div>
	<div class="flex flex-wrap items-center gap-2.5">
		<button
			type="button"
			class="btn btn-primary h-10"
			disabled={!overview?.permissions.export}
			onclick={() => (createOpen = true)}
		>
			<Archive class="size-4" aria-hidden="true" />{m.fb_backup_now()}
		</button>
		<a href="/backups/complete/partial" class="btn btn-neutral h-10">
			<Check class="size-4" aria-hidden="true" />{m.fb_partial()}
		</a>
		<a href="/backups/import?scope=server" class="btn btn-neutral h-10">
			<Upload class="size-4" aria-hidden="true" />{m.fb_import()}
		</a>
		<span class="max-w-[400px] text-xs text-ink-muted">{m.fb_srv_partial_note()}</span>
	</div>

	{#if failure}<Notice kind="error" title={m.fb_load_failed()}>{failure}</Notice>{/if}
	{#if !overview}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<section class="grid gap-4 sm:grid-cols-3" aria-label={m.fb_kpis()}>
			<div class="fb-kpi">
				<span class="fb-kpi-label">{m.fb_srv_last()}</span>
				{#if last}
					<span
						class="fb-kpi-value {last.status === 'ok' ? 'text-success-ink' : 'text-danger-ink'}"
					>
						{dayTime(last.createdAt)}
					</span>
					<span class="text-xs text-ink-muted">
						{bytes(last.size)} · {shortDuration(last.durationMs)}
					</span>
				{:else}
					<span class="fb-kpi-value text-ink-faint">–</span>
				{/if}
			</div>
			<div class="fb-kpi">
				<span class="fb-kpi-label">{m.fb_kpi_next()}</span>
				<span class="fb-kpi-value">
					{sched?.enabled && sched.nextRunAt ? dayTime(sched.nextRunAt) : m.fb_off()}
				</span>
				<span class="text-xs text-ink-muted">
					{sched?.frequency === 'weekly' ? m.fb_freq_weekly() : m.fb_freq_daily()} · {m.fb_keep_n({
						n: sched?.keepLast ?? 0
					})}
				</span>
			</div>
			<div class="fb-kpi">
				<span class="fb-kpi-label">{m.fb_kpi_target()}</span>
				<span class="fb-kpi-value truncate">{target || '–'}</span>
				<span class="text-xs text-ink-muted">
					{second ? m.fb_second_copy_named({ name: second }) : target ? '' : m.fb_no_target()}
				</span>
			</div>
		</section>

		<section class="card flex flex-col gap-4 p-5" aria-labelledby="fb-srv-in">
			<div class="flex items-baseline justify-between">
				<h2 id="fb-srv-in" class="font-display text-base font-bold">{m.fb_srv_in()}</h2>
				<span class="text-xs text-ink-muted">{m.fb_srv_in_hint()}</span>
			</div>
			<div class="grid gap-5 @main-lg:grid-cols-2">
				<div class="flex flex-col gap-2">
					<b class="text-sm">{m.fb_srv_all_tenants({ n: tenants.length })}</b>
					{#each roots as t (t.tenantId)}
						<div class="flex items-center gap-3 rounded-lg border border-line p-2.5">
							<span
								class="grid size-7 place-items-center rounded-md text-[11px] font-bold text-white {t.provider
									? 'bg-lv-provider'
									: 'bg-brand-anthracite'}"
							>
								{tenantInitials(t.tenantName)}
							</span>
							<span class="min-w-0">
								<b class="block text-sm">{t.tenantName}</b><span class="text-xs text-ink-muted">
									{t.provider ? m.fb_provider_label() : t.slug}
								</span>
							</span>
						</div>
						{#each childrenOf(t.tenantId) as c (c.tenantId)}
							<div class="ml-7 flex items-center gap-3 rounded-lg border border-line p-2.5">
								<span
									class="grid size-7 place-items-center rounded-md bg-lv-tenant text-[11px] font-bold text-white"
								>
									{tenantInitials(c.tenantName)}
								</span>
								<span>
									<b class="block text-sm">{c.tenantName}</b><span class="text-xs text-ink-muted">
										{c.slug}
									</span>
								</span>
							</div>
						{/each}
					{/each}
					<p class="text-xs text-ink-muted">{m.fb_srv_tenants_note()}</p>
				</div>
				<div class="flex flex-col">
					<b class="mb-2 text-sm">{m.fb_srv_only_here()}</b>
					{#each serverRows as r (r.label)}
						<div class="flex items-start gap-3 border-b border-line-soft py-2 last:border-b-0">
							<span
								class="grid size-7 flex-none place-items-center rounded-md {r.included
									? 'bg-lv-server-bg text-lv-server'
									: 'bg-chip-neutral text-ink-muted'}"
							>
								<r.icon class="size-4" aria-hidden="true" />
							</span>
							<b class="w-[44%] text-sm {r.included ? '' : 'text-ink-muted line-through'}">
								{r.label}
							</b>
							<span class="flex-1 text-xs text-ink-muted">{r.hint}</span>
						</div>
					{/each}
				</div>
			</div>
		</section>

		<section class="card flex flex-col gap-3 p-5" aria-labelledby="fb-srv-sched">
			<div class="flex items-center justify-between">
				<h2 id="fb-srv-sched" class="font-display text-base font-bold">{m.fb_srv_sched_key()}</h2>
				<a href="/backups/complete/schedule?scope=server" class="btn btn-neutral btn-sm">
					{m.fb_change()}
				</a>
			</div>
			<dl class="grid grid-cols-[150px_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
				<dt class="text-ink-muted">{m.fb_when()}</dt>
				<dd>
					{sched?.enabled
						? m.fb_when_text({
								freq: sched.frequency === 'weekly' ? m.fb_freq_weekly() : m.fb_freq_daily(),
								time: sched.time,
								tz: sched.timezone
							})
						: m.fb_off()}
				</dd>
				<dt class="text-ink-muted">{m.fb_keep()}</dt>
				<dd>{m.fb_keep_text({ n: sched?.keepLast ?? 0, months: sched?.keepMonthly ?? 0 })}</dd>
				<dt class="text-ink-muted">{m.fb_where()}</dt>
				<dd class="flex flex-wrap items-center gap-2">
					{target || m.fb_no_target()}{#if sched?.folder}<code
							class="rounded border border-line bg-brand-light px-1.5 py-0.5 font-mono text-xs"
						>
							/{sched.folder}
						</code>{/if}{#if second}
						· {m.fb_second_copy_named({ name: second })}{/if}
				</dd>
				<dt class="text-ink-muted">{m.fb_key_title()}</dt>
				<dd>
					{#if overview.key.configured}{m.fb_srv_key_line({
							fp: overview.key.fingerprint ?? '',
							date: dayTime(overview.key.recoverySetAt, false)
						})}{:else}<span class="font-semibold text-warning-ink">
							{m.fb_key_not_configured()}
						</span>{/if}
				</dd>
				<dt class="text-ink-muted">{m.fb_probe()}</dt>
				<dd>{sched && sched.checkWeekday >= 0 ? m.fb_probe_weekly() : m.fb_probe_off()}</dd>
				<dt class="text-ink-muted">{m.fb_data()}</dt>
				<dd>
					{sched?.withData ? m.fb_data_included() : m.fb_data_stay()}{sched?.includeAudit
						? ' · ' + m.fb_with_audit()
						: ''}
				</dd>
			</dl>
			<div
				class="flex gap-3 rounded-lg border border-status-warning/50 bg-chip-warn p-3 text-[13px]"
			>
				<TriangleAlert class="mt-0.5 size-4 flex-none text-warning-ink" aria-hidden="true" />
				<span>{m.fb_srv_keep_outside()}</span>
			</div>
		</section>

		<FullBackupFilesTable
			files={overview.files}
			scope="server"
			canExport={overview.permissions.export}
			canImport={overview.permissions.import}
			onchange={load}
		/>

		<section class="card overflow-hidden" aria-labelledby="fb-srv-tenants">
			<div class="px-5 pt-4 pb-3">
				<h2 id="fb-srv-tenants" class="font-display text-base font-bold">
					{m.fb_srv_tenant_backups()}
				</h2>
				<p class="mt-0.5 text-xs text-ink-muted">{m.fb_srv_tenant_backups_sub()}</p>
			</div>
			<div class="relative overflow-x-auto">
				<table class="w-full min-w-[760px] text-[13px]">
					<thead>
						<tr
							class="bg-brand-light text-left text-[11px] tracking-[.06em] text-ink-muted uppercase"
						>
							<th scope="col" class="w-[24%] border-y border-line px-4 py-2.5 font-semibold">
								{m.fb_map_tenant()}
							</th>
							<th scope="col" class="border-y border-line px-4 py-2.5 font-semibold">
								{m.fb_tab()}
							</th>
							<th scope="col" class="w-[18%] border-y border-line px-4 py-2.5 font-semibold">
								{m.fb_last()}
							</th>
							<th scope="col" class="w-[18%] border-y border-line px-4 py-2.5">
								<span class="sr-only">{m.col_actions()}</span>
							</th>
						</tr>
					</thead>
					<tbody>
						{#each tenants as t (t.tenantId)}
							<tr class="border-b border-line-soft last:border-b-0">
								<th scope="row" class="px-4 py-2.5 text-left font-semibold">
									<span class="inline-flex items-center gap-2">
										<span
											class="grid size-6 place-items-center rounded-md text-[10px] font-bold text-white {t.provider
												? 'bg-lv-provider'
												: t.parentId
													? 'bg-lv-tenant'
													: 'bg-brand-anthracite'}"
										>
											{tenantInitials(t.tenantName)}
										</span>{t.tenantName}
									</span>
								</th>
								<td class="px-4 py-2.5">
									{#if t.enabled}
										{t.frequency === 'weekly' ? m.fb_freq_weekly() : m.fb_freq_daily()}{t.subtenants
											? ', ' + m.fb_with_subtenants()
											: ''} · {t.repositoryName ?? '–'}{t.ownTarget ? ' ' + m.fb_own_target() : ''}
									{:else}
										<span class="font-semibold text-lv-server">{m.fb_no_own_backup()}</span>
									{/if}
								</td>
								<td class="px-4 py-2.5">
									{#if t.lastAt}
										<span class="inline-flex items-center gap-1.5">
											<span
												class="size-2 rounded-full {t.lastStatus === 'ok'
													? 'bg-dot-ok'
													: 'bg-status-danger'}"
												aria-hidden="true"
											></span>{dayTime(t.lastAt)}
										</span>
									{:else}–{/if}
								</td>
								<td class="px-4 py-2.5 text-right">
									<div class="flex justify-end gap-2">
										{#if !t.enabled}<button
												type="button"
												class="btn btn-neutral btn-sm"
												onclick={() => remind(t)}
											>
												{m.fb_remind()}
											</button>{/if}
										<button
											type="button"
											class="btn btn-neutral btn-sm"
											onclick={() => {
												exportTenant = t;
												exportOpen = true;
											}}
										>
											{m.fb_export_tenant()}
										</button>
									</div>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		</section>

		<FullBackupHistory scope="server" title={m.fb_srv_audit()} />

		<section
			class="card flex flex-col gap-3 border-t-[3px] border-t-lv-server p-5"
			aria-labelledby="fb-srv-new"
		>
			<h2 id="fb-srv-new" class="font-display text-base font-bold">{m.fb_srv_new_title()}</h2>
			<p class="text-sm text-ink-muted">{m.fb_srv_new_text()}</p>
			<ol class="flex flex-col gap-1.5 text-sm">
				<li>1. {m.fb_srv_new_1()}</li>
				<li>2. {m.fb_srv_new_2()}</li>
				<li>3. {m.fb_srv_new_3()}</li>
			</ol>
			<a
				href="/handbook/backups/komplettsicherung"
				class="inline-flex items-center gap-1 text-sm font-semibold text-brand-blue hover:underline"
			>
				{m.fb_srv_handbook()}<ArrowRight class="size-3.5" aria-hidden="true" />
			</a>
		</section>
	{/if}
</div>

<FullBackupCreateDialog bind:open={createOpen} {overview} scope="server" oncreated={load} />
{#if exportTenant}
	<FullBackupCreateDialog
		bind:open={exportOpen}
		{overview}
		scope="tenant"
		tenantId={exportTenant.tenantId}
		tenantName={exportTenant.tenantName}
		tenantKey={exportTenant.keyConfigured}
		oncreated={load}
	/>
{/if}

<style>
	.fb-kpi {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 16px 18px;
		background: var(--color-card);
		border: 1px solid var(--color-line);
		border-radius: 12px;
		min-width: 0;
	}
	.fb-kpi-label {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
	}
	.fb-kpi-value {
		font-family: var(--font-display);
		font-size: 24px;
		font-weight: 700;
	}
</style>
