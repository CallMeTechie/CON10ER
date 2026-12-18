<script lang="ts">
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import QuotaFields from './QuotaFields.svelte';
	import Field from '../Field.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import type { Tenant } from '#lib/tenants.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		tenant,
		onsaved,
		providerMode = false
	}: {
		open?: boolean;
		tenant: Pick<Tenant, 'id' | 'name' | 'quota' | 'provider'>;
		onsaved: () => void;
		/** A provider administrator gives quotas to a sub-tenant (0.6.0). */
		providerMode?: boolean;
	} = $props();

	let hosts = $state('');
	let stacks = $state('');
	let storageGb = $state('');
	let subTenants = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	onOpen(
		() => open,
		() => {
			hosts = tenant.quota.hosts ? String(tenant.quota.hosts) : '';
			stacks = tenant.quota.stacks ? String(tenant.quota.stacks) : '';
			storageGb = tenant.quota.storageBytes
				? String(Math.round(tenant.quota.storageBytes / 1024 ** 3))
				: '';
			subTenants = tenant.quota.tenants ? String(tenant.quota.tenants) : '';
			failure = '';
		}
	);

	const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		try {
			const body = {
				quota: {
					hosts: num(hosts),
					stacks: num(stacks),
					storageBytes: num(storageGb) * 1024 ** 3,
					tenants: tenant.provider ? num(subTenants) : undefined
				}
			};
			const params = { path: { tenantId: tenant.id } };
			if (providerMode) await call(api.PATCH('/provider/sub-tenants/{tenantId}', { params, body }));
			else await call(api.PATCH('/tenants/{tenantId}', { params, body }));
			toasts.success(m.ten_quota_saved({ name: tenant.name }));
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.ten_quota_title({ name: tenant.name })} size="md">
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<QuotaFields bind:hosts bind:stacks bind:storageGb />
		{#if tenant.provider}
			<Field
				label={m.vb06_quota_sub_tenants()}
				type="number"
				min="0"
				inputmode="numeric"
				bind:value={subTenants}
				hint={m.ten_quota_hint()}
			/>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{id}-form" class="btn btn-primary" disabled={busy}>
			{m.common_save()}
		</button>
	{/snippet}
</Modal>
