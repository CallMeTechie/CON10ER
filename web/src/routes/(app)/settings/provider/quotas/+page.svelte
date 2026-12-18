<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import ProviderQuotaCard from '#lib/components/provider/ProviderQuotaCard.svelte';
	import QuotaBar from '#lib/components/tenants/QuotaBar.svelte';
	import QuotaDialog from '#lib/components/tenants/QuotaDialog.svelte';
	import TenantBadge from '#lib/components/tenants/TenantBadge.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import type { Tenant } from '#lib/tenants.ts';

	// Provider › Kontingente (0.6.0): the operator's quota for the provider, distributed among
	// the sub-tenants.
	useBreadcrumbs(() => [{ label: m.vb06_s_quotas() }]);

	let data = $state<components['schemas']['ProviderOverview'] | undefined>();
	let failure = $state('');
	let quotaFor = $state<Tenant | undefined>();
	let quotaOpen = $state(false);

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
</script>

<svelte:head><title>{m.vb06_s_quotas()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.vb06_s_quotas()} subtitle={m.vb06_quotas_subtitle()} />
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if !data}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<ProviderQuotaCard overview={data} />
		<section class="card flex flex-col gap-1 px-5 py-[18px]" aria-labelledby="prov-dist">
			<h2 id="prov-dist" class="mb-2 font-display text-base font-bold">{m.vb06_distribution()}</h2>
			{#each data.subTenants as t (t.id)}
				<div
					class="grid items-center gap-4 border-t border-line-soft py-3 md:grid-cols-[220px_1fr_1fr_auto]"
				>
					<span class="flex items-center gap-2.5">
						<TenantBadge id={t.id} name={t.name} size="sm" /><b class="text-sm">{t.name}</b>
					</span>
					<QuotaBar label={m.ten_hosts()} used={t.usage.hosts} quota={t.quota.hosts} />
					<QuotaBar
						label={m.ten_storage()}
						used={t.usage.storageBytes}
						quota={t.quota.storageBytes}
						bytes
					/>
					<button
						type="button"
						class="btn btn-secondary"
						disabled={session.readOnlyView}
						onclick={() => ((quotaFor = t), (quotaOpen = true))}
					>
						{m.ten_quota_change()}
					</button>
				</div>
			{:else}
				<p class="text-sm text-ink-muted">{m.vb06_no_sub_tenants()}</p>
			{/each}
		</section>
	{/if}
</div>

{#if quotaFor}<QuotaDialog
		bind:open={quotaOpen}
		tenant={quotaFor}
		onsaved={load}
		providerMode
	/>{/if}
