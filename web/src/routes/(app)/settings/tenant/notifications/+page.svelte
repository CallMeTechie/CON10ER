<script lang="ts">
	import { pickable } from '#lib/cloudenv.ts';
	import { Bell, Pencil, Plus, Send, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import NotificationChannelDialog from '#lib/components/NotificationChannelDialog.svelte';
	import NotificationRuleDialog from '#lib/components/NotificationRuleDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		channelKindLabel,
		notifySeverityLabel,
		patternLabel,
		type NotificationChannel,
		type NotificationEventInfo,
		type NotificationRule
	} from '#lib/notify.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.notify_title() }]);

	const canManage = $derived(session.can('notification:manage'));

	let channels = $state<NotificationChannel[] | undefined>();
	let rules = $state<NotificationRule[]>([]);
	let events = $state<NotificationEventInfo[] | undefined>();
	let environments = $state<Environment[] | undefined>();
	let failure = $state('');
	let busyId = $state('');
	/** Outcome of the last test per channel. */
	let tests = $state<Record<string, { ok: boolean; error?: string; at: string }>>({});

	async function load() {
		try {
			const [c, r, e, envs] = await Promise.all([
				call(api.GET('/notification-channels')),
				call(api.GET('/notification-rules')),
				events ? Promise.resolve(events) : call(api.GET('/notification-events')),
				environments
					? Promise.resolve(environments)
					: call(api.GET('/environments')).catch(() => [] as Environment[])
			]);
			channels = c.sort((a, b) => a.name.localeCompare(b.name));
			rules = r;
			events = e;
			environments = envs;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	const envName = (id: string) => environments?.find((e) => e.id === id)?.name ?? id;

	// Channels
	let channelOpen = $state(false);
	let channelTarget = $state<NotificationChannel | undefined>();
	let deleteChannel = $state<NotificationChannel | undefined>();
	let deleteChannelOpen = $state(false);

	function openChannel(c?: NotificationChannel) {
		channelTarget = c;
		channelOpen = true;
	}

	async function setChannelEnabled(c: NotificationChannel, on: boolean) {
		busyId = c.id;
		try {
			const next = await call(
				api.PUT('/notification-channels/{channelId}', {
					params: { path: { channelId: c.id } },
					body: { name: c.name, kind: c.kind, config: c.config, enabled: on }
				})
			);
			channels = channels?.map((x) => (x.id === c.id ? next : x));
		} catch (err) {
			toasts.error(m.notify_save_failed(), errorMessage(err));
		} finally {
			busyId = '';
		}
	}

	async function test(c: NotificationChannel) {
		busyId = c.id;
		try {
			const r = await call(
				api.POST('/notification-channels/{channelId}/test', {
					params: { path: { channelId: c.id } }
				})
			);
			tests = { ...tests, [c.id]: { ok: r.ok, error: r.error, at: new Date().toISOString() } };
			if (r.ok) toasts.success(m.notify_test_ok({ name: c.name }));
			else toasts.error(m.notify_test_failed({ name: c.name }), r.error);
			await load();
		} catch (err) {
			toasts.error(m.notify_test_failed({ name: c.name }), errorMessage(err));
		} finally {
			busyId = '';
		}
	}

	async function confirmDeleteChannel() {
		const c = deleteChannel;
		if (!c) return;
		busyId = c.id;
		try {
			await call(
				api.DELETE('/notification-channels/{channelId}', { params: { path: { channelId: c.id } } })
			);
			deleteChannelOpen = false;
			toasts.success(m.notify_channel_deleted({ name: c.name }));
			await load();
		} catch (err) {
			toasts.error(m.notify_delete_failed(), errorMessage(err));
		} finally {
			busyId = '';
		}
	}

	// Rules
	let ruleOpen = $state(false);
	let ruleTarget = $state<NotificationRule | undefined>();
	let ruleChannel = $state('');
	let deleteRule = $state<NotificationRule | undefined>();
	let deleteRuleOpen = $state(false);

	function openRule(channelId: string, r?: NotificationRule) {
		ruleChannel = channelId;
		ruleTarget = r;
		ruleOpen = true;
	}

	async function setRuleEnabled(r: NotificationRule, on: boolean) {
		busyId = r.id;
		try {
			const next = await call(
				api.PUT('/notification-rules/{ruleId}', {
					params: { path: { ruleId: r.id } },
					body: {
						channelId: r.channelId,
						events: r.events,
						environments: r.environments,
						minSeverity: r.minSeverity,
						enabled: on
					}
				})
			);
			rules = rules.map((x) => (x.id === r.id ? next : x));
		} catch (err) {
			toasts.error(m.notify_save_failed(), errorMessage(err));
		} finally {
			busyId = '';
		}
	}

	async function confirmDeleteRule() {
		const r = deleteRule;
		if (!r) return;
		busyId = r.id;
		try {
			await call(
				api.DELETE('/notification-rules/{ruleId}', { params: { path: { ruleId: r.id } } })
			);
			deleteRuleOpen = false;
			toasts.success(m.notify_rule_deleted());
			await load();
		} catch (err) {
			toasts.error(m.notify_delete_failed(), errorMessage(err));
		} finally {
			busyId = '';
		}
	}

	const rulesOf = (id: string) => rules.filter((r) => r.channelId === id);
	function channelDeleteText(count: number): string {
		if (count === 0) return m.fx050_channel_delete_none();
		if (count === 1) return m.fx050_channel_delete_one();
		return m.notify_channel_delete_description({ count });
	}
</script>

<svelte:head><title>{m.notify_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.notify_title()} subtitle={m.notify_subtitle()}>
		{#snippet actions()}
			{#if canManage}
				<button type="button" class="btn btn-primary" onclick={() => openChannel()}>
					<Plus class="size-4" aria-hidden="true" />{m.notify_channel_add()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	{#if !canManage}
		<Notice kind="info">{m.notify_read_only()}</Notice>
	{/if}

	{#if failure}
		<Notice kind="error" title={m.notify_load_failed()}>{failure}</Notice>
	{/if}

	{#if !channels}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else if channels.length === 0}
		<div class="card flex flex-col items-center gap-3 p-10 text-center">
			<Bell class="size-8 text-ink-faint" aria-hidden="true" />
			<p class="font-semibold">{m.notify_empty_title()}</p>
			<p class="max-w-md text-sm text-ink-muted">{m.notify_empty()}</p>
		</div>
	{:else}
		{#each channels as c (c.id)}
			{@const t = tests[c.id]}
			{@const list = rulesOf(c.id)}
			<section class="card flex flex-col" aria-labelledby="ch-{c.id}">
				<div
					class="flex flex-wrap items-start justify-between gap-4 border-b border-line px-5 py-4"
				>
					<div class="flex min-w-0 flex-col gap-1.5">
						<div class="flex flex-wrap items-center gap-2.5">
							<h2 id="ch-{c.id}" class="font-display text-lg font-semibold break-words">
								{c.name}
							</h2>
							<StatusChip small tone="info" label={channelKindLabel(c.kind)} />
							{#if !canManage}
								<StatusChip
									small
									tone={c.enabled ? 'ok' : 'neutral'}
									label={c.enabled ? m.notify_on() : m.notify_off()}
								/>
							{/if}
						</div>
						<p class="text-[13px] text-ink-muted">
							{#if c.lastDeliveryAt}
								{#if c.lastError}
									<span class="font-medium text-danger-ink">
										{m.notify_last_failed({ when: formatRelative(c.lastDeliveryAt) })}
									</span>
									<span class="break-words">{c.lastError}</span>
								{:else}
									<span title={formatDateTime(c.lastDeliveryAt)}>
										{m.notify_last_ok({ when: formatRelative(c.lastDeliveryAt) })}
									</span>
								{/if}
							{:else}
								{m.notify_never_delivered()}
							{/if}
						</p>
					</div>
					{#if canManage}
						<div class="flex flex-wrap items-center gap-2">
							<Toggle
								checked={c.enabled}
								label={m.notify_channel_enabled_label({ name: c.name })}
								disabled={busyId === c.id}
								onchange={(on) => setChannelEnabled(c, on)}
							/>
							<button
								type="button"
								class="btn btn-secondary btn-sm"
								disabled={busyId === c.id}
								onclick={() => test(c)}
							>
								<Send class="size-3.5" aria-hidden="true" />{m.notify_test()}
								<span class="sr-only">: {c.name}</span>
							</button>
							<button type="button" class="btn btn-ghost btn-sm" onclick={() => openChannel(c)}>
								<Pencil class="size-3.5" aria-hidden="true" />{m.notify_edit()}
								<span class="sr-only">: {c.name}</span>
							</button>
							<button
								type="button"
								class="btn btn-ghost btn-sm text-danger-ink"
								onclick={() => {
									deleteChannel = c;
									deleteChannelOpen = true;
								}}
							>
								<Trash2 class="size-3.5" aria-hidden="true" />{m.common_delete()}
								<span class="sr-only">: {c.name}</span>
							</button>
						</div>
					{/if}
				</div>
				{#if t}
					<div class="px-5 pt-4" aria-live="polite">
						<Notice
							kind={t.ok ? 'success' : 'error'}
							title={t.ok ? m.notify_test_ok_title() : m.notify_test_failed_title()}
						>
							{t.ok ? m.notify_test_ok_detail({ when: formatDateTime(t.at) }) : t.error}
						</Notice>
					</div>
				{/if}
				<div class="flex flex-col gap-3 px-5 py-4">
					<div class="flex items-center justify-between gap-3">
						<h3 class="text-sm font-semibold">{m.notify_rules()}</h3>
						{#if canManage}
							<button type="button" class="btn btn-secondary btn-sm" onclick={() => openRule(c.id)}>
								<Plus class="size-3.5" aria-hidden="true" />{m.notify_rule_add()}
								<span class="sr-only">: {c.name}</span>
							</button>
						{/if}
					</div>
					{#if list.length === 0}
						<p class="text-sm text-ink-muted">{m.notify_rules_empty()}</p>
					{:else}
						<div class="overflow-x-auto">
							<table class="data-table min-w-[760px]">
								<caption class="sr-only">{m.notify_rules_caption({ name: c.name })}</caption>
								<thead>
									<tr>
										<th scope="col">{m.notify_rule_events()}</th>
										<th scope="col">{m.notify_rule_envs()}</th>
										<th scope="col">{m.notify_rule_min_severity()}</th>
										<th scope="col">{m.notify_rule_enabled()}</th>
										<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
									</tr>
								</thead>
								<tbody>
									{#each list as r (r.id)}
										<tr>
											<td>
												<ul class="flex flex-wrap gap-1.5">
													{#each r.events as p (p)}
														<li
															class="rounded-full bg-chip-neutral px-2 py-0.5 text-xs font-medium"
															title={p}
														>
															{patternLabel(p, events)}
														</li>
													{/each}
												</ul>
											</td>
											<td class="text-[13px]">
												{r.environments.length
													? r.environments.map(envName).join(', ')
													: m.notify_rule_all_envs()}
											</td>
											<td class="text-[13px] whitespace-nowrap">
												{r.minSeverity
													? m.scans_at_least({ severity: notifySeverityLabel(r.minSeverity) })
													: m.notify_rule_any_severity()}
											</td>
											<td>
												{#if canManage}
													<Toggle
														checked={r.enabled}
														label={m.notify_rule_enabled_label()}
														disabled={busyId === r.id}
														onchange={(on) => setRuleEnabled(r, on)}
													/>
												{:else}
													<StatusChip
														small
														tone={r.enabled ? 'ok' : 'neutral'}
														label={r.enabled ? m.notify_on() : m.notify_off()}
													/>
												{/if}
											</td>
											<td class="text-right whitespace-nowrap">
												{#if canManage}
													<button
														type="button"
														class="btn-ghost inline-grid size-8 place-items-center rounded-md"
														aria-label={m.notify_rule_edit()}
														title={m.notify_rule_edit()}
														onclick={() => openRule(c.id, r)}
													>
														<Pencil class="size-4" aria-hidden="true" />
													</button>
													<button
														type="button"
														class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
														aria-label={m.notify_rule_delete()}
														title={m.notify_rule_delete()}
														onclick={() => {
															deleteRule = r;
															deleteRuleOpen = true;
														}}
													>
														<Trash2 class="size-4" aria-hidden="true" />
													</button>
												{/if}
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</div>
			</section>
		{/each}
	{/if}
</div>

<NotificationChannelDialog
	bind:open={channelOpen}
	channel={channelTarget}
	onsaved={(c) => {
		toasts.success(
			channelTarget
				? m.notify_channel_saved({ name: c.name })
				: m.notify_channel_created({ name: c.name })
		);
		void load();
	}}
/>

<NotificationRuleDialog
	bind:open={ruleOpen}
	rule={ruleTarget}
	channelId={ruleChannel}
	channels={channels ?? []}
	{events}
	environments={pickable(environments)}
	onsaved={() => {
		toasts.success(ruleTarget ? m.notify_rule_saved() : m.notify_rule_created());
		void load();
	}}
/>

<ConfirmDialog
	bind:open={deleteChannelOpen}
	title={m.notify_channel_delete_title({ name: deleteChannel?.name ?? '' })}
	description={channelDeleteText(deleteChannel ? rulesOf(deleteChannel.id).length : 0)}
	confirmLabel={m.common_delete()}
	danger
	busy={!!busyId}
	onconfirm={confirmDeleteChannel}
/>

<ConfirmDialog
	bind:open={deleteRuleOpen}
	title={m.notify_rule_delete_title()}
	description={m.notify_rule_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	busy={!!busyId}
	onconfirm={confirmDeleteRule}
/>
