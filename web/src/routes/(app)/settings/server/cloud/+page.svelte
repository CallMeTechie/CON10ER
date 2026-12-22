<script lang="ts">
	import {
		Check,
		ChevronDown,
		Ellipsis,
		ExternalLink,
		Eye,
		Info,
		Lock,
		LockOpen,
		Mail,
		SlidersHorizontal
	} from '@lucide/svelte';
	import CloudLimitsDialog from '#lib/components/cloud/CloudLimitsDialog.svelte';
	import ShopLinkCard from '#lib/components/cloud/ShopLinkCard.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import TenantBadge from '#lib/components/tenants/TenantBadge.svelte';
	import ViewAsDialog from '#lib/components/viewas/ViewAsDialog.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		CLOUD_PLANS,
		customers,
		planShort,
		STATE_TONE,
		stateLabel,
		type CloudPlan,
		type CloudShopLink,
		type CloudState,
		type CloudTenant
	} from '#lib/cloud.svelte.ts';
	import { formatDate, formatNumber, m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// Cloud-Kunden (B6): the tenants the shop created for CON10ER Cloud subscriptions.
	useBreadcrumbs(() => [{ label: m.cloud_op_title() }]);

	let list = $state<CloudTenant[] | undefined>();
	let failure = $state('');
	let link = $state<CloudShopLink | undefined>();
	let linkFailure = $state('');

	async function load() {
		try {
			list = await call(api.GET('/cloud/tenants'));
			customers.set(list);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	async function loadLink() {
		try {
			link = await call(api.GET('/cloud/shop-link'));
			linkFailure = '';
		} catch (err) {
			linkFailure = errorMessage(err);
		}
	}
	usePolling(async () => {
		await Promise.all([load(), loadLink()]);
	}, 30_000);

	const tenants = $derived((list ?? []).filter((t) => t.state !== 'deleted'));
	const inState = (s: CloudState) => tenants.filter((t) => t.state === s);
	const DAY = 86_400_000;
	const days = (at: string) => Math.max(0, Math.floor((Date.now() - new Date(at).getTime()) / DAY));

	const trials = $derived(inState('trial'));
	const trialSub = $derived.by(() => {
		const ends = trials
			.map((t) => (t.trialEndsAt ? new Date(t.trialEndsAt).getTime() : NaN))
			.filter((x) => !Number.isNaN(x));
		if (!ends.length) return m.cloud_op_none();
		const over = ends.filter((x) => x < Date.now()).length;
		if (over) return m.cloud_op_k_trial_over({ count: over });
		const left = Math.ceil((Math.min(...ends) - Date.now()) / DAY);
		const same = ends.filter((x) => Math.ceil((x - Date.now()) / DAY) === left).length;
		return m.cloud_op_k_trial_sub({ count: same, days: left });
	});
	const due = $derived(inState('past_due'));
	const dueSub = $derived.by(() => {
		if (!due.length) return m.cloud_op_none();
		const d = Math.max(...due.map((t) => days(t.stateSince)));
		return d ? m.cloud_op_k_since_days({ days: d }) : m.cloud_op_k_since_today();
	});
	const ended = $derived(inState('read_only'));
	const endedSub = $derived.by(() => {
		const until = ended
			.map((t) => t.readOnlyUntil ?? t.deleteAt)
			.filter((x): x is string => !!x)
			.sort();
		return until[0] ? m.cloud_op_k_ended_sub({ date: formatDate(until[0]) }) : m.cloud_op_none();
	});
	const stacks = $derived(tenants.reduce((n, t) => n + t.usage.stacks, 0));

	// Filters
	let query = $state('');
	let stateFilter = $state<CloudState | ''>('');
	let planFilter = $state<CloudPlan | ''>('');
	const STATES: CloudState[] = ['active', 'trial', 'past_due', 'suspended', 'read_only'];
	const shown = $derived(
		tenants.filter((t) => {
			const q = query.trim().toLowerCase();
			return (
				(!q || [t.name, t.slug, t.admin.email].some((x) => x.toLowerCase().includes(q))) &&
				(!stateFilter || t.state === stateFilter) &&
				(!planFilter || t.plan === planFilter)
			);
		})
	);
	const stateItems = $derived<MenuEntry[]>(
		(['', ...STATES] as const).map((s) => ({
			label: s ? stateLabel(s) : m.cloud_op_f_all(),
			icon: stateFilter === s ? Check : undefined,
			onselect: () => (stateFilter = s)
		}))
	);
	const planItems = $derived<MenuEntry[]>(
		(['', ...CLOUD_PLANS] as const).map((p) => ({
			label: p ? planShort(p) : m.cloud_op_f_all(),
			icon: planFilter === p ? Check : undefined,
			onselect: () => (planFilter = p)
		}))
	);

	/** What is special about a customer, after the short name. */
	function note(t: CloudTenant): string {
		if (t.state === 'read_only' && (t.readOnlyUntil ?? t.deleteAt))
			return m.cloud_op_note_ro({ date: formatDate(t.readOnlyUntil ?? t.deleteAt) });
		if (t.storageFull) return m.cloud_op_note_storage();
		if (t.limitsOverridden) {
			const plan = t.planLimits;
			const n = (v: number) => (v < 0 ? m.cloud_unlimited() : String(v));
			return t.limits.stacks !== plan.stacks
				? m.cloud_op_note_limit({ stacks: n(t.limits.stacks), plan: n(plan.stacks) })
				: m.cloud_op_note_limit_users({ users: n(t.limits.users) });
		}
		if (t.admin.inviteStatus === 'sent') return m.cloud_op_note_invite();
		if (t.admin.inviteStatus === 'expired') return m.cloud_op_note_invite_expired();
		return '';
	}

	// Actions
	let target = $state<CloudTenant | undefined>();
	let viewOpen = $state(false);
	let limitsOpen = $state(false);
	let lockOpen = $state(false);
	let busy = $state(false);
	const canView = $derived(session.can('support:viewas'));

	function openView(t: CloudTenant) {
		target = t;
		viewOpen = true;
	}

	/** Back to what the subscription said before: cancelled, trial or active. */
	function unlockedState(t: CloudTenant): CloudState {
		if (t.deleteAt) return 'read_only';
		if (t.trialEndsAt && new Date(t.trialEndsAt).getTime() > Date.now()) return 'trial';
		return 'active';
	}

	async function setState(t: CloudTenant, state: CloudState) {
		busy = true;
		try {
			await call(
				api.PATCH('/cloud/tenants/{tenantId}', {
					params: { path: { tenantId: t.tenantId } },
					body: { state }
				})
			);
			toasts.success(
				state === 'suspended'
					? m.cloud_op_locked({ name: t.name })
					: m.cloud_op_unlocked({ name: t.name })
			);
			lockOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.cloud_op_action_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function invite(t: CloudTenant) {
		try {
			await call(
				api.POST('/cloud/tenants/{tenantId}/invitation', {
					params: { path: { tenantId: t.tenantId } }
				})
			);
			toasts.success(m.cloud_op_a_invited({ email: t.admin.email }));
			await load();
		} catch (err) {
			toasts.error(m.cloud_op_action_failed(), errorMessage(err));
		}
	}

	function actions(t: CloudTenant): MenuEntry[] {
		const out: MenuEntry[] = [];
		if (canView)
			out.push({
				label: m.cloud_op_a_view(),
				sub: m.cloud_op_a_view_sub(),
				icon: Eye,
				onselect: () => openView(t)
			});
		out.push({
			label: m.cloud_op_a_limits(),
			sub: m.cloud_op_a_limits_sub(),
			icon: SlidersHorizontal,
			onselect: () => {
				target = t;
				limitsOpen = true;
			}
		});
		if (t.admin.inviteStatus !== 'accepted')
			out.push({ label: m.cloud_op_a_invite(), icon: Mail, onselect: () => void invite(t) });
		if (link)
			out.push({
				label: m.cloud_op_a_shop(),
				icon: ExternalLink,
				href: link.shopAdminUrl,
				external: true
			});
		out.push('separator');
		if (t.state === 'suspended')
			out.push({
				label: m.cloud_op_a_unlock(),
				sub: m.cloud_op_a_unlock_sub(),
				icon: LockOpen,
				onselect: () => void setState(t, unlockedState(t))
			});
		else
			out.push({
				label: m.cloud_op_a_lock(),
				sub: m.cloud_op_a_lock_sub(),
				icon: Lock,
				danger: true,
				onselect: () => {
					target = t;
					lockOpen = true;
				}
			});
		return out;
	}

	const dropClass =
		'inline-flex h-[38px] items-center gap-2 rounded-lg border border-line bg-card px-3 text-[13px] font-medium hover:border-line-strong';
</script>

<svelte:head><title>{m.cloud_op_title()} · CON10ER</title></svelte:head>

{#snippet kpi(label: string, value: number, sub: string, color: string)}
	<div class="card flex flex-col gap-1 px-3.5 py-3">
		<span class="text-xs font-semibold text-ink-muted">{label}</span>
		<span class="font-display text-[22px] leading-tight font-bold {color}">
			{formatNumber(value)}
		</span>
		<span class="text-xs text-ink-faint">{sub}</span>
	</div>
{/snippet}

<div class="flex flex-col gap-4">
	<div class="flex items-start justify-between gap-4 max-sm:flex-col">
		<div class="min-w-0">
			<h1 class="font-display text-[28px] leading-tight font-bold">{m.cloud_op_title()}</h1>
			<p class="mt-1.5 text-sm text-ink-muted">{m.cloud_op_text()}</p>
		</div>
		{#if link}
			<a class="btn btn-secondary shrink-0" href={link.shopAdminUrl} target="_blank" rel="noopener">
				<ExternalLink class="size-4" aria-hidden="true" />{m.cloud_op_shop_admin()}
			</a>
		{/if}
	</div>

	{#if failure}<Notice kind="error" title={m.cloud_op_load_failed()}>{failure}</Notice>{/if}

	{#if !list}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<section
			aria-label={m.cloud_op_kpi()}
			class="grid grid-cols-2 gap-2.5 @main-lg:grid-cols-5 max-sm:[&>:last-child]:col-span-2"
		>
			{@render kpi(
				m.cloud_op_k_active(),
				inState('active').length,
				m.cloud_op_k_active_sub(),
				'text-success-ink'
			)}
			{@render kpi(m.cloud_op_k_trial(), trials.length, trialSub, 'text-[#075985]')}
			{@render kpi(
				m.cloud_op_k_due(),
				due.length,
				dueSub,
				due.length ? 'text-warning-ink' : 'text-ink-muted'
			)}
			{@render kpi(m.cloud_op_k_ended(), ended.length, endedSub, 'text-ink-muted')}
			{@render kpi(m.cloud_op_k_stacks(), stacks, m.cloud_op_k_stacks_sub(), 'text-ink')}
		</section>

		{#if tenants.length}
			<div class="flex flex-wrap items-center gap-2">
				<div class="max-sm:w-full">
					<SearchField
						bind:value={query}
						label={m.cloud_op_search()}
						placeholder={m.cloud_op_search()}
					/>
				</div>
				<Menu
					label={m.cloud_op_f_state()}
					items={stateItems}
					align="start"
					triggerClass={dropClass}
				>
					{#snippet trigger()}
						<span>
							{m.cloud_op_f_state()}:
							<b>{stateFilter ? stateLabel(stateFilter) : m.cloud_op_f_all()}</b>
						</span>
						<ChevronDown class="size-3.5 text-ink-faint" aria-hidden="true" />
					{/snippet}
				</Menu>
				<Menu label={m.cloud_op_f_plan()} items={planItems} align="start" triggerClass={dropClass}>
					{#snippet trigger()}
						<span>
							{m.cloud_op_f_plan()}:
							<b>{planFilter ? planShort(planFilter) : m.cloud_op_f_all()}</b>
						</span>
						<ChevronDown class="size-3.5 text-ink-faint" aria-hidden="true" />
					{/snippet}
				</Menu>
				<span class="ml-auto text-xs text-ink-faint" role="status">
					{m.cloud_op_count({ total: tenants.length, shown: shown.length })}
				</span>
			</div>
		{/if}

		<section class="card overflow-hidden">
			{#if !shown.length}
				<p class="p-6 text-sm text-ink-muted">
					{tenants.length ? m.cloud_op_no_match() : m.cloud_op_empty()}
				</p>
			{:else}
				<div class="relative overflow-x-auto">
					<table class="data-table min-w-[720px]">
						<caption class="sr-only">{m.cloud_op_title()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.cloud_op_col_tenant()}</th>
								<th scope="col">{m.cloud_op_col_plan()}</th>
								<th scope="col">{m.cloud_op_col_state()}</th>
								<th scope="col">{m.cloud_op_col_stacks()}</th>
								<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
							</tr>
						</thead>
						<tbody>
							{#each shown as t (t.tenantId)}
								{@const full = t.limits.stacks >= 0 && t.usage.stacks >= t.limits.stacks}
								{@const extra = note(t)}
								<tr>
									<th
										scope="row"
										class="border-b border-line-soft text-sm font-normal tracking-normal normal-case [tr:last-child>&]:border-b-0"
									>
										<span class="flex items-center gap-2.5">
											<TenantBadge id={t.tenantId} name={t.name} />
											<span class="flex min-w-0 flex-col gap-px">
												<b class="text-ink">{t.name}</b>
												<span class="text-xs text-ink-faint">
													<span class="font-mono">{t.slug}</span>{#if extra}{' · ' + extra}{/if}
												</span>
											</span>
										</span>
									</th>
									<td>{planShort(t.plan)}</td>
									<td>
										<span class="flex flex-col items-start gap-1">
											<StatusChip small tone={STATE_TONE[t.state]} label={stateLabel(t.state)} />
											<span class="text-xs whitespace-nowrap text-ink-faint">
												{m.cloud_op_since({ date: formatDate(t.stateSince) })}
											</span>
										</span>
									</td>
									<td>
										<span class="flex w-24 flex-col gap-1">
											<span class="text-xs whitespace-nowrap">
												<b>{t.usage.stacks}</b> / {t.limits.stacks < 0
													? '∞'
													: t.limits.stacks}{#if full}{' · ' + m.cloud_op_full()}{/if}
											</span>
											<span class="block h-1.5 overflow-hidden rounded-full bg-line-soft">
												<span
													class="block h-full rounded-full {full
														? 'bg-warning-ink'
														: 'bg-brand-blue'}"
													style="width:{t.limits.stacks > 0
														? Math.min(100, Math.max(3, (t.usage.stacks / t.limits.stacks) * 100))
														: 3}%"
												></span>
											</span>
										</span>
									</td>
									<td>
										<span class="flex justify-end gap-1.5">
											{#if canView}
												<button
													type="button"
													class="btn btn-secondary btn-sm"
													onclick={() => openView(t)}
												>
													<Eye class="size-3.5" aria-hidden="true" />{m.cloud_op_open()}
												</button>
											{/if}
											<Menu
												label={m.cloud_op_more({ name: t.name })}
												items={actions(t)}
												triggerClass="grid size-8 place-items-center rounded-lg border border-line bg-card text-ink-muted hover:border-line-strong aria-expanded:border-brand-blue aria-expanded:bg-select"
											>
												{#snippet trigger()}<Ellipsis class="size-4" aria-hidden="true" />{/snippet}
											</Menu>
										</span>
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</section>

		{#if tenants.length}
			<p
				class="flex gap-2.5 rounded-[10px] border border-chip-info-line bg-chip-info px-4 py-3 text-[12.5px] leading-relaxed"
			>
				<Info class="mt-0.5 size-4 shrink-0 text-[#075985]" aria-hidden="true" />
				{m.cloud_op_info()}
			</p>
		{/if}

		<ShopLinkCard
			{link}
			failure={linkFailure}
			onchange={(l) => {
				if (l) link = l;
				else void loadLink();
			}}
		/>
	{/if}
</div>

{#if target}
	<ViewAsDialog bind:open={viewOpen} tenantId={target.tenantId} tenantName={target.name} />
	<CloudLimitsDialog bind:open={limitsOpen} tenant={target} onsaved={load} />
	<ConfirmDialog
		bind:open={lockOpen}
		title={m.cloud_op_lock_title({ name: target.name })}
		description={m.cloud_op_lock_text()}
		confirmLabel={m.cloud_op_lock()}
		danger
		{busy}
		onconfirm={() => {
			if (target) void setState(target, 'suspended');
		}}
	/>
{/if}
