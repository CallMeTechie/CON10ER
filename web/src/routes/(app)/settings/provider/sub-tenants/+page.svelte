<script lang="ts">
	import { MoreHorizontal, Plus } from '@lucide/svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import ProviderQuotaCard from '#lib/components/provider/ProviderQuotaCard.svelte';
	import InviteUserDialog from '#lib/components/tenants/InviteUserDialog.svelte';
	import QuotaDialog from '#lib/components/tenants/QuotaDialog.svelte';
	import TenantBadge from '#lib/components/tenants/TenantBadge.svelte';
	import TenantCreateDialog from '#lib/components/tenants/TenantCreateDialog.svelte';
	import ViewAsDialog from '#lib/components/viewas/ViewAsDialog.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { switchTenant, type Tenant } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// Provider › Unter-Mandanten (0.6.0): the provider's customers as tenants of their own.
	useBreadcrumbs(() => [{ label: m.vb06_s_sub_tenants() }]);

	let data = $state<components['schemas']['ProviderOverview'] | undefined>();
	let failure = $state('');
	let createOpen = $state(false);
	let quotaFor = $state<Tenant | undefined>();
	let quotaOpen = $state(false);
	let adminFor = $state<Tenant | undefined>();
	let adminOpen = $state(false);
	let viewFor = $state<Tenant | undefined>();
	let viewOpen = $state(false);

	async function load() {
		try {
			data = await call(api.GET('/provider'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void load();
	});

	async function open(t: Tenant) {
		try {
			await switchTenant(t.id, '/');
		} catch (err) {
			toasts.error(m.ten_switch_failed(), errorMessage(err));
		}
	}

	async function setStatus(t: Tenant) {
		const next = t.status === 'suspended' ? 'active' : 'suspended';
		try {
			await call(
				api.PATCH('/provider/sub-tenants/{tenantId}', {
					params: { path: { tenantId: t.id } },
					body: { status: next }
				})
			);
			await load();
		} catch (err) {
			toasts.error(m.ten_status_failed(), errorMessage(err));
		}
	}

	function actions(t: Tenant): MenuEntry[] {
		const out: MenuEntry[] = [
			{ label: m.ten_quota_change(), onselect: () => ((quotaFor = t), (quotaOpen = true)) },
			{ label: m.vb06_add_admin(), onselect: () => ((adminFor = t), (adminOpen = true)) }
		];
		if (!session.view)
			out.push({ label: m.vb06_take_over(), onselect: () => ((viewFor = t), (viewOpen = true)) });
		out.push({
			label: t.status === 'suspended' ? m.ten_unsuspend() : m.ten_suspend(),
			onselect: () => void setStatus(t)
		});
		return out;
	}
</script>

<svelte:head><title>{m.vb06_s_sub_tenants()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.vb06_s_sub_tenants()} subtitle={m.vb06_sub_subtitle()}>
		{#snippet actions()}
			<button
				type="button"
				class="btn inline-flex items-center gap-2 bg-lv-provider text-white"
				disabled={session.readOnlyView}
				onclick={() => (createOpen = true)}
			>
				<Plus class="size-4" aria-hidden="true" />{m.vb06_create_sub()}
			</button>
		{/snippet}
	</PageHeader>
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if !data}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<section class="card relative overflow-x-auto">
			<table class="data-table min-w-[820px]">
				<caption class="sr-only">{m.vb06_s_sub_tenants()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.vb06_col_sub()}</th>
						<th scope="col">{m.ten_hosts()}</th>
						<th scope="col">{m.vb06_col_load()}</th>
						<th scope="col">{m.ten_storage()}</th>
						<th scope="col">{m.ten_col_status()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each data.subTenants as t (t.id)}
						<tr>
							<td>
								<span class="flex items-center gap-2.5">
									<TenantBadge id={t.id} name={t.name} size="lg" />
									<span class="flex flex-col">
										<b class="text-sm">{t.name}</b>
										<span class="text-xs text-ink-muted">
											{t.admins.length
												? m.ten_admin_names({ names: t.admins.join(', ') })
												: m.ten_no_admin()}
										</span>
									</span>
								</span>
							</td>
							<td>
								{t.quota.hosts
									? m.vb06_of({
											used: formatNumber(t.usage.hosts),
											max: formatNumber(t.quota.hosts)
										})
									: formatNumber(t.usage.hosts)}
							</td>
							<td>{m.vb06_n_stacks({ n: t.usage.stacks })}</td>
							<td>
								{t.quota.storageBytes
									? m.vb06_of({
											used: formatBytes(t.usage.storageBytes),
											max: formatBytes(t.quota.storageBytes)
										})
									: formatBytes(t.usage.storageBytes)}
							</td>
							<td>
								<StatusChip
									small
									tone={t.status === 'suspended' ? 'neutral' : 'ok'}
									label={t.status === 'suspended' ? m.ten_status_suspended() : m.vb06_active()}
								/>
							</td>
							<td class="text-right whitespace-nowrap">
								<button type="button" class="btn btn-secondary h-8" onclick={() => open(t)}>
									{m.vb06_open()}
								</button>
								{#if !session.readOnlyView}
									<Menu
										label={m.users_more_actions({ name: t.name })}
										items={actions(t)}
										triggerClass="btn btn-secondary inline-grid h-8 w-10 place-items-center align-middle"
									>
										{#snippet trigger()}<MoreHorizontal
												class="size-4"
												aria-hidden="true"
											/>{/snippet}
									</Menu>
								{/if}
							</td>
						</tr>
					{:else}
						<tr><td colspan="6" class="text-ink-muted">{m.vb06_no_sub_tenants()}</td></tr>
					{/each}
				</tbody>
			</table>
		</section>
		<ProviderQuotaCard overview={data} />
		<section class="card flex flex-col gap-2 px-5 py-[18px]" aria-labelledby="prov-see">
			<h2 id="prov-see" class="font-display text-base font-bold">{m.vb06_customers_see()}</h2>
			<p class="text-[13px] text-ink-muted">
				{m.vb06_customers_see_text_a()}
				<a href={SETTINGS.branding} class="text-brand-blue">{m.vb06_s_branding()}</a>
				{m.vb06_customers_see_text_b()}
			</p>
		</section>
	{/if}
</div>

<TenantCreateDialog bind:open={createOpen} oncreated={load} providerMode />
{#if quotaFor}<QuotaDialog
		bind:open={quotaOpen}
		tenant={quotaFor}
		onsaved={load}
		providerMode
	/>{/if}
{#if adminFor}
	<InviteUserDialog bind:open={adminOpen} tenant={adminFor} providerMode oncreated={load} />
{/if}
{#if viewFor}<ViewAsDialog
		bind:open={viewOpen}
		tenantId={viewFor.id}
		tenantName={viewFor.name}
	/>{/if}
