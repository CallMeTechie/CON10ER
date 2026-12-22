<script lang="ts">
	import Field from '../Field.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { planName, type CloudTenant } from '#lib/cloud.svelte.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// "Limits ändern …" (B6): the operator overrides the limits of a plan, with a reason.
	let {
		open = $bindable(false),
		tenant,
		onsaved
	}: {
		open?: boolean;
		tenant: CloudTenant;
		onsaved: () => void;
	} = $props();

	let stacks = $state('');
	let users = $state('');
	let reason = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	const text = (n: number) => (n < 0 ? '' : String(n));
	const amount = (n: number) => (n < 0 ? m.cloud_unlimited() : String(n));
	const num = (v: string | number) =>
		String(v ?? '').trim() === '' ? -1 : Math.max(0, Math.floor(Number(v) || 0));

	onOpen(
		() => open,
		() => {
			stacks = text(tenant.limits.stacks);
			users = text(tenant.limits.users);
			reason = '';
			failure = '';
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!reason.trim()) return;
		busy = true;
		failure = '';
		try {
			await call(
				api.PATCH('/cloud/tenants/{tenantId}', {
					params: { path: { tenantId: tenant.tenantId } },
					body: { limits: { stacks: num(stacks), users: num(users) }, reason: reason.trim() }
				})
			);
			toasts.success(m.cloud_op_lim_saved({ name: tenant.name }));
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.cloud_op_lim_title({ name: tenant.name })}
	description={m.cloud_op_lim_text({
		plan: planName(tenant.plan),
		stacks: amount(tenant.planLimits.stacks),
		users: amount(tenant.planLimits.users)
	})}
	size="md"
>
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div class="grid gap-4 sm:grid-cols-2">
			<Field
				label={m.nav_stacks()}
				type="number"
				min="0"
				inputmode="numeric"
				hint={m.cloud_op_lim_hint()}
				bind:value={stacks}
			/>
			<Field
				label={m.cloud_users()}
				type="number"
				min="0"
				inputmode="numeric"
				hint={m.cloud_op_lim_hint()}
				bind:value={users}
			/>
		</div>
		<Field
			label={m.cloud_op_lim_reason()}
			hint={m.cloud_op_lim_reason_hint()}
			maxlength={500}
			required
			bind:value={reason}
		/>
	</form>
	{#snippet footer()}
		<button
			type="button"
			class="btn btn-ghost mr-auto"
			onclick={() => {
				stacks = text(tenant.planLimits.stacks);
				users = text(tenant.planLimits.users);
			}}
		>
			{m.cloud_op_lim_reset()}
		</button>
		<button type="button" class="btn btn-secondary" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{id}-form"
			class="btn btn-primary"
			disabled={busy || !reason.trim()}
		>
			{m.common_save()}
		</button>
	{/snippet}
</Modal>
