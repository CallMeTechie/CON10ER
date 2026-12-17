<script lang="ts">
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { meTenant, type Tenant } from '#lib/tenants.ts';

	/** Assigns a host of any tenant to this tenant (platform administrators). */
	let {
		open = $bindable(false),
		tenant,
		onassigned
	}: { open?: boolean; tenant: Pick<Tenant, 'id' | 'name'>; onassigned: () => void } = $props();

	let hosts = $state<Environment[]>([]);
	let choice = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();
	const names = $derived(
		Object.fromEntries((meTenant()?.tenants ?? []).map((t) => [t.id, t.name]))
	);

	$effect(() => {
		if (!open) return;
		choice = '';
		failure = '';
		void call(api.GET('/environments', { params: { query: { tenant: 'all' } } }))
			.then((list) => (hosts = list.filter((e) => e.tenantId !== tenant.id)))
			.catch((err) => (failure = errorMessage(err)));
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!choice) return;
		busy = true;
		failure = '';
		try {
			const h = await call(
				api.PUT('/tenants/{tenantId}/hosts/{envId}', {
					params: { path: { tenantId: tenant.id, envId: choice } }
				})
			);
			toasts.success(m.ten_assigned_done({ host: h.name, name: tenant.name }));
			open = false;
			onassigned();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.ten_assign_title({ name: tenant.name })}
	description={m.ten_assign_text()}
	size="md"
>
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div class="flex flex-col gap-1.5">
			<label for="{id}-host" class="text-sm font-medium">{m.ten_col_host()}</label>
			<select id="{id}-host" class="input" bind:value={choice} required>
				<option value="" disabled>{m.ten_assign_pick()}</option>
				{#each hosts as h (h.id)}
					<option value={h.id}>{h.name} · {names[h.tenantId ?? ''] ?? h.tenantName ?? '–'}</option>
				{/each}
			</select>
		</div>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{id}-form" class="btn btn-primary" disabled={busy || !choice}>
			{m.ten_assign_host()}
		</button>
	{/snippet}
</Modal>
