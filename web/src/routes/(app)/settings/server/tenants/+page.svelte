<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import QuotaBar from '#lib/components/tenants/QuotaBar.svelte';
	import TenantBadge from '#lib/components/tenants/TenantBadge.svelte';
	import TenantCreateDialog from '#lib/components/tenants/TenantCreateDialog.svelte';
	import TenantStatus from '#lib/components/tenants/TenantStatus.svelte';
	import AddressCheck from '#lib/components/tenants/AddressCheck.svelte';
	import ViewAsButton from '#lib/components/viewas/ViewAsButton.svelte';
	import { session } from '#lib/session.svelte.ts';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { editionName, licenseInfo } from '#lib/license.svelte.ts';
	import { isPlatformAdmin, type ServerAddress, type TenantList } from '#lib/tenants.ts';

	// Mandanten (M35): the platform view over all tenants with quotas, usage and own IPs.
	let list = $state<TenantList | undefined>();
	let server = $state<ServerAddress[]>([]);
	let failure = $state('');
	let createOpen = $state(false);

	useBreadcrumbs(() => [{ label: m.ten_nav() }]);

	async function load() {
		try {
			list = await call(api.GET('/tenants'));
			if (isPlatformAdmin()) server = (await call(api.GET('/tenant-addresses'))).server;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	usePolling(load, 30_000);
	$effect(() => {
		void licenseInfo.refresh();
	});
	const edition = $derived(licenseInfo.edition);
	const plan = $derived(m.ten_plan({ name: editionName(edition) }));

	const tenants = $derived(list?.tenants ?? []);
	// The tree (0.6.0): every provider followed by its sub-tenants, indented.
	const tree = $derived.by(() => {
		const all = list?.tenants ?? [];
		const out: { t: (typeof all)[number]; sub: boolean }[] = [];
		for (const t of all) {
			if (t.parentId && all.some((x) => x.id === t.parentId)) continue;
			out.push({ t, sub: false });
			for (const c of all) if (c.parentId === t.id) out.push({ t: c, sub: true });
		}
		return out;
	});
	const providers = $derived(
		tenants.filter((t) => t.provider).map((t) => ({ id: t.id, name: t.name }))
	);
	const canViewAs = $derived(isPlatformAdmin() && session.can('support:viewas'));
	const max = $derived(list?.limits.maxTenants ?? -1);
	const hosts = $derived(tenants.reduce((n, t) => n + t.usage.hosts, 0));
	const addresses = $derived(tenants.flatMap((t) => t.addresses));
	const open = $derived(addresses.filter((a) => a.checkStatus !== 'ok').length);
	const storage = $derived(tenants.reduce((n, t) => n + t.usage.storageBytes, 0));
	const serverIPv4 = $derived(
		server.find((s) => s.primary && s.family === 'ipv4' && !s.addressId)?.ip ?? server[0]?.ip
	);
	const countText = $derived(
		max >= 0
			? m.ten_count_of({ count: tenants.length, max })
			: m.ten_count({ count: tenants.length })
	);
</script>

<svelte:head><title>{m.ten_nav()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ten_nav()}>
		<p class="mt-1.5 flex flex-wrap items-center gap-1.5 text-sm text-ink-muted">
			{m.ten_platform_view()} · {plan} · {countText}
			<EditionBadge {edition} />
		</p>
		{#snippet actions()}
			{#if isPlatformAdmin()}
				<button type="button" class="btn btn-primary" onclick={() => (createOpen = true)}>
					<Plus class="size-4" aria-hidden="true" />{m.ten_create()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	{#if failure}<Notice kind="error" title={m.ten_load_failed()}>{failure}</Notice>{/if}

	<div class="grid gap-4 sm:grid-cols-2 @main-xl:grid-cols-4">
		<div class="card flex flex-col gap-1 px-4 py-3.5">
			<span class="text-[11px] font-semibold tracking-[.06em] text-ink-muted uppercase">
				{m.ten_nav()}
			</span>
			<span class="font-display text-[22px] font-bold">{formatNumber(tenants.length)}</span>
			<span class="text-xs font-semibold text-ink-muted">
				{(max >= 0 ? m.ten_stat_of({ max }) : m.ten_stat_unlimited()) +
					' · ' +
					editionName(edition)}
			</span>
		</div>
		<div class="card flex flex-col gap-1 px-4 py-3.5">
			<span class="text-[11px] font-semibold tracking-[.06em] text-ink-muted uppercase">
				{m.ten_hosts()}
			</span>
			<span class="font-display text-[22px] font-bold">{formatNumber(hosts)}</span>
			<span class="text-xs font-semibold text-success-ink">{m.ten_stat_hosts_assigned()}</span>
		</div>
		<div class="card flex flex-col gap-1 px-4 py-3.5">
			<span class="text-[11px] font-semibold tracking-[.06em] text-ink-muted uppercase">
				{m.ten_own_ips()}
			</span>
			<span class="font-display text-[22px] font-bold">{formatNumber(addresses.length)}</span>
			<span class="text-xs font-semibold {open ? 'text-warning-ink' : 'text-success-ink'}">
				{open ? m.ten_stat_checks_open({ count: open }) : m.ten_stat_checks_ok()}
			</span>
		</div>
		<div class="card flex flex-col gap-1 px-4 py-3.5">
			<span class="text-[11px] font-semibold tracking-[.06em] text-ink-muted uppercase">
				{m.ten_storage()}
			</span>
			<span class="font-display text-[22px] font-bold">{formatBytes(storage)}</span>
			<span class="text-xs font-semibold text-ink-muted">{m.ten_stat_storage()}</span>
		</div>
	</div>

	<section class="card overflow-hidden">
		<div class="border-b border-line px-[18px] py-3.5">
			<h2 class="font-display text-base font-bold">{m.ten_all()}</h2>
		</div>
		{#if !list}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<div class="overflow-x-auto">
				<table class="data-table min-w-[900px]">
					<caption class="sr-only">{m.ten_table_caption()}</caption>
					<thead>
						<tr>
							<th scope="col" class="w-[22%]">{m.ten_col_tenant()}</th>
							<th scope="col" class="w-[13%]">{m.ten_col_quota()}</th>
							<th scope="col" class="w-[8%]">{m.ten_hosts()}</th>
							<th scope="col" class="w-[8%]">{m.ten_stacks()}</th>
							<th scope="col" class="w-[15%]">{m.ten_storage()}</th>
							<th scope="col" class="w-[22%]">{m.ten_col_ip()}</th>
							<th scope="col" class="w-[12%]">{m.ten_col_status()}</th>
							{#if canViewAs}<th scope="col">
									<span class="sr-only">{m.col_actions()}</span>
								</th>{/if}
						</tr>
					</thead>
					<tbody>
						{#each tree as row (row.t.id)}
							{@const t = row.t}
							<tr>
								<th
									scope="row"
									class="border-b border-line-soft text-sm font-normal tracking-normal normal-case"
								>
									<span class="flex items-center gap-2.5 {row.sub ? 'pl-7' : ''}">
										{#if row.sub}<span class="-ml-4 text-ink-faint" aria-hidden="true">└</span>{/if}
										<TenantBadge id={t.id} name={t.name} size="lg" />
										<span class="flex flex-col gap-px">
											<span class="flex flex-wrap items-center gap-2">
												{#if isPlatformAdmin()}
													<a
														href="/settings/server/tenants/{t.id}"
														class="text-sm font-semibold text-ink"
													>
														{t.name}
													</a>
												{:else}
													<span class="text-sm font-semibold">{t.name}</span>
												{/if}
												{#if t.provider}
													<span
														class="rounded-full bg-lv-provider-bg px-2 py-px text-[11px] font-semibold tracking-wide text-lv-provider uppercase"
													>
														{m.vb06_kind_provider()}
													</span>
												{:else if row.sub}
													<span class="text-xs text-ink-muted">{m.vb06_sub_tenant()}</span>
												{/if}
											</span>
											<span class="text-xs text-ink-muted">
												{t.isDefault
													? m.ten_platform_admins()
													: t.admins.length
														? m.ten_admin_names({ names: t.admins.join(', ') })
														: m.ten_no_admin()}
											</span>
										</span>
									</span>
								</th>
								<td>
									<span class="block text-xs leading-[1.6] text-ink-muted">
										{#if t.provider}{m.vb06_n_sub_tenants({
												used: t.usage.tenants ?? 0,
												max: t.quota.tenants ? String(t.quota.tenants) : '∞'
											})}<br />{:else if row.sub}{m.vb06_from_provider({
												name: t.parentName ?? ''
											})}<br />{/if}
										{t.quota.hosts ? m.ten_n_hosts({ n: t.quota.hosts }) : m.ten_unlimited()}<br />
										{t.quota.stacks ? m.ten_n_stacks({ n: t.quota.stacks }) : m.ten_unlimited()}<br
										/>
										{t.quota.storageBytes ? formatBytes(t.quota.storageBytes) : m.ten_unlimited()}
									</span>
								</td>
								<td><b>{formatNumber(t.usage.hosts)}</b></td>
								<td><b>{formatNumber(t.usage.stacks)}</b></td>
								<td>
									<QuotaBar
										used={t.usage.storageBytes}
										quota={t.quota.storageBytes}
										bytes
										compact
									/>
								</td>
								<td>
									{#if t.addresses.length}
										<span class="flex flex-col gap-[3px]">
											{#each t.addresses as a (a.id)}
												<span class="flex items-center gap-1.5">
													<span class="font-mono text-xs">{a.ip}</span>
													<AddressCheck status={a.checkStatus} short />
												</span>
											{/each}
										</span>
									{:else}
										<span class="text-xs text-ink-muted">
											{m.ten_server_ip()}<br />
											{#if serverIPv4}<span class="font-mono">{serverIPv4}</span>{/if}
										</span>
									{/if}
								</td>
								<td><TenantStatus tenant={t} /></td>
								{#if canViewAs}
									<td class="text-right">
										{#if !t.isDefault}<ViewAsButton tenantId={t.id} tenantName={t.name} />{/if}
									</td>
								{/if}
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>

	<LiveHelp
		row
		text={m.ten_help_text()}
		bullets={[
			m.ten_help_b1(),
			m.ten_help_b2({ name: tenants.find((t) => t.isDefault)?.name ?? m.ten_default_name() })
		]}
		handbook="mandanten/ueberblick"
		handbookLabel={m.ten_help_link()}
		question={m.ten_ai_q()}
		answer={m.ten_ai_a()}
		prompt={m.ten_ai_q()}
	/>
</div>

<TenantCreateDialog bind:open={createOpen} oncreated={load} {providers} />
