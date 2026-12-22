<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { formatRelative, m } from '#lib/i18n.ts';
	import { isPlatformAdmin, meTenant, type TenantAddress } from '#lib/tenants.ts';

	// Eigene IP (0.6.0): the tenant reads the addresses the operator gave it; only the operator
	// changes them (Server › Netzwerk).
	useBreadcrumbs(() => [{ label: m.ia06_s_address() }]);

	let addresses = $state<TenantAddress[] | undefined>();
	let failure = $state('');

	$effect(() => {
		void (async () => {
			try {
				const list = await call(api.GET('/tenant-addresses'));
				const active = meTenant()?.activeId;
				// Platform administrators get every tenant's addresses: show the active one's.
				addresses =
					isPlatformAdmin() && active
						? list.addresses.filter((a) => a.tenantId === active)
						: list.addresses;
				failure = '';
			} catch (err) {
				failure = errorMessage(err);
			}
		})();
	});
</script>

<svelte:head><title>{m.ia06_s_address()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_address()} subtitle={m.ia06_address_subtitle()}>
		{#snippet actions()}
			{#if isPlatformAdmin()}
				<a href={SETTINGS.network} class="btn btn-secondary">{m.ia06_address_edit()}</a>
			{/if}
		{/snippet}
	</PageHeader>
	{#if failure}
		<Notice kind="error">{failure}</Notice>
	{:else if !addresses}
		<Spinner label={m.common_loading()} />
	{:else if addresses.length === 0}
		<div class="card p-6 text-sm text-ink-muted">{m.ia06_address_none()}</div>
	{:else}
		<div class="card relative overflow-x-auto">
			<table class="data-table min-w-[560px]">
				<thead>
					<tr>
						<th scope="col">{m.ia06_address_col_ip()}</th>
						<th scope="col">{m.ia06_address_col_family()}</th>
						<th scope="col">{m.ia06_address_col_status()}</th>
						<th scope="col">{m.ia06_address_col_checked()}</th>
					</tr>
				</thead>
				<tbody>
					{#each addresses as a (a.id)}
						<tr>
							<td class="font-mono text-[13px]">{a.ip}</td>
							<td>{a.family === 'ipv6' ? 'IPv6' : 'IPv4'}</td>
							<td>
								<StatusChip
									small
									tone={a.checkStatus === 'ok'
										? 'ok'
										: a.checkStatus === 'missing'
											? 'error'
											: 'neutral'}
									label={a.checkStatus === 'ok'
										? m.ia06_address_ok()
										: a.checkStatus === 'missing'
											? m.ia06_address_missing()
											: m.ia06_address_unchecked()}
								/>
							</td>
							<td class="text-ink-muted">{a.checkedAt ? formatRelative(a.checkedAt) : '–'}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
	<p class="text-xs text-ink-faint">{m.ia06_address_readonly()}</p>
</div>
