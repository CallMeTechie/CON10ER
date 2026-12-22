<script lang="ts">
	import { KeyRound, Pencil, Plus, ShieldCheck, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import ServiceAccountDialog from './ServiceAccountDialog.svelte';
	import ServiceAccountTokensDialog from './ServiceAccountTokensDialog.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import SubjectBindingsDialog from './SubjectBindingsDialog.svelte';
	import { api, call, errorMessage, type User } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m, roleLabel } from '#lib/i18n.ts';

	let accounts = $state<User[] | undefined>();
	let failure = $state('');
	let editOpen = $state(false);
	let editing = $state<User | undefined>();
	let tokensOpen = $state(false);
	let tokensOf = $state<User | undefined>();
	let tokensCreate = $state(false);
	let bindingsOpen = $state(false);
	let bindingsOf = $state<User | undefined>();
	let deleteOpen = $state(false);
	let deleting = $state<User | undefined>();
	let busy = $state(false);

	const canBind = $derived(session.can('role:manage'));

	async function load() {
		try {
			accounts = (await call(api.GET('/service-accounts'))).sort((a, b) =>
				a.username.localeCompare(b.username)
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	function edit(a?: User) {
		editing = a;
		editOpen = true;
	}

	function tokens(a: User, create = false) {
		tokensOf = a;
		tokensCreate = create;
		tokensOpen = true;
	}

	async function saved(created?: User) {
		await load();
		// A new account has no token yet: offer one right away.
		if (created) tokens(created, true);
	}

	function askDelete(a: User) {
		deleting = a;
		deleteOpen = true;
	}

	async function confirmDelete() {
		const a = deleting;
		if (!a) return;
		busy = true;
		try {
			await call(api.DELETE('/service-accounts/{userId}', { params: { path: { userId: a.id } } }));
			toasts.success(m.sa_deleted({ name: a.username }));
			deleteOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.sa_delete_failed({ name: a.username }), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<p class="max-w-3xl text-sm text-ink-muted">{m.sa_intro()}</p>
		<button type="button" class="btn btn-primary" onclick={() => edit()}>
			<Plus class="size-4" aria-hidden="true" />{m.sa_create()}
		</button>
	</div>

	{#if failure}<Notice kind="error" title={m.sa_load_failed()}>{failure}</Notice>{/if}

	<div class="card relative overflow-x-auto">
		{#if !accounts}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[760px]">
				<caption class="sr-only">{m.sa_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.sa_name()}</th>
						<th scope="col">{m.field_display_name()}</th>
						<th scope="col">{m.field_role()}</th>
						<th scope="col">{m.users_col_status()}</th>
						<th scope="col">{m.token_col_created()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each accounts as a (a.id)}
						<tr>
							<td class="font-medium">{a.username}</td>
							<td>{a.displayName || '–'}</td>
							<td>{roleLabel(a.role)}</td>
							<td>
								<StatusChip
									small
									tone={a.disabled ? 'neutral' : 'ok'}
									label={a.disabled ? m.users_status_disabled() : m.users_status_active()}
								/>
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={a.createdAt} title={formatDateTime(a.createdAt)}>
									{formatRelative(a.createdAt)}
								</time>
							</td>
							<td class="text-right whitespace-nowrap">
								<button
									type="button"
									class="btn btn-secondary btn-sm mr-1"
									aria-label={m.sa_tokens_title({ name: a.username })}
									onclick={() => tokens(a)}
								>
									<KeyRound class="size-3.5" aria-hidden="true" />{m.sa_tokens()}
								</button>
								{#if canBind}
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md"
										aria-label={m.bindings_of_title({ name: a.username })}
										title={m.access_tab_bindings()}
										onclick={() => {
											bindingsOf = a;
											bindingsOpen = true;
										}}
									>
										<ShieldCheck class="size-4" aria-hidden="true" />
									</button>
								{/if}
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md"
									aria-label={m.sa_edit_title({ name: a.username })}
									onclick={() => edit(a)}
								>
									<Pencil class="size-4" aria-hidden="true" />
								</button>
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
									aria-label={m.sa_delete_label({ name: a.username })}
									onclick={() => askDelete(a)}
								>
									<Trash2 class="size-4" aria-hidden="true" />
								</button>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="6" class="py-8 text-center text-ink-muted">{m.sa_empty()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</div>
</div>

<ServiceAccountDialog bind:open={editOpen} account={editing} ondone={saved} />
<ServiceAccountTokensDialog bind:open={tokensOpen} account={tokensOf} create={tokensCreate} />
<SubjectBindingsDialog
	bind:open={bindingsOpen}
	subject={bindingsOf
		? { type: 'user', id: bindingsOf.id, name: bindingsOf.username, role: bindingsOf.role }
		: undefined}
/>
<ConfirmDialog
	bind:open={deleteOpen}
	title={m.sa_delete_title({ name: deleting?.username ?? '' })}
	description={m.sa_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirmDelete}
/>
