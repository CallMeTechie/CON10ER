<script lang="ts">
	import { pickable } from '#lib/cloudenv.ts';
	import { Plus } from '@lucide/svelte';
	import BindingDialog from './BindingDialog.svelte';
	import BindingsTable from './BindingsTable.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type RoleBinding,
		type SubjectType
	} from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		subject
	}: {
		open?: boolean;
		/** `role` is the role at the user itself (acts like a global binding). */
		subject?: { type: SubjectType; id: string; name: string; role?: string };
	} = $props();

	let bindings = $state<RoleBinding[] | undefined>();
	let environments = $state<Environment[]>([]);
	let failure = $state('');
	let addOpen = $state(false);
	let removing = $state<RoleBinding | undefined>();
	let removeOpen = $state(false);
	let busy = $state(false);

	const canManage = $derived(session.can('role:manage'));

	async function load() {
		if (!subject) return;
		try {
			const [list, envs] = await Promise.all([
				call(
					api.GET('/role-bindings', {
						params: { query: { subjectType: subject.type, subjectId: subject.id } }
					})
				),
				call(api.GET('/environments')).catch(() => [] as Environment[])
			]);
			bindings = list;
			environments = pickable(envs);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	onOpen(
		() => open && !!subject,
		() => {
			bindings = undefined;
			failure = '';
			void load();
		}
	);

	function askRemove(b: RoleBinding) {
		removing = b;
		removeOpen = true;
	}

	async function confirmRemove() {
		const b = removing;
		if (!b) return;
		busy = true;
		try {
			await call(
				api.DELETE('/role-bindings/{bindingId}', { params: { path: { bindingId: b.id } } })
			);
			toasts.success(m.binding_removed());
			removeOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.binding_remove_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.bindings_of_title({ name: subject?.name ?? '' })}
	description={m.bindings_of_description()}
	size="lg"
>
	<div class="flex flex-col gap-4">
		{#if subject?.role}
			<p class="text-sm">
				{m.bindings_user_role()} <strong>{roleLabel(subject.role)}</strong>
				<span class="text-ink-muted">({m.binding_scope_global()})</span>
			</p>
		{/if}
		{#if failure}
			<Notice kind="error">{failure}</Notice>
		{:else if !bindings}
			<Spinner label={m.common_loading()} />
		{:else}
			<div class="overflow-x-auto rounded-lg border border-line">
				<BindingsTable
					{bindings}
					caption={m.bindings_of_title({ name: subject?.name ?? '' })}
					showSubject={false}
					{canManage}
					onremove={askRemove}
				/>
			</div>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_close()}
		</button>
		{#if canManage}
			<button type="button" class="btn btn-primary" onclick={() => (addOpen = true)}>
				<Plus class="size-4" aria-hidden="true" />{m.binding_add()}
			</button>
		{/if}
	{/snippet}
</Modal>

{#if subject && canManage}
	<BindingDialog
		bind:open={addOpen}
		subject={{ type: subject.type, id: subject.id, name: subject.name }}
		{environments}
		ondone={load}
	/>
	<ConfirmDialog
		bind:open={removeOpen}
		title={m.binding_remove_title()}
		description={removing
			? m.binding_remove_description({
					subject: removing.subjectName,
					role: roleLabel(removing.role),
					scope: removing.environmentName || m.binding_scope_global()
				})
			: undefined}
		confirmLabel={m.common_delete()}
		danger
		{busy}
		onconfirm={confirmRemove}
	/>
{/if}
