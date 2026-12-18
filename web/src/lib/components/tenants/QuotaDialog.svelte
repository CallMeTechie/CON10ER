<script lang="ts">
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import QuotaFields from './QuotaFields.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import type { Tenant } from '#lib/tenants.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		tenant,
		onsaved
	}: {
		open?: boolean;
		tenant: Pick<Tenant, 'id' | 'name' | 'quota'>;
		onsaved: () => void;
	} = $props();

	let hosts = $state('');
	let stacks = $state('');
	let storageGb = $state('');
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
			failure = '';
		}
	);

	const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		try {
			await call(
				api.PATCH('/tenants/{tenantId}', {
					params: { path: { tenantId: tenant.id } },
					body: {
						quota: {
							hosts: num(hosts),
							stacks: num(stacks),
							storageBytes: num(storageGb) * 1024 ** 3
						}
					}
				})
			);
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
