<script lang="ts">
	import { pickable } from '#lib/cloudenv.ts';
	import { userLabel } from '#lib/users.ts';
	import { Plus } from '@lucide/svelte';
	import BindingDialog from './BindingDialog.svelte';
	import BindingsTable from './BindingsTable.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import SearchField from './SearchField.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type Group,
		type RoleBinding,
		type User
	} from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	let bindings = $state<RoleBinding[] | undefined>();
	let users = $state<User[]>([]);
	let groups = $state<Group[]>([]);
	let environments = $state<Environment[]>([]);
	let failure = $state('');
	let query = $state('');
	let typeFilter = $state<'' | 'user' | 'group'>('');
	let scopeFilter = $state('');
	let addOpen = $state(false);
	let removing = $state<RoleBinding | undefined>();
	let removeOpen = $state(false);
	let busy = $state(false);
	const id = $props.id();

	const serviceIds = $derived(new Set(users.filter((u) => u.kind === 'service').map((u) => u.id)));

	async function load() {
		try {
			const [list, people, services, grps, envs] = await Promise.all([
				call(api.GET('/role-bindings')),
				session.can('user:manage') ? call(api.GET('/users')).catch(() => []) : [],
				session.can('token:manage') ? call(api.GET('/service-accounts')).catch(() => []) : [],
				session.can('user:manage') ? call(api.GET('/groups')).catch(() => []) : [],
				call(api.GET('/environments')).catch(() => [] as Environment[])
			]);
			bindings = list.sort(
				(a, b) =>
					a.subjectName.localeCompare(b.subjectName) ||
					(a.environmentName ?? '').localeCompare(b.environmentName ?? '')
			);
			users = [...people, ...services].sort((a, b) => userLabel(a).localeCompare(userLabel(b)));
			groups = grps.sort((a, b) => a.name.localeCompare(b.name));
			environments = pickable(envs).sort((a, b) => a.name.localeCompare(b.name));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (bindings ?? []).filter(
			(b) =>
				(!typeFilter || b.subjectType === typeFilter) &&
				(!scopeFilter ||
					(scopeFilter === 'global' ? !b.environmentId : b.environmentId === scopeFilter)) &&
				(!q ||
					b.subjectName.toLowerCase().includes(q) ||
					b.role.toLowerCase().includes(q) ||
					roleLabel(b.role).toLowerCase().includes(q))
		);
	});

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

<div class="flex flex-col gap-4">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<p class="max-w-3xl text-sm text-ink-muted">{m.bindings_intro()}</p>
		<button
			type="button"
			class="btn btn-primary"
			disabled={!bindings || (!users.length && !groups.length)}
			onclick={() => (addOpen = true)}
		>
			<Plus class="size-4" aria-hidden="true" />{m.binding_add_title()}
		</button>
	</div>

	<div class="flex flex-wrap items-end gap-3">
		<SearchField bind:value={query} label={m.bindings_search()} placeholder={m.bindings_search()} />
		<div class="flex flex-col gap-1">
			<label for="{id}-type" class="text-xs font-medium text-ink-muted">
				{m.binding_subject_type()}
			</label>
			<select id="{id}-type" class="input h-10" bind:value={typeFilter}>
				<option value="">{m.bindings_filter_all()}</option>
				<option value="user">{m.binding_subject_user_or_service()}</option>
				<option value="group">{m.binding_subject_group()}</option>
			</select>
		</div>
		<div class="flex flex-col gap-1">
			<label for="{id}-scope" class="text-xs font-medium text-ink-muted">
				{m.binding_col_scope()}
			</label>
			<select id="{id}-scope" class="input h-10" bind:value={scopeFilter}>
				<option value="">{m.bindings_filter_all()}</option>
				<option value="global">{m.binding_scope_global()}</option>
				{#each environments as env (env.id)}
					<option value={env.id}>{env.name}</option>
				{/each}
			</select>
		</div>
	</div>

	{#if failure}<Notice kind="error" title={m.bindings_load_failed()}>{failure}</Notice>{/if}

	<div class="card relative overflow-x-auto">
		{#if !bindings}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<BindingsTable
				bindings={visible}
				caption={m.bindings_caption()}
				{serviceIds}
				canManage
				onremove={askRemove}
			/>
		{/if}
	</div>
	<p class="sr-only" aria-live="polite">
		{bindings ? m.bindings_count({ count: visible.length }) : ''}
	</p>
</div>

<BindingDialog bind:open={addOpen} {users} {groups} {environments} ondone={load} />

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
