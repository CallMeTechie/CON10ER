<script lang="ts">
	import {
		Check,
		Link2,
		Mail,
		MoreHorizontal,
		Pencil,
		Search,
		Send,
		ShieldCheck,
		ShieldOff,
		Trash2,
		TriangleAlert,
		UserPlus
	} from '@lucide/svelte';
	import { page } from '$app/state';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import IdentitiesDialog from './IdentitiesDialog.svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import ViewAsButton from './viewas/ViewAsButton.svelte';
	import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import SubjectBindingsDialog from './SubjectBindingsDialog.svelte';
	import UserAvatar from './UserAvatar.svelte';
	import UserDialog from './UserDialog.svelte';
	import { api, call, errorMessage, type User } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m, roleLabel } from '#lib/i18n.ts';
	import { daysLeft, loginState, needsEmailFix, userLabel } from '#lib/users.ts';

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
	let query = $state('');
	let roleFilter = $state('');
	let statusFilter = $state<'' | 'active' | 'invited' | 'disabled'>('');
	/** "Nur diese zeigen": accounts that cannot sign in with their address yet. */
	let onlyFix = $state(page.url.searchParams.get('fix') === '1');

	const toFix = $derived((users ?? []).filter((u) => needsEmailFix(u)));
	const missing = $derived(toFix.filter((u) => !u.email).length);
	const shared = $derived(toFix.filter((u) => u.email).length);
	const sharedAddress = $derived(toFix.find((u) => u.email)?.email ?? '');
	const invitesOpen = $derived((users ?? []).filter((u) => loginState(u) === 'invited').length);
	const roleNames = $derived([...new Set((users ?? []).map((u) => u.role))].sort());

	function statusOf(u: User): 'active' | 'invited' | 'disabled' {
		if (u.disabled) return 'disabled';
		const s = loginState(u);
		return s === 'invited' || s === 'invite_expired' ? 'invited' : 'active';
	}

	const shown = $derived(
		(users ?? []).filter((u) => {
			if (onlyFix && !needsEmailFix(u)) return false;
			if (roleFilter && u.role !== roleFilter) return false;
			if (statusFilter && statusOf(u) !== statusFilter) return false;
			const q = query.trim().toLowerCase();
			if (!q) return true;
			return [u.displayName, u.email, u.loginName, u.username].some((v) =>
				v?.toLowerCase().includes(q)
			);
		})
	);

	async function resendInvite(u: User) {
		try {
			await call(api.POST('/users/{userId}/invitation', { params: { path: { userId: u.id } } }));
			toasts.success(m.email_users_invite_resent({ email: u.email ?? '' }));
			await load();
		} catch (err) {
			toasts.error(m.email_users_invite_resend_failed(), errorMessage(err));
		}
	}

	const canBind = $derived(session.can('role:manage'));

	// "Ansicht übernehmen" is an operator tool (orange, 0.6.0).
	const canViewAs = $derived(isPlatformAdmin() && session.can('support:viewas'));

	function moreActions(u: User, self: boolean): MenuEntry[] {
		const st = loginState(u);
		return [
			...(st === 'invited' || st === 'invite_expired'
				? [{ label: m.email_users_resend(), icon: Send, onselect: () => resendInvite(u) }]
				: []),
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
			toasts.success(m.users_reset_mfa_done({ name: userLabel(u) }));
			resetOpen = false;
		} catch (err) {
			toasts.error(m.users_reset_mfa_failed({ name: userLabel(u) }), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function load() {
		try {
			users = (await call(api.GET('/users'))).sort((a, b) =>
				(a.displayName || userLabel(a)).localeCompare(b.displayName || userLabel(b))
			);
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
			toasts.success(m.users_deleted({ name: userLabel(deleting) }));
			deleteOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.users_delete_failed({ name: userLabel(deleting) }), errorMessage(err));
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

	{#if toFix.length}
		<div
			class="flex flex-wrap items-center gap-3 rounded-lg border border-status-warning/50 bg-chip-warn px-4 py-3 text-sm"
			role="status"
		>
			<TriangleAlert class="size-4 shrink-0 text-warning-ink" aria-hidden="true" />
			<p class="min-w-0 flex-1">
				<b>{m.email_users_banner_title({ count: toFix.length })}</b>
				{m.email_users_banner_text({ missing, shared, address: sharedAddress })}
			</p>
			<button type="button" class="btn btn-secondary btn-sm" onclick={() => (onlyFix = !onlyFix)}>
				{onlyFix ? m.email_users_show_all() : m.email_users_only_these()}
			</button>
		</div>
	{/if}

	<div class="flex flex-wrap items-center gap-3">
		<label class="relative min-w-60 flex-1 sm:max-w-sm">
			<span class="sr-only">{m.email_users_search()}</span>
			<Search
				class="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-faint"
				aria-hidden="true"
			/>
			<input
				class="input w-full pl-9"
				type="search"
				placeholder={m.email_users_search()}
				bind:value={query}
			/>
		</label>
		<label class="flex items-center gap-2 text-sm">
			{m.field_role()}:
			<select class="input w-auto" bind:value={roleFilter}>
				<option value="">{m.email_users_all()}</option>
				{#each roleNames as r (r)}<option value={r}>{roleLabel(r)}</option>{/each}
			</select>
		</label>
		<label class="flex items-center gap-2 text-sm">
			{m.users_col_status()}:
			<select class="input w-auto" bind:value={statusFilter}>
				<option value="">{m.email_users_all()}</option>
				<option value="active">{m.users_status_active()}</option>
				<option value="invited">{m.email_users_status_invited()}</option>
				<option value="disabled">{m.users_status_disabled()}</option>
			</select>
		</label>
		<p class="ml-auto text-sm text-ink-muted">
			{m.email_users_count({
				count: users?.length ?? 0
			})}{#if invitesOpen}{' · '}{m.email_users_invites_open({ count: invitesOpen })}{/if}
		</p>
	</div>

	<div class="card relative overflow-x-auto">
		{#if !users}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[960px]">
				<caption class="sr-only">{m.users_table_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.email_users_col_name()}</th>
						<th scope="col">{m.email_users_col_login()}</th>
						<th scope="col">{m.field_role()}</th>
						<th scope="col">{m.users_col_status()}</th>
						<th scope="col">{m.users_col_last_login()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each shown as u (u.id)}
						{@const self = u.id === session.user?.id}
						{@const st = loginState(u)}
						{@const status = statusOf(u)}
						<tr class={st === 'missing' || st === 'shared' ? 'bg-chip-warn/40' : ''}>
							<td>
								<span class="flex items-center gap-3">
									<UserAvatar user={u} size="sm" />
									<span class="min-w-0">
										<a
											href="/settings/tenant/users?tab=users&user={encodeURIComponent(u.id)}"
											class="font-medium whitespace-nowrap hover:underline"
										>
											{u.displayName || userLabel(u)}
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
									</span>
								</span>
							</td>
							<td>
								{#if st === 'missing'}
									<span class="flex items-center gap-2">
										<StatusChip small tone="warn" label={m.email_users_missing()} />
										<button
											type="button"
											class="text-sm font-semibold text-brand-blue hover:underline"
											onclick={() => edit(u)}
										>
											{m.email_users_add()}
										</button>
									</span>
									<span class="block text-xs text-ink-muted">
										{m.email_users_signs_in_with()} <code>{u.loginName || u.username}</code>
									</span>
								{:else}
									<span class="block truncate">{u.email}</span>
									<span class="flex items-center gap-1 text-xs">
										{#if st === 'confirmed'}
											<Check class="size-3.5 text-success-ink" aria-hidden="true" />
											<span class="text-success-ink">{m.email_users_confirmed()}</span>
										{:else if st === 'invited'}
											<Mail class="size-3.5 text-brand-blue" aria-hidden="true" />
											<span class="text-brand-blue">
												{m.email_users_invite_open({ days: daysLeft(u.inviteExpiresAt ?? '') })}
											</span>
										{:else if st === 'invite_expired'}
											<Mail class="size-3.5 text-warning-ink" aria-hidden="true" />
											<span class="text-warning-ink">{m.email_users_invite_expired()}</span>
											·
											<button
												type="button"
												class="font-semibold text-brand-blue hover:underline"
												onclick={() => resendInvite(u)}
											>
												{m.email_users_resend()}
											</button>
										{:else if st === 'shared'}
											<TriangleAlert class="size-3.5 text-warning-ink" aria-hidden="true" />
											<span class="text-warning-ink">
												{m.email_users_shared()} · {m.email_users_with()}
												<code>{u.loginName || u.username}</code>
											</span>
											·
											<button
												type="button"
												class="font-semibold text-brand-blue hover:underline"
												onclick={() => edit(u)}
											>
												{m.email_users_change()}
											</button>
										{:else if st === 'unverified'}
											<span class="text-warning-ink">{m.prof_email_unverified()}</span>
										{:else if st === 'external'}
											<span class="text-ink-muted">{m.idp_badge_external()}</span>
										{/if}
									</span>
								{/if}
							</td>
							<td>{roleLabel(u.role)}</td>
							<td>
								<StatusChip
									small
									tone={status === 'disabled' ? 'neutral' : status === 'invited' ? 'info' : 'ok'}
									label={status === 'disabled'
										? m.users_status_disabled()
										: status === 'invited'
											? m.email_users_status_invited()
											: m.users_status_active()}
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
									aria-label={m.users_edit_label({ name: userLabel(u) })}
									onclick={() => edit(u)}
								>
									<Pencil class="size-4" aria-hidden="true" />
								</button>
								<Menu
									label={m.users_more_actions({ name: userLabel(u) })}
									items={moreActions(u, self)}
									triggerClass="btn-ghost inline-grid size-8 place-items-center rounded-md align-middle"
								>
									{#snippet trigger()}<MoreHorizontal class="size-4" aria-hidden="true" />{/snippet}
								</Menu>
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink disabled:opacity-40"
									aria-label={m.users_delete_label({ name: userLabel(u) })}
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
		? { type: 'user', id: bindingsOf.id, name: userLabel(bindingsOf), role: bindingsOf.role }
		: undefined}
/>

<ConfirmDialog
	bind:open={resetOpen}
	title={m.users_reset_mfa_title({ name: resetting ? userLabel(resetting) : '' })}
	description={m.users_reset_mfa_description()}
	confirmLabel={m.users_reset_mfa_confirm()}
	danger
	{busy}
	onconfirm={confirmReset}
/>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.users_delete_title({ name: deleting ? userLabel(deleting) : '' })}
	description={m.users_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirmDelete}
/>
