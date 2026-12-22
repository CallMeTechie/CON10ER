<script lang="ts">
	import { ownHosts } from '#lib/cloudenv.ts';
	import { Plus } from '@lucide/svelte';
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import AlertRuleEditor from '#lib/components/monitoring/AlertRuleEditor.svelte';
	import StatusDot from '#lib/components/monitoring/StatusDot.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { licenseInfo } from '#lib/license.svelte.ts';
	import {
		conditionText,
		escalationText,
		formatClock,
		metricSubject,
		quietText,
		type AlertRule
	} from '#lib/monitoring.ts';
	import type { NotificationChannel } from '#lib/notify.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';

	useBreadcrumbs(() => [
		{ label: m.mon_title(), href: '/monitoring' },
		{ label: m.mon_tab_alerts() }
	]);

	let rules = $state<AlertRule[] | undefined>();
	let hosts = $state<{ id: string; name: string }[]>([]);
	let stacks = $state<string[]>([]);
	let checks = $state<{ id: string; name: string }[]>([]);
	let channels = $state<NotificationChannel[]>([]);
	let failure = $state('');
	let editing = $state<string | undefined>();
	let creating = $state(false);

	async function load() {
		try {
			rules = await call(api.GET('/monitoring/alert-rules'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 30_000);
	const canManage = $derived(session.can('monitoring:manage'));

	$effect(() => {
		void licenseInfo.refresh();
		call(api.GET('/environments'))
			.then(async (envs) => {
				hosts = ownHosts(envs).map((e) => ({ id: e.id, name: e.name }));
				const names = new Set<string>();
				await Promise.all(
					envs
						.filter((e) => session.canEnv('stack:read', e.id) && e.status === 'online')
						.map((e) =>
							call(api.GET('/environments/{envId}/stacks', { params: { path: { envId: e.id } } }))
								.then((l) => l.forEach((s) => names.add(s.name)))
								.catch(() => {})
						)
				);
				stacks = [...names].sort();
			})
			.catch(() => {});
		call(api.GET('/monitoring/uptime-checks'))
			.then((l) => (checks = l.map((c) => ({ id: c.id, name: c.name }))))
			.catch(() => {});
		if (session.can('notification:read')) {
			call(api.GET('/notification-channels'))
				.then((l) => (channels = l))
				.catch(() => {});
		}
	});

	const hostName = (id: string) => hosts.find((h) => h.id === id)?.name ?? id;
	const checkName = (id: string) => checks.find((c) => c.id === id)?.name ?? id;

	function scopeText(r: AlertRule): string {
		const subject = metricSubject(r.metric);
		if (subject === 'check') {
			if (r.checks.length) return r.checks.map(checkName).join(', ');
			return r.metric === 'tls_expiry' ? m.mon_all_tls_checks() : m.mon_all_checks();
		}
		const parts: string[] = [];
		if (r.stacks.length) parts.push(...r.stacks.map((s) => m.mon_stack_name({ name: s })));
		if (r.environments.length) parts.push(...r.environments.map(hostName));
		if (parts.length) return parts.join(', ');
		return subject === 'container' ? m.mon_all_containers() : m.mon_all_hosts();
	}

	function statusOf(r: AlertRule): { tone: 'ok' | 'warn' | 'danger' | 'neutral'; label: string } {
		switch (r.status) {
			case 'firing':
				return {
					tone: 'danger',
					label: r.firingSince
						? m.mon_rule_firing_since({ at: formatClock(r.firingSince) })
						: m.mon_rule_firing()
				};
			case 'pending':
				return { tone: 'warn', label: m.mon_rule_pending() };
			case 'disabled':
				return { tone: 'neutral', label: m.mon_rule_disabled() };
			default:
				return { tone: 'ok', label: m.mon_up_ok() };
		}
	}

	const current = $derived(rules?.find((r) => r.id === editing));

	function open(r?: AlertRule) {
		creating = !r;
		editing = r?.id;
	}
	const editorOpen = $derived(!!(current || creating) && canManage);
</script>

<svelte:head><title>{m.mon_tab_alerts()} · {m.mon_title()} · CON10ER</title></svelte:head>

{#if failure}<Notice kind="error" title={m.mon_load_failed()}>{failure}</Notice>{/if}

<section class="card overflow-hidden">
	<div
		class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-3.5"
	>
		<div>
			<h2 class="font-display text-lg font-bold">{m.mon_rules_title()}</h2>
			<p class="mt-1 flex flex-wrap items-center gap-1.5 text-[13px] text-ink-muted">
				{m.mon_rules_desc()}<EditionBadge edition="pro" />
			</p>
		</div>
		{#if canManage}
			<button type="button" class="btn btn-primary" onclick={() => open()}>
				<Plus class="size-4" aria-hidden="true" />{m.mon_rules_add()}
			</button>
		{/if}
	</div>
	{#if !rules}
		<div class="p-6"><Spinner label={m.common_loading()} /></div>
	{:else if !rules.length}
		<p class="px-[18px] py-5 text-sm text-ink-muted">{m.mon_rules_empty()}</p>
	{:else}
		<div class="overflow-x-auto">
			<table class="data-table min-w-[980px]">
				<caption class="sr-only">{m.mon_rules_title()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.mon_rules_col_rule()}</th>
						<th scope="col">{m.mon_rules_col_condition()}</th>
						<th scope="col">{m.mon_rules_col_scope()}</th>
						<th scope="col">{m.mon_rules_col_quiet()}</th>
						<th scope="col">{m.mon_rules_col_escalation()}</th>
						<th scope="col">{m.mon_up_col_status()}</th>
					</tr>
				</thead>
				<tbody>
					{#each rules as r (r.id)}
						{@const st = statusOf(r)}
						<tr class={editing === r.id ? 'bg-select/40' : ''}>
							<th scope="row" class="font-normal tracking-normal normal-case">
								{#if canManage}
									<button
										type="button"
										class="text-left text-[13px] font-bold text-ink hover:underline"
										onclick={() => open(r)}
									>
										{r.name}
									</button>
								{:else}
									<b class="text-[13px] text-ink">{r.name}</b>
								{/if}
							</th>
							<td class="text-[13px]">{conditionText(r)}</td>
							<td class="text-[12.5px] text-ink-muted">{scopeText(r)}</td>
							<td class="text-[12.5px] text-ink-muted">{quietText(r.quiet)}</td>
							<td class="text-[13px]">{escalationText(r.steps)}</td>
							<td class="whitespace-nowrap"><StatusDot tone={st.tone} label={st.label} /></td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</section>

<div class="grid items-start gap-4 {editorOpen ? '@main-xl:grid-cols-[minmax(0,1fr)_340px]' : ''}">
	{#if editorOpen}
		<AlertRuleEditor
			rule={creating ? undefined : current}
			{hosts}
			{stacks}
			{checks}
			{channels}
			onclose={() => {
				editing = undefined;
				creating = false;
			}}
			onsaved={(r) => {
				creating = false;
				editing = rules?.some((x) => x.id === r.id) || r.id ? r.id : undefined;
				void refresh();
			}}
		/>
	{/if}
	<LiveHelp
		row={!editorOpen}
		text={m.mon_rules_help_text()}
		bullets={[m.mon_rules_help_b1(), m.mon_rules_help_b2()]}
		handbook="monitoring/alarmregeln"
		handbookLabel={m.mon_rules_help_link()}
		question={m.mon_rules_ai_q()}
		answer={shellData.cloudOnly ? undefined : m.mon_rules_ai_a()}
		prompt={m.mon_rules_ai_q()}
	/>
</div>
