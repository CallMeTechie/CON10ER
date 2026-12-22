<script lang="ts">
	import { Pencil, Plus, ShieldCheck, Trash2, UsersRound } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import GroupDialog from './GroupDialog.svelte';
	import GroupMembersDialog from './GroupMembersDialog.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import SubjectBindingsDialog from './SubjectBindingsDialog.svelte';
	import { api, call, errorMessage, type Group, type User } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let groups = $state<Group[] | undefined>();
	let candidates = $state<User[]>([]);
	let failure = $state('');
	let editOpen = $state(false);
	let editing = $state<Group | undefined>();
	let membersOpen = $state(false);
	let membersOf = $state<Group | undefined>();
	let bindingsOpen = $state(false);
	let bindingsOf = $state<Group | undefined>();
	let deleteOpen = $state(false);
	let deleting = $state<Group | undefined>();
	let busy = $state(false);

	const canBind = $derived(session.can('role:manage'));

	async function load() {
		try {
			const [list, people, services] = await Promise.all([
				call(api.GET('/groups')),
				call(api.GET('/users')).catch(() => [] as User[]),
				session.can('token:manage')
					? call(api.GET('/service-accounts')).catch(() => [] as User[])
					: ([] as User[])
			]);
			groups = list.sort((a, b) => a.name.localeCompare(b.name));
			candidates = [...people, ...services].sort((a, b) => a.username.localeCompare(b.username));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	function edit(g?: Group) {
		editing = g;
		editOpen = true;
	}

	function members(g: Group) {
		membersOf = g;
		membersOpen = true;
	}

	function showBindings(g: Group) {
		bindingsOf = g;
		bindingsOpen = true;
	}

	function askDelete(g: Group) {
		deleting = g;
		deleteOpen = true;
	}

	async function created(g?: Group) {
		await load();
		// A new group is empty: continue with its members.
		if (g) members(groups?.find((x) => x.id === g.id) ?? g);
	}

	function memberChange(g: Group) {
		groups = groups?.map((x) => (x.id === g.id ? g : x));
	}

	async function confirmDelete() {
		const g = deleting;
		if (!g) return;
		busy = true;
		try {
			await call(api.DELETE('/groups/{groupId}', { params: { path: { groupId: g.id } } }));
			toasts.success(m.group_deleted({ name: g.name }));
			deleteOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.group_delete_failed({ name: g.name }), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<p class="max-w-3xl text-sm text-ink-muted">{m.groups_intro()}</p>
		<button type="button" class="btn btn-primary" onclick={() => edit()}>
			<Plus class="size-4" aria-hidden="true" />{m.group_create()}
		</button>
	</div>

	{#if failure}<Notice kind="error" title={m.groups_load_failed()}>{failure}</Notice>{/if}

	<div class="card relative overflow-x-auto">
		{#if !groups}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[760px]">
				<caption class="sr-only">{m.groups_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.group_name()}</th>
						<th scope="col">{m.role_description()}</th>
						<th scope="col">{m.group_members()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each groups as g (g.id)}
						<tr>
							<td class="font-medium">{g.name}</td>
							<td class="max-w-md text-ink-muted">{g.description || '–'}</td>
							<td>
								<span class="font-semibold">{g.members.length}</span>
								{#if g.members.length}
									<span class="text-ink-muted">
										· {g.members
											.slice(0, 3)
											.map((x) => x.username)
											.join(', ')}{g.members.length > 3 ? ' …' : ''}
									</span>
								{/if}
							</td>
							<td class="text-right whitespace-nowrap">
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md"
									aria-label={m.group_members_title({ name: g.name })}
									title={m.group_members()}
									onclick={() => members(g)}
								>
									<UsersRound class="size-4" aria-hidden="true" />
								</button>
								{#if canBind}
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md"
										aria-label={m.bindings_of_title({ name: g.name })}
										title={m.access_tab_bindings()}
										onclick={() => showBindings(g)}
									>
										<ShieldCheck class="size-4" aria-hidden="true" />
									</button>
								{/if}
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md"
									aria-label={m.group_edit_title({ name: g.name })}
									onclick={() => edit(g)}
								>
									<Pencil class="size-4" aria-hidden="true" />
								</button>
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
									aria-label={m.group_delete_label({ name: g.name })}
									onclick={() => askDelete(g)}
								>
									<Trash2 class="size-4" aria-hidden="true" />
								</button>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="4" class="py-8 text-center text-ink-muted">{m.groups_empty()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</div>
</div>

<GroupDialog bind:open={editOpen} group={editing} ondone={created} />
<GroupMembersDialog
	bind:open={membersOpen}
	group={membersOf}
	{candidates}
	onchange={memberChange}
/>
<SubjectBindingsDialog
	bind:open={bindingsOpen}
	subject={bindingsOf ? { type: 'group', id: bindingsOf.id, name: bindingsOf.name } : undefined}
/>
<ConfirmDialog
	bind:open={deleteOpen}
	title={m.group_delete_title({ name: deleting?.name ?? '' })}
	description={m.group_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirmDelete}
/>
