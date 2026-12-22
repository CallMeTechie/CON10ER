<script lang="ts">
	import { Eye, Pencil, Plus, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import RoleDialog from './RoleDialog.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type PermissionInfo,
		type RoleDefinition
	} from '#lib/api/client.ts';
	import { roleDescription } from '#lib/access.ts';
	import { roles } from '#lib/roles.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	let catalog = $state<PermissionInfo[] | undefined>();
	let failure = $state('');
	let dialogOpen = $state(false);
	let selected = $state<RoleDefinition | undefined>();
	let deleteOpen = $state(false);
	let deleting = $state<RoleDefinition | undefined>();
	let busy = $state(false);

	const canManage = $derived(session.can('role:manage'));

	async function load() {
		try {
			const [, perms] = await Promise.all([roles.load(true), call(api.GET('/permissions'))]);
			catalog = perms;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	function open(r?: RoleDefinition) {
		selected = r;
		dialogOpen = true;
	}

	function askDelete(r: RoleDefinition) {
		deleting = r;
		deleteOpen = true;
	}

	async function confirmDelete() {
		const r = deleting;
		if (!r) return;
		busy = true;
		try {
			await call(api.DELETE('/roles/{roleName}', { params: { path: { roleName: r.name } } }));
			toasts.success(m.role_deleted({ name: r.name }));
			deleteOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.role_delete_failed({ name: r.name }), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<p class="max-w-3xl text-sm text-ink-muted">{m.roles_intro()}</p>
		{#if canManage}
			<button type="button" class="btn btn-primary" disabled={!catalog} onclick={() => open()}>
				<Plus class="size-4" aria-hidden="true" />{m.role_create()}
			</button>
		{/if}
	</div>

	{#if failure}<Notice kind="error" title={m.roles_load_failed()}>{failure}</Notice>{/if}

	<div class="card relative overflow-x-auto">
		{#if !roles.list || !catalog}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[820px]">
				<caption class="sr-only">{m.roles_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.role_name()}</th>
						<th scope="col">{m.role_description()}</th>
						<th scope="col">{m.role_permissions()}</th>
						<th scope="col">{m.roles_col_mfa()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each roles.list as r (r.name)}
						<tr>
							<td>
								<span class="font-medium">{roleLabel(r.name)}</span>
								<span class="mt-0.5 flex items-center gap-2">
									<code class="font-mono text-xs text-ink-faint">{r.name}</code>
									<StatusChip
										small
										tone={r.builtin ? 'info' : 'neutral'}
										label={r.builtin ? m.roles_builtin() : m.roles_custom()}
									/>
								</span>
							</td>
							<td class="max-w-md text-ink-muted">{roleDescription(r) || '–'}</td>
							<td class="whitespace-nowrap">
								{m.roles_perm_count({ count: r.permissions.length, total: catalog.length })}
							</td>
							<td>
								{#if r.requireMfa}
									<StatusChip small tone="warn" label={m.roles_mfa_required()} />
								{:else}
									<span class="text-ink-faint">–</span>
								{/if}
							</td>
							<td class="text-right whitespace-nowrap">
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md"
									aria-label={canManage
										? m.role_edit_title({ name: roleLabel(r.name) })
										: m.role_view_title({ name: roleLabel(r.name) })}
									onclick={() => open(r)}
								>
									{#if canManage}
										<Pencil class="size-4" aria-hidden="true" />
									{:else}
										<Eye class="size-4" aria-hidden="true" />
									{/if}
								</button>
								{#if canManage}
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink disabled:opacity-40"
										aria-label={m.role_delete_label({ name: r.name })}
										title={r.builtin ? m.role_builtin_no_delete() : undefined}
										disabled={r.builtin}
										onclick={() => askDelete(r)}
									>
										<Trash2 class="size-4" aria-hidden="true" />
									</button>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</div>
</div>

{#if catalog}
	<RoleDialog bind:open={dialogOpen} role={selected} {catalog} {canManage} ondone={load} />
{/if}

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.role_delete_title({ name: deleting?.name ?? '' })}
	description={m.role_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirmDelete}
/>
