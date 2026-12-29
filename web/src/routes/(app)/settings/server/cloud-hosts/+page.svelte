<script lang="ts">
	import {
		Check,
		Ellipsis,
		LifeBuoy,
		Pause,
		Play,
		Plus,
		Server,
		SlidersHorizontal,
		Trash2,
		TriangleAlert,
		Truck
	} from '@lucide/svelte';
	import CloudHostDialog from '#lib/components/cloud/CloudHostDialog.svelte';
	import CloudHostSetupDialog from '#lib/components/cloud/CloudHostSetupDialog.svelte';
	import CloudMoveCard from '#lib/components/cloud/CloudMoveCard.svelte';
	import CloudMoveDialog from '#lib/components/cloud/CloudMoveDialog.svelte';
	import CloudSettingsDialog from '#lib/components/cloud/CloudSettingsDialog.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		cloudHosts,
		planShort,
		type CloudHost,
		type CloudHostOverview,
		type CloudOperatorNotice,
		type CloudPlan
	} from '#lib/cloud.svelte.ts';
	import { backupWhen } from '#lib/cloudbackup.ts';
	import { cloudMessageText } from '#lib/cloudmessages.ts';
	import {
		moveRuns,
		type CloudLeftover,
		type CloudMove,
		type CloudMoveKind
	} from '#lib/cloudmoves.ts';
	import { formatNumber, formatRelative, m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// Cloud-Hosts: where the stacks of the cloud customers run. Only the operator sees this page.
	useBreadcrumbs(() => [{ label: m.cloud_ch_title() }]);

	let data = $state<CloudHostOverview | undefined>();
	let failure = $state('');

	let moves = $state<CloudMove[]>([]);

	async function load() {
		try {
			[data, moves] = await Promise.all([
				call(api.GET('/cloud/hosts')),
				call(api.GET('/cloud/moves'))
			]);
			cloudHosts.count = data.hosts.length;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 15_000);

	// A move changes by the second, the hosts do not.
	$effect(() => {
		if (!moves.some(moveRuns)) return;
		const timer = setTimeout(() => {
			call(api.GET('/cloud/moves'))
				.then((list) => {
					const ended = !list.some(moveRuns);
					moves = list;
					if (ended) void refresh();
				})
				.catch(() => (moves = [...moves])); // once more
		}, 2000);
		return () => clearTimeout(timer);
	});
	/** What runs, and per host the last one that ended within a day. The newest come first. */
	let hidden = $state<string[]>([]);
	const shownMoves = $derived(
		moves.filter(
			(v) =>
				moveRuns(v) ||
				(!hidden.includes(v.id) &&
					Date.now() - Date.parse(v.finishedAt ?? '') < 86_400_000 &&
					v.id === moves.find((o) => o.hostId === v.hostId)?.id)
		)
	);
	const HIDDEN = 'c10.cloudmoves.hidden';
	try {
		hidden = JSON.parse(localStorage.getItem(HIDDEN) ?? '[]') as string[];
	} catch {
		// Without storage they come back with the next visit.
	}
	function hide(v: CloudMove) {
		hidden = [...hidden, v.id].slice(-50);
		try {
			localStorage.setItem(HIDDEN, JSON.stringify(hidden));
		} catch {
			// See above.
		}
	}
	const moving = (h: CloudHost) => moves.some((v) => v.hostId === h.environmentId && moveRuns(v));

	let moveOpen = $state(false);
	let moveKind = $state<CloudMoveKind>('stack');
	let moveHost = $state<CloudHost | undefined>();
	function move(h: CloudHost, kind: CloudMoveKind) {
		moveHost = h;
		moveKind = kind;
		moveOpen = true;
	}
	async function cancelMove(v: CloudMove) {
		try {
			await call(api.POST('/cloud/moves/{moveId}/cancel', { params: { path: { moveId: v.id } } }));
			toasts.success(m.cloud_mv_canceled());
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	let leftOpen = $state(false);
	let leftover = $state<CloudLeftover | undefined>();
	async function deleteLeftover() {
		if (!leftover) return;
		busy = true;
		try {
			await call(
				api.DELETE('/cloud/leftovers/{leftoverId}', {
					params: { path: { leftoverId: leftover.id } }
				})
			);
			toasts.success(m.cloud_mv_left_deleted());
			leftOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	let hostOpen = $state(false);
	let editing = $state<CloudHost | undefined>();
	let setupOpen = $state(false);
	let connected = $state<string | undefined>();
	let settingsOpen = $state(false);
	let removeOpen = $state(false);
	let removing = $state<CloudHost | undefined>();
	let busy = $state(false);

	function dialog(h?: CloudHost) {
		editing = h;
		hostOpen = true;
	}
	function setup() {
		hostOpen = false;
		connected = undefined;
		setupOpen = true;
	}
	/** The new server is there: check it and take it into the cloud. */
	async function added(envId: string) {
		await refresh();
		if (!setupOpen) return;
		setupOpen = false;
		connected = envId;
		dialog();
	}

	async function drain(h: CloudHost, on: boolean) {
		try {
			await call(
				api.PATCH('/cloud/hosts/{envId}', {
					params: { path: { envId: h.environmentId } },
					body: { drain: on }
				})
			);
			toasts.success(
				on ? m.cloud_ch_drained({ name: h.name }) : m.cloud_ch_undrained({ name: h.name })
			);
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	async function remove() {
		if (!removing) return;
		busy = true;
		try {
			await call(
				api.DELETE('/cloud/hosts/{envId}', {
					params: { path: { envId: removing.environmentId } }
				})
			);
			toasts.success(m.cloud_ch_removed({ name: removing.name }));
			removeOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	/** What works for the host as it is: away from it, or without it. */
	function moveItems(h: CloudHost): MenuEntry[] {
		const disabled = moving(h);
		const hint = disabled ? m.cloud_mv_running_hint() : undefined;
		if (h.status !== 'online')
			return [
				{
					label: m.cloud_mv_lost(),
					sub: m.cloud_mv_lost_sub(),
					icon: LifeBuoy,
					disabled,
					hint,
					onselect: () => move(h, 'lost')
				}
			];
		return [
			{
				label: m.cloud_mv_stack(),
				icon: Truck,
				disabled: disabled || !h.stacks,
				hint,
				onselect: () => move(h, 'stack')
			},
			{
				label: m.cloud_mv_host(),
				sub: m.cloud_mv_host_sub(),
				icon: Truck,
				disabled,
				hint,
				onselect: () => move(h, 'host')
			}
		];
	}

	function items(h: CloudHost): MenuEntry[] {
		return [
			{
				label: m.cloud_ch_open(),
				icon: Server,
				href: `/hosts/${encodeURIComponent(h.environmentId)}`
			},
			{ label: m.cloud_ch_places(), icon: SlidersHorizontal, onselect: () => dialog(h) },
			h.drain
				? { label: m.cloud_ch_undrain(), icon: Play, onselect: () => void drain(h, false) }
				: {
						label: m.cloud_ch_drain(),
						sub: m.cloud_ch_drain_sub(),
						icon: Pause,
						onselect: () => void drain(h, true)
					},
			...moveItems(h),
			'separator',
			{
				label: m.cloud_ch_remove(),
				icon: Trash2,
				danger: true,
				disabled: h.stacks > 0,
				hint: h.stacks > 0 ? m.cloud_ch_remove_hint() : undefined,
				onselect: () => {
					removing = h;
					removeOpen = true;
				}
			}
		];
	}

	const takesNew = (h: CloudHost) => !h.drain && h.status === 'online' && h.stacks < h.maxStacks;
	const plans = $derived(
		(['start', 'team', 'business'] as CloudPlan[])
			.filter((p) => data?.customersByPlan[p])
			.map((p) => `${data?.customersByPlan[p]} ${planShort(p)}`)
			.join(' · ')
	);
	const offline = $derived(data ? data.hosts.length - data.hostsOnline : 0);

	function noticeLine(n: CloudOperatorNotice): string {
		const what = { stack: n.stackName, tenant: n.tenantName, host: n.hostName };
		const v = (x: number) => formatNumber(x, x < 10 ? 1 : 0);
		const of = { value: v(n.value), limit: v(n.limit) };
		switch (n.kind) {
			case 'memory':
				return m.cloud_ch_n_memory({ ...what, ...of });
			case 'cpu':
				return m.cloud_ch_n_cpu({ ...what, ...of });
			case 'disk':
				return m.cloud_ch_n_disk({ ...what, ...of });
			case 'containers':
				return m.cloud_ch_n_containers({ ...what, ...of });
		}
	}
</script>

<svelte:head><title>{m.cloud_ch_title()} · CON10ER</title></svelte:head>

{#snippet kpi(label: string, value: string, sub: string, color = 'text-ink')}
	<div class="card flex flex-col gap-1 px-4 py-3.5">
		<span class="text-xs text-ink-muted">{label}</span>
		<span class="font-display text-2xl leading-tight font-bold tabular-nums {color}">{value}</span>
		<span class="text-xs text-ink-faint">{sub}</span>
	</div>
{/snippet}

{#snippet bar(label: string, percent: number | undefined)}
	<div class="flex flex-col gap-1.5">
		<span class="flex items-baseline justify-between gap-3 text-[13px]">
			<span class="text-ink-muted">{label}</span>
			<b class="tabular-nums">{percent == null ? '–' : `${percent} %`}</b>
		</span>
		<div
			class="h-[7px] overflow-hidden rounded-full bg-line-soft"
			role="meter"
			aria-label={label}
			aria-valuemin={0}
			aria-valuemax={100}
			aria-valuenow={percent ?? 0}
			aria-valuetext={percent == null ? m.cloud_ch_unknown() : `${percent} %`}
		>
			<div
				class="h-full rounded-full {(percent ?? 0) >= 80 ? 'bg-warning-ink' : 'bg-brand-blue'}"
				style="width:{Math.min(100, percent ?? 0)}%"
			></div>
		</div>
	</div>
{/snippet}

<div class="flex flex-col gap-4">
	<PageHeader title={m.cloud_ch_title()} subtitle={m.cloud_ch_text()}>
		{#snippet actions()}
			<button
				type="button"
				class="btn btn-secondary text-ink"
				onclick={() => (settingsOpen = true)}
			>
				{m.nav_settings()}
			</button>
			<button type="button" class="btn btn-secondary text-ink" onclick={() => dialog()}>
				{m.cloud_ch_add_existing()}
			</button>
			<button type="button" class="btn btn-primary" onclick={setup}>
				<Plus class="size-4" aria-hidden="true" />{m.cloud_ch_new_title()}
			</button>
		{/snippet}
	</PageHeader>

	{#if failure}<Notice kind="error" title={m.hosts_load_failed()}>{failure}</Notice>{/if}

	{#if !data}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<section aria-label={m.cloud_op_kpi()} class="grid grid-cols-2 gap-2.5 @main-lg:grid-cols-4">
			{@render kpi(m.cloud_op_title(), formatNumber(data.customers), plans || m.cloud_op_none())}
			{@render kpi(
				m.nav_stacks(),
				formatNumber(data.stacks),
				m.cloud_ch_k_stacks_sub({ max: data.maxStacks })
			)}
			{@render kpi(
				m.cloud_ch_title(),
				formatNumber(data.hosts.length),
				data.hosts.length === 0
					? m.cloud_op_none()
					: offline
						? m.cloud_ch_k_offline({ count: offline })
						: m.cloud_ch_k_ok(),
				offline ? 'text-danger-ink' : data.hosts.length ? 'text-success-ink' : 'text-ink-muted'
			)}
			{@render kpi(m.cloud_ch_k_load(), `${data.usedPercent} %`, m.cloud_ch_k_load_sub())}
		</section>

		{#each shownMoves as v (v.id)}
			<CloudMoveCard
				move={v}
				empty={data.hosts.some((h) => h.environmentId === v.hostId && !h.stacks)}
				oncancel={() => void cancelMove(v)}
				onhide={() => hide(v)}
			/>
		{/each}
		{#each data.warnings as w, i (i)}
			<Notice kind="warning">{cloudMessageText(data.warningDetails?.[i], w)}</Notice>
		{/each}
		{#each data.notices as n (n.hostName + n.tenantName + n.stackName + n.kind)}
			<Notice kind="warning">{noticeLine(n)}</Notice>
		{/each}
		{#if data.pendingCleanups.length}
			<Notice kind="warning" title={m.cloud_ch_cleanup_title()}>
				<p>{m.cloud_ch_cleanup_text()}</p>
				<ul class="mt-1.5 list-disc pl-5">
					{#each data.pendingCleanups as c, i (i)}
						<li>
							{m.cloud_ch_cleanup_line({
								what: c.what,
								host: c.hostName,
								when: formatRelative(c.since)
							})}{c.lastError ? ` (${c.lastError})` : ''}
						</li>
					{/each}
				</ul>
			</Notice>
		{/if}

		{#if data.leftovers?.length}
			<Notice kind="warning" title={m.cloud_mv_left_title()}>
				<p>{m.cloud_mv_left_text()}</p>
				<ul class="mt-2 flex flex-col gap-2">
					{#each data.leftovers as l (l.id)}
						<li class="flex flex-wrap items-center gap-x-3 gap-y-1">
							<span class="min-w-0 break-words">
								{l.backupAt
									? m.cloud_mv_left_line({
											what: l.what,
											host: l.hostName,
											when: backupWhen(l.backupAt)
										})
									: m.cloud_mv_left_line_empty({ what: l.what, host: l.hostName })}
							</span>
							<button
								type="button"
								class="font-semibold text-danger-ink hover:underline"
								onclick={() => {
									leftover = l;
									leftOpen = true;
								}}
							>
								{m.cloud_mv_left_do()}<span class="sr-only">: {l.what}</span>
							</button>
						</li>
					{/each}
				</ul>
			</Notice>
		{/if}

		{#if data.hosts.length === 0}
			<div class="card flex flex-col items-start gap-3 p-6 text-sm text-ink-muted">
				<p class="max-w-[64ch]">{m.cloud_ch_none()}</p>
				<button type="button" class="btn btn-primary" onclick={setup}>
					<Plus class="size-4" aria-hidden="true" />{m.cloud_ch_new_title()}
				</button>
			</div>
		{/if}
		{#each data.hosts as h (h.environmentId)}
			<section class="card flex flex-col gap-3.5 p-[18px]" aria-label={h.name}>
				<div class="flex flex-wrap items-center gap-x-3 gap-y-2.5">
					<Server class="size-5 shrink-0 text-ink-muted" aria-hidden="true" />
					<div class="min-w-0 flex-1">
						<h2 class="truncate text-[15px] font-bold">{h.name}</h2>
						<p class="text-xs text-ink-muted">
							{h.customers === 1
								? m.cloud_ch_host_line_one({ stacks: h.stacks, max: h.maxStacks })
								: m.cloud_ch_host_line({
										stacks: h.stacks,
										max: h.maxStacks,
										customers: h.customers
									})}
						</p>
					</div>
					<div
						class="flex flex-wrap items-center gap-x-3 gap-y-2 text-[13px] max-sm:order-last max-sm:w-full"
					>
						<span
							class="rounded-full px-2.5 py-0.5 text-[11px] font-bold tracking-wide uppercase {takesNew(
								h
							)
								? 'bg-chip-ok text-success-ink'
								: 'bg-chip-warn text-warning-ink'}"
						>
							{takesNew(h) ? m.cloud_ch_takes() : m.cloud_ch_takes_not()}
						</span>
						<span class="inline-flex items-center gap-2">
							<span
								class="size-2 rounded-full {h.status === 'online'
									? 'bg-dot-ok'
									: 'bg-status-danger'}"
								aria-hidden="true"
							></span>
							{h.status === 'online' ? m.cloud_ch_ok() : m.env_offline()}
						</span>
					</div>
					<Menu
						label={m.cloud_op_more({ name: h.name })}
						items={items(h)}
						triggerClass="btn btn-secondary btn-sm grid w-9 place-items-center px-0 text-ink"
					>
						{#snippet trigger()}<Ellipsis class="size-4" aria-hidden="true" />{/snippet}
					</Menu>
				</div>
				<div class="grid gap-x-5 gap-y-3 sm:grid-cols-2">
					{@render bar(m.cloud_ch_memory(), h.memoryPercent)}
					{@render bar(m.cloud_ch_disk(), h.diskPercent)}
				</div>
				{#if h.warning}
					<p class="flex items-start gap-2 text-xs text-warning-ink">
						<TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />{cloudMessageText(
							h.warningDetail,
							h.warning
						)}
					</p>
				{/if}
			</section>
		{/each}

		<section class="card flex flex-col items-start gap-3 p-[18px]">
			<h2 class="font-display text-[15px] font-bold">{m.cloud_ch_bg_title()}</h2>
			<ul class="grid w-full gap-x-6 gap-y-2.5 text-[13px] sm:grid-cols-2">
				{#each [m.cloud_ch_bg_place(), m.cloud_ch_bg_isolate(), m.cloud_ch_bg_limit(), m.cloud_ch_bg_alarm()] as t (t)}
					<li class="flex items-start gap-2">
						<Check class="size-4 shrink-0 text-success-ink" aria-hidden="true" />{t}
					</li>
				{/each}
			</ul>
			<button
				type="button"
				class="text-[13px] font-semibold text-brand-blue hover:underline"
				onclick={() => (settingsOpen = true)}
			>
				{m.cloud_ch_bg_settings()}
			</button>
		</section>
	{/if}
</div>

<CloudHostDialog
	bind:open={hostOpen}
	host={editing}
	candidates={data?.candidates ?? []}
	preselect={connected}
	onsetup={setup}
	ondone={refresh}
/>
<CloudHostSetupDialog
	bind:open={setupOpen}
	candidates={data?.candidates ?? []}
	onchange={refresh}
	onconnected={(e) => void added(e.id)}
/>
<CloudSettingsDialog bind:open={settingsOpen} ondone={refresh} />
<CloudMoveDialog
	bind:open={moveOpen}
	kind={moveKind}
	host={moveHost}
	hosts={data?.hosts ?? []}
	ondone={refresh}
/>
<ConfirmDialog
	bind:open={leftOpen}
	title={m.cloud_mv_left_confirm()}
	description={m.cloud_mv_left_confirm_text({
		what: leftover?.what ?? '',
		host: leftover?.hostName ?? ''
	})}
	confirmLabel={m.cloud_mv_left_delete()}
	danger
	{busy}
	onconfirm={deleteLeftover}
/>
<ConfirmDialog
	bind:open={removeOpen}
	title={m.cloud_ch_remove_title({ name: removing?.name ?? '' })}
	description={m.cloud_ch_remove_text()}
	confirmLabel={m.cloud_ch_remove_do()}
	danger
	{busy}
	onconfirm={remove}
/>
