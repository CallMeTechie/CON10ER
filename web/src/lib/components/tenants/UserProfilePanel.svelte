<script lang="ts">
	import { userLabel } from '#lib/users.ts';
	import { ChevronRight } from '@lucide/svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import Toggle from '../Toggle.svelte';
	import LiveHelp from './LiveHelp.svelte';
	import { api, call, errorMessage, type Group, type User } from '#lib/api/client.ts';
	import { m, roleLabel } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import {
		meTenant,
		tenantInitials,
		type ApprovalRuleList,
		type UserApprovalDecision
	} from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * Benutzerprofil (ProfileFourEyes): who the person is and whether they may grant
	 * four-eyes approvals. Only administrators (approval:manage) set the flag.
	 */
	let { userId, name = $bindable('') }: { userId: string; name?: string } = $props();

	let user = $state<User | undefined>();
	let groups = $state<Group[]>([]);
	let rules = $state<ApprovalRuleList | undefined>();
	let decisions = $state<UserApprovalDecision[]>([]);
	let failure = $state('');
	let busy = $state(false);
	const canSet = $derived(session.can('approval:manage'));
	const tenantName = $derived(rules?.tenantName || meTenant()?.activeName || '');

	async function load() {
		try {
			user = await call(api.GET('/users/{userId}', { params: { path: { userId } } }));
			const all = await call(api.GET('/groups'));
			groups = all.filter((g) => g.members.some((x) => x.userId === userId));
			rules = await call(api.GET('/approval-rules'));
			decisions = await call(
				api.GET('/users/{userId}/approvals', { params: { path: { userId } } })
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		if (userId) void load();
	});

	async function setFlag(on: boolean) {
		if (!user) return;
		busy = true;
		try {
			user = await call(
				api.PATCH('/users/{userId}', {
					params: { path: { userId: user.id } },
					body: { canApprove: on }
				})
			);
			toasts.success(
				on
					? m.fe_flag_on({ name: user.displayName || user.username })
					: m.fe_flag_off({ name: user.displayName || user.username })
			);
			rules = await call(api.GET('/approval-rules'));
		} catch (err) {
			toasts.error(m.fe_flag_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	$effect(() => {
		name = user ? user.displayName || user.username : '';
	});
	const first = $derived(name.split(' ')[0] ?? name);
	const day = (v: string) =>
		new Intl.DateTimeFormat('de-DE', { day: '2-digit', month: '2-digit' }).format(new Date(v));
</script>

{#if failure}
	<Notice kind="error" title={m.fe_profile_failed()}>{failure}</Notice>
{:else if !user}
	<Spinner label={m.common_loading()} />
{:else}
	<nav
		aria-label={m.fe_crumb_label()}
		class="mb-1 flex items-center gap-1 text-[13px] text-ink-muted"
	>
		<a href="/settings/tenant/users?tab=users" class="hover:underline">{m.settings_tab_users()}</a>
		<ChevronRight class="size-3.5" aria-hidden="true" />
		<b class="text-ink">{name}</b>
	</nav>
	<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
		<div class="flex min-w-0 flex-col gap-4">
			<section class="card flex flex-col gap-4 px-5 py-5">
				<div class="flex items-center gap-3.5">
					<span
						class="grid size-[52px] shrink-0 place-items-center rounded-full bg-brand-blue font-bold text-white"
						aria-hidden="true"
					>
						{tenantInitials(name)}
					</span>
					<div class="min-w-0 flex-1">
						<b class="font-display text-xl">{name}</b>
						<div class="text-[13px] text-ink-muted">
							{userLabel(user)}{tenantName ? ' · ' + m.fe_tenant_of({ name: tenantName }) : ''}
						</div>
						{#if user.email}
							<div class="text-[13px] text-ink-muted">
								{user.email}{user.emailVerified ? '' : ' · ' + m.prof_email_unverified()}
							</div>
						{/if}
					</div>
					<span
						class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] uppercase {user.disabled
							? 'bg-chip-neutral text-ink-muted'
							: 'bg-chip-ok text-success-ink'}"
					>
						<span
							class="size-1.5 rounded-full {user.disabled ? 'bg-dot-neutral' : 'bg-dot-ok'}"
							aria-hidden="true"
						></span>
						{user.disabled ? m.users_status_disabled() : m.users_status_active()}
					</span>
				</div>
				<div
					class="grid grid-cols-[180px_1fr] gap-x-4 gap-y-2 rounded-lg border border-line bg-[#fafbfd] px-4 py-3 text-[13px]"
				>
					<span class="text-ink-muted">{m.field_role()}</span>
					<span>{roleLabel(user.role)} ({m.ten_label()})</span>
					<span class="text-ink-muted">{m.fe_signin()}</span>
					<span>
						{user.authSource === 'external'
							? (user.identities ?? []).map((i) => i.providerName).join(', ') ||
								m.fe_signin_external()
							: m.fe_signin_local()}
					</span>
					<span class="text-ink-muted">{m.fe_groups()}</span>
					<span>{groups.map((g) => g.name).join(', ') || '–'}</span>
				</div>
			</section>

			<section class="card flex flex-col gap-3 px-5 py-[18px]">
				<div class="flex items-center justify-between gap-3">
					<h2 class="font-display text-base font-bold">{m.fe_profile_title()}</h2>
					<span
						class="rounded bg-[#eef2ff] px-1.5 py-0.5 text-[10.5px] font-bold tracking-[.05em] text-[#3730a3]"
					>
						PRO
					</span>
				</div>
				<div
					class="flex gap-3.5 rounded-xl px-4 py-3.5 {user.canApprove
						? 'border-2 border-brand-blue'
						: 'border border-line'}"
				>
					<div class="pt-0.5">
						<Toggle
							checked={!!user.canApprove}
							label={m.fe_flag()}
							disabled={!canSet || busy || (!rules?.licensed && !user.canApprove)}
							onchange={setFlag}
						/>
					</div>
					<span class="flex flex-col gap-1">
						<b class="text-[14px]">{m.fe_flag()}</b>
						<span class="text-[13px] leading-[1.55] text-ink-muted">
							{m.fe_flag_text({ name: first })}
						</span>
					</span>
				</div>
				<span class="text-xs text-ink-muted">{m.fe_flag_note({ tenant: tenantName })}</span>
				<div class="flex flex-col gap-1 border-t border-line-soft pt-3 text-[13px]">
					<b>{m.fe_approvers_here()}</b>
					<span>
						{(rules?.approvers ?? [])
							.map(
								(a) => (a.displayName || a.username) + (a.admin ? ` (${m.ten_tenant_admin()})` : '')
							)
							.join(' · ') || m.fe_approvers_none()}
					</span>
					<a href="/approvals?view=rules" class="font-semibold text-brand-blue">
						{m.fe_to_rules()}
					</a>
				</div>
			</section>

			<section class="card flex flex-col gap-2 px-5 py-[18px]">
				<h2 class="font-display text-base font-bold">{m.fe_last({ name: first })}</h2>
				{#if decisions.length === 0}<p class="text-[13px] text-ink-muted">
						{m.fe_last_none()}
					</p>{/if}
				{#each decisions as d (d.approvalId + d.at)}
					<div class="flex flex-wrap justify-between gap-2 py-1 text-[13px]">
						<span>
							{d.title} ·
							{d.actorKind === 'assistant'
								? m.fe_request_ai()
								: m.fe_request_by({ name: d.requestedBy })}
						</span>
						<span
							class="font-semibold {d.decision === 'approve'
								? 'text-success-ink'
								: 'text-danger-ink'}"
						>
							{d.decision === 'approve' ? m.fe_approved() : m.fe_rejected()} · {day(d.at)}
						</span>
					</div>
				{/each}
			</section>
		</div>

		<LiveHelp
			text={m.fe_profile_help()}
			bullets={[m.fe_profile_help_b1(), m.fe_profile_help_b2()]}
			handbook="zugriff/vier-augen"
			handbookLabel={m.fe_help_link()}
		/>
	</div>
{/if}
