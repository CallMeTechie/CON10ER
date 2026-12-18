<script lang="ts">
	import {
		Link2,
		MoreHorizontal,
		Pencil,
		ShieldCheck,
		ShieldOff,
		Trash2,
		UserPlus
	} from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import IdentitiesDialog from './IdentitiesDialog.svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import ViewAsButton from './viewas/ViewAsButton.svelte';
	import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import SubjectBindingsDialog from './SubjectBindingsDialog.svelte';
	import UserDialog from './UserDialog.svelte';
	import { api, call, errorMessage, type User } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m, roleLabel } from '#lib/i18n.ts';

	let users = $state<User[] | undefined>();
	let failure = $state('');
	let dialogOpen = $state(false);
	let editing = $state<User | undefined>();
	let deleteOpen = $state(false);
	let deleting = $state<User | undefined>();
	let busy = $state(false);
	let bindingsOpen = $state(false);
	let bindingsOf = $state<User | undefined>();
	let resetOpen = $state(false);
	let resetting = $state<User | undefined>();
	let identitiesOpen = $state(false);
	let identitiesOf = $state<User | undefined>();

	const canBind = $derived(session.can('role:manage'));

	// "Ansicht übernehmen" is an operator tool (orange, 0.6.0).
	const canViewAs = $derived(isPlatformAdmin() && session.can('support:viewas'));

	function moreActions(u: User, self: boolean): MenuEntry[] {
		return [
			...(canBind
				? [
						{
							label: m.users_roles_action(),
							icon: ShieldCheck,
							onselect: () => {
								bindingsOf = u;
								bindingsOpen = true;
							}
						}
					]
				: []),
			{
				label: m.idp_identities_action(),
				icon: Link2,
				onselect: () => {
					identitiesOf = u;
					identitiesOpen = true;
				}
			},
			{
				label: m.users_reset_mfa(),
				icon: ShieldOff,
				danger: true,
				disabled: self,
				hint: self ? m.users_reset_mfa_self() : undefined,
				onselect: () => {
					resetting = u;
					resetOpen = true;
				}
			}
		];
	}

	async function confirmReset() {
		const u = resetting;
		if (!u) return;
		busy = true;
		try {
			await call(
				api.PATCH('/users/{userId}', {
					params: { path: { userId: u.id } },
					body: { resetMfa: true }
				})
			);
			toasts.success(m.users_reset_mfa_done({ name: u.username }));
			resetOpen = false;
		} catch (err) {
			toasts.error(m.users_reset_mfa_failed({ name: u.username }), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function load() {
		try {
			users = (await call(api.GET('/users'))).sort((a, b) => a.username.localeCompare(b.username));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	function create() {
		editing = undefined;
		dialogOpen = true;
	}

	function edit(u: User) {
		editing = u;
		dialogOpen = true;
	}

	function askDelete(u: User) {
		deleting = u;
		deleteOpen = true;
	}

	async function confirmDelete() {
		if (!deleting) return;
		busy = true;
		try {
			await call(api.DELETE('/users/{userId}', { params: { path: { userId: deleting.id } } }));
			toasts.success(m.users_deleted({ name: deleting.username }));
			deleteOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.users_delete_failed({ name: deleting.username }), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<p class="text-sm text-ink-muted">{m.users_intro()}</p>
		<button type="button" class="btn btn-primary" onclick={create}>
			<UserPlus class="size-4" aria-hidden="true" />{m.users_create()}
		</button>
	</div>

	{#if failure}<Notice kind="error" title={m.users_load_failed()}>{failure}</Notice>{/if}

	<div class="card overflow-x-auto">
		{#if !users}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[960px]">
				<caption class="sr-only">{m.users_table_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.field_username()}</th>
						<th scope="col">{m.field_display_name()}</th>
						<th scope="col">{m.prof_field_email()}</th>
						<th scope="col">{m.field_role()}</th>
						<th scope="col">{m.users_col_status()}</th>
						<th scope="col">{m.users_col_last_login()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each users as u (u.id)}
						{@const self = u.id === session.user?.id}
						<tr>
							<td class="font-medium">
								<a
									href="/settings/tenant/users?tab=users&user={encodeURIComponent(u.id)}"
									class="hover:underline"
								>
									{u.username}
								</a>
								{#if self}<span class="ml-1 text-xs text-ink-faint">{m.users_you()}</span>{/if}
								{#if u.authSource === 'external'}
									<span class="ml-1">
										<StatusChip small tone="info" label={m.idp_badge_external()} />
									</span>
								{/if}
								{#if u.identities?.length}
									<span class="block text-xs font-normal text-ink-faint">
										{m.idp_users_linked({
											providers: u.identities.map((i) => i.providerName).join(', ')
										})}
									</span>
								{/if}
							</td>
							<td>{u.displayName || '–'}</td>
							<td>
								{#if u.email}
									<span class="flex items-center gap-1.5">
										<span class="truncate">{u.email}</span>
										{#if !u.emailVerified}
											<StatusChip small tone="warn" label={m.prof_email_unverified()} />
										{/if}
									</span>
								{:else}
									<span class="text-ink-faint">–</span>
								{/if}
							</td>
							<td>{roleLabel(u.role)}</td>
							<td>
								<StatusChip
									small
									tone={u.disabled ? 'neutral' : 'ok'}
									label={u.disabled ? m.users_status_disabled() : m.users_status_active()}
								/>
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								{#if u.lastLoginAt}
									<time datetime={u.lastLoginAt} title={formatDateTime(u.lastLoginAt)}>
										{formatRelative(u.lastLoginAt)}
									</time>
								{:else}
									{m.users_never()}
								{/if}
							</td>
							<td class="text-right whitespace-nowrap">
								{#if canViewAs && !self && !u.disabled && u.kind === 'user'}
									{@const tid = u.tenantId || meTenant()?.activeId || 'default'}
									<span class="mr-1 inline-block align-middle">
										<ViewAsButton
											tenantId={tid}
											tenantName={meTenant()?.tenants?.find((x) => x.id === tid)?.name ?? ''}
											userId={u.id}
										/>
									</span>
								{/if}
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md"
									aria-label={m.users_edit_label({ name: u.username })}
									onclick={() => edit(u)}
								>
									<Pencil class="size-4" aria-hidden="true" />
								</button>
								<Menu
									label={m.users_more_actions({ name: u.username })}
									items={moreActions(u, self)}
									triggerClass="btn-ghost inline-grid size-8 place-items-center rounded-md align-middle"
								>
									{#snippet trigger()}<MoreHorizontal class="size-4" aria-hidden="true" />{/snippet}
								</Menu>
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink disabled:opacity-40"
									aria-label={m.users_delete_label({ name: u.username })}
									title={self ? m.users_cannot_delete_self() : undefined}
									disabled={self}
									onclick={() => askDelete(u)}
								>
									<Trash2 class="size-4" aria-hidden="true" />
								</button>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</div>
</div>

<UserDialog bind:open={dialogOpen} user={editing} onsaved={load} />

<IdentitiesDialog bind:open={identitiesOpen} user={identitiesOf} onchange={load} />

<SubjectBindingsDialog
	bind:open={bindingsOpen}
	subject={bindingsOf
		? { type: 'user', id: bindingsOf.id, name: bindingsOf.username, role: bindingsOf.role }
		: undefined}
/>

<ConfirmDialog
	bind:open={resetOpen}
	title={m.users_reset_mfa_title({ name: resetting?.username ?? '' })}
	description={m.users_reset_mfa_description()}
	confirmLabel={m.users_reset_mfa_confirm()}
	danger
	{busy}
	onconfirm={confirmReset}
/>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.users_delete_title({ name: deleting?.username ?? '' })}
	description={m.users_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirmDelete}
/>
