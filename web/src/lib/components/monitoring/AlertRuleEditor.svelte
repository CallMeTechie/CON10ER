<script lang="ts">
	import { untrack } from 'svelte';
	import { Plus, X } from '@lucide/svelte';
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { licenseInfo } from '#lib/license.svelte.ts';
	import {
		alertMetrics,
		channelKindLabel,
		metricLabel,
		metricSubject,
		metricUnit,
		weekdayNames,
		type AlertMetric,
		type AlertRule,
		type AlertRuleInput,
		type AlertStep
	} from '#lib/monitoring.ts';
	import type { NotificationChannel } from '#lib/notify.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * Edit an alert rule below the table (design: card with a close button): metric,
	 * condition, threshold, duration, scope, quiet hours and escalation (both Pro).
	 */
	let {
		rule,
		hosts,
		stacks,
		checks,
		channels,
		onclose,
		onsaved
	}: {
		/** undefined for a new rule. */
		rule?: AlertRule;
		hosts: { id: string; name: string }[];
		stacks: string[];
		checks: { id: string; name: string }[];
		channels: NotificationChannel[];
		onclose: () => void;
		onsaved: (r: AlertRule) => void;
	} = $props();

	const pro = $derived(licenseInfo.has('monitoring_alerts'));
	const dayNames = weekdayNames();

	function initial(): AlertRuleInput & { quietOn: boolean } {
		const r = rule;
		return {
			name: r?.name ?? '',
			metric: r?.metric ?? 'host_cpu',
			operator: r?.operator ?? 'gt',
			threshold: r?.threshold ?? 85,
			durationSeconds: r?.durationSeconds ?? 300,
			environments: [...(r?.environments ?? [])],
			stacks: [...(r?.stacks ?? [])],
			checks: [...(r?.checks ?? [])],
			quiet: {
				weekdays: r?.quiet?.weekdays ?? [1, 2, 3, 4, 5],
				from: r?.quiet?.from ?? '22:00',
				to: r?.quiet?.to ?? '06:00',
				weekend: r?.quiet?.weekend ?? true,
				uptimeAlways: r?.quiet?.uptimeAlways ?? true
			},
			quietOn: !!r?.quiet,
			steps: (r?.steps ?? []).map((s) => ({
				afterMinutes: s.afterMinutes,
				channelId: s.channelId
			})),
			enabled: r?.enabled ?? true
		};
	}
	let form = $state(initial());
	let failure = $state('');
	let busy = $state(false);
	// Start over only for another rule: the alerts page refreshes its list (and hands
	// over a new rule object) every 30 s, which must not reset the form being edited.
	const ruleId = $derived(rule?.id);
	$effect(() => {
		void ruleId;
		untrack(() => {
			form = initial();
			failure = '';
		});
	});
	$effect(() => {
		if (!form.steps?.length && channels.length)
			form.steps = [{ afterMinutes: 0, channelId: channels[0]!.id }];
	});

	const subject = $derived(metricSubject(form.metric));
	const unit = $derived(metricUnit(form.metric));
	const durations = [0, 60, 300, 600, 900, 1800, 3600];
	const afters = [5, 10, 15, 30, 60, 120];

	function durationLabel(s: number): string {
		return s === 0
			? m.mon_dur_now()
			: s < 3600
				? m.mon_dur_minutes({ n: s / 60 })
				: m.mon_dur_hours({ n: s / 3600 });
	}

	function onMetric(metric: AlertMetric) {
		form.metric = metric;
		form.operator = metric === 'host_disk_days' || metric === 'tls_expiry' ? 'lt' : 'gt';
		form.threshold =
			metric === 'host_disk_days'
				? 7
				: metric === 'tls_expiry'
					? 14
					: metric === 'uptime_slow'
						? 1500
						: metric === 'container_restarts'
							? 3
							: metric === 'host_network'
								? 500
								: metric === 'uptime_down'
									? 0
									: 85;
	}

	function channelText(c: NotificationChannel): string {
		return `${channelKindLabel(c.kind)} · ${c.name}`;
	}

	// Scope chips: hosts, stacks or checks.
	const scopeOptions = $derived(
		subject === 'check'
			? checks.map((c) => ({ id: c.id, name: c.name }))
			: subject === 'container' && stacks.length
				? stacks.map((s) => ({ id: s, name: m.mon_stack_name({ name: s }) }))
				: hosts
	);
	const scopeKey = $derived(
		subject === 'check'
			? 'checks'
			: subject === 'container' && stacks.length
				? 'stacks'
				: 'environments'
	);
	const selected = $derived((form[scopeKey] ?? []) as string[]);
	let addScope = $state('');
	function addChip(id: string) {
		if (!id || selected.includes(id)) return;
		form[scopeKey] = [...selected, id];
		addScope = '';
	}
	function removeChip(id: string) {
		form[scopeKey] = selected.filter((x) => x !== id);
	}
	const nameOf = (id: string) => scopeOptions.find((o) => o.id === id)?.name ?? id;

	function toggleDay(d: number) {
		const days = form.quiet!.weekdays ?? [];
		form.quiet!.weekdays = days.includes(d) ? days.filter((x) => x !== d) : [...days, d].sort();
	}

	async function save() {
		busy = true;
		try {
			const body: AlertRuleInput = {
				name: form.name,
				metric: form.metric,
				operator: form.operator,
				threshold: Number(form.threshold),
				durationSeconds: form.durationSeconds,
				environments: form.environments,
				stacks: form.stacks,
				checks: form.checks,
				steps: (form.steps ?? []).filter((s) => s.channelId),
				enabled: form.enabled,
				quiet: form.quietOn ? form.quiet : undefined
			};
			const saved = rule
				? await call(
						api.PATCH('/monitoring/alert-rules/{ruleId}', {
							params: { path: { ruleId: rule.id } },
							body: { ...body, clearQuiet: !form.quietOn }
						})
					)
				: await call(api.POST('/monitoring/alert-rules', { body }));
			toasts.success(m.mon_rule_saved({ name: saved.name }));
			onsaved(saved);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function testAlert() {
		if (!rule) return;
		try {
			const r = await call(
				api.POST('/monitoring/alert-rules/{ruleId}/test', { params: { path: { ruleId: rule.id } } })
			);
			if (r.failed.length) toasts.error(m.mon_test_failed(), r.failed.join('; '));
			else toasts.success(m.mon_test_sent({ n: r.sent }));
		} catch (err) {
			toasts.error(m.mon_test_failed(), errorMessage(err));
		}
	}

	async function remove() {
		if (!rule || !confirm(m.mon_rule_delete_confirm({ name: rule.name }))) return;
		try {
			await call(
				api.DELETE('/monitoring/alert-rules/{ruleId}', { params: { path: { ruleId: rule.id } } })
			);
			toasts.success(m.mon_rule_deleted());
			onclose();
			onsaved(rule);
		} catch (err) {
			toasts.error(m.mon_save_failed(), errorMessage(err));
		}
	}

	const quietSummary = $derived.by(() => {
		const q = form.quiet!;
		const days = q.weekdays ?? [];
		const sorted = [...days].sort();
		const contiguous = sorted.every((d, i) => i === 0 || d === sorted[i - 1]! + 1);
		const dayText = sorted.length
			? contiguous && sorted.length > 1
				? `${dayNames[sorted[0]! - 1]}–${dayNames[sorted[sorted.length - 1]! - 1]}`
				: sorted.map((d) => dayNames[d - 1]).join(', ')
			: '';
		let text = dayText ? `${dayText} ${q.from}–${q.to}` : '';
		if (q.weekend) text = text ? m.mon_quiet_and_weekend({ text }) : m.mon_quiet_weekend_only();
		return (
			m.mon_quiet_summary({ text }) + (q.uptimeAlways ? ' ' + m.mon_quiet_uptime_always() : '')
		);
	});
</script>

<section class="card flex flex-col overflow-hidden shadow-[0_4px_16px_rgba(16,24,40,.08)]">
	<div class="flex items-center justify-between gap-3 border-b border-line px-5 py-4">
		<h2 class="font-display text-lg font-bold">
			{rule ? m.mon_rule_title({ name: rule.name }) : m.mon_rule_new()}
		</h2>
		<button
			type="button"
			class="grid size-[34px] place-items-center rounded-lg border border-line text-ink-muted hover:bg-page"
			aria-label={m.common_close()}
			onclick={onclose}
		>
			<X class="size-4" aria-hidden="true" />
		</button>
	</div>
	<form
		id="alert-rule-form"
		class="flex flex-col gap-4 px-5 py-4"
		onsubmit={(e) => {
			e.preventDefault();
			void save();
		}}
	>
		{#if failure}<Notice kind="error" title={m.mon_save_failed()}>{failure}</Notice>{/if}
		{#if !rule}
			<label class="flex flex-col gap-1.5">
				<span class="text-[13px] font-semibold">{m.mon_rule_name()}</span>
				<input class="input" bind:value={form.name} required maxlength="100" />
			</label>
		{/if}
		<div class="grid gap-2.5 md:grid-cols-[1.5fr_1fr_1.4fr_1.1fr]">
			<label class="flex flex-col gap-1.5">
				<span class="text-[13px] font-semibold">{m.mon_rule_metric()}</span>
				<select
					class="input"
					value={form.metric}
					onchange={(e) => onMetric(e.currentTarget.value as AlertMetric)}
				>
					{#each alertMetrics as mt (mt)}<option value={mt}>{metricLabel(mt)}</option>{/each}
				</select>
			</label>
			<label class="flex flex-col gap-1.5">
				<span class="text-[13px] font-semibold">{m.mon_rule_condition()}</span>
				<select class="input" bind:value={form.operator} disabled={form.metric === 'uptime_down'}>
					<option value="gt">{m.mon_rule_gt()}</option>
					<option value="lt">{m.mon_rule_lt()}</option>
				</select>
			</label>
			<label class="flex flex-col gap-1.5">
				<span class="text-[13px] font-semibold">{m.mon_rule_threshold()}</span>
				<span class="relative">
					<input
						class="input pr-16"
						type="number"
						step="any"
						bind:value={form.threshold}
						disabled={form.metric === 'uptime_down'}
					/>
					{#if unit}
						<span
							class="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 text-sm text-ink-muted"
						>
							{unit}
						</span>
					{/if}
				</span>
			</label>
			<label class="flex flex-col gap-1.5">
				<span class="text-[13px] font-semibold">{m.mon_rule_duration()}</span>
				<select class="input" bind:value={form.durationSeconds}>
					{#each durations as d (d)}<option value={d}>{durationLabel(d)}</option>{/each}
				</select>
			</label>
		</div>
		<div class="flex flex-col gap-1.5">
			<span class="text-[13px] font-semibold">{m.mon_rule_scope()}</span>
			<div
				class="flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-line px-2 py-1.5"
			>
				{#each selected as id (id)}
					<span
						class="inline-flex items-center gap-1 rounded bg-select px-2 py-0.5 text-xs text-brand-blue"
					>
						{nameOf(id)}
						<button
							type="button"
							aria-label={m.mon_rule_scope_remove({ name: nameOf(id) })}
							onclick={() => removeChip(id)}
						>
							<X class="size-3" aria-hidden="true" />
						</button>
					</span>
				{:else}
					<span class="px-1 text-xs text-ink-muted">
						{subject === 'check'
							? m.mon_all_checks()
							: subject === 'container'
								? m.mon_all_containers()
								: m.mon_all_hosts()}
					</span>
				{/each}
				<select
					class="ml-auto h-7 rounded border-0 bg-transparent text-xs text-ink-muted"
					aria-label={m.mon_rule_scope_add()}
					bind:value={addScope}
					onchange={() => addChip(addScope)}
				>
					<option value="">{m.mon_rule_scope_add()}</option>
					{#each scopeOptions.filter((o) => !selected.includes(o.id)) as o (o.id)}
						<option value={o.id}>{o.name}</option>
					{/each}
				</select>
			</div>
		</div>
		<div class="flex flex-col gap-2">
			<span class="flex items-center gap-2 text-[13px] font-semibold">
				{m.mon_rule_quiet()}<EditionBadge edition="pro" />
			</span>
			<div class="flex items-start gap-3">
				<Toggle
					checked={form.quietOn}
					label={m.mon_rule_quiet()}
					disabled={!pro}
					onchange={(on) => (form.quietOn = on)}
				/>
				<span class="text-[13px] leading-snug">{pro ? quietSummary : m.mon_pro_only()}</span>
			</div>
			{#if form.quietOn && pro}
				<div class="flex flex-wrap items-center gap-2 pl-12 text-xs">
					{#each dayNames as d, i (i)}
						<label class="inline-flex items-center gap-1">
							<input
								type="checkbox"
								checked={form.quiet!.weekdays?.includes(i + 1)}
								onchange={() => toggleDay(i + 1)}
							/>{d}
						</label>
					{/each}
					<input
						class="input h-7 w-24 text-xs"
						type="time"
						bind:value={form.quiet!.from}
						aria-label={m.mon_quiet_from()}
					/>
					–
					<input
						class="input h-7 w-24 text-xs"
						type="time"
						bind:value={form.quiet!.to}
						aria-label={m.mon_quiet_to()}
					/>
					<label class="inline-flex items-center gap-1">
						<input
							type="checkbox"
							bind:checked={form.quiet!.weekend}
						/>{m.mon_quiet_weekend_label()}
					</label>
					<label class="inline-flex items-center gap-1">
						<input
							type="checkbox"
							bind:checked={form.quiet!.uptimeAlways}
						/>{m.mon_quiet_uptime_label()}
					</label>
				</div>
			{/if}
		</div>
		<div class="flex flex-col gap-2">
			<span class="flex items-center gap-2 text-[13px] font-semibold">
				{m.mon_rule_escalation()}<EditionBadge edition="pro" />
			</span>
			{#if !channels.length}
				<p class="text-xs text-ink-muted">{m.mon_no_channels()}</p>
			{/if}
			{#each form.steps ?? [] as s, i (i)}
				<div class="grid grid-cols-[28px_160px_minmax(0,1fr)_auto] items-center gap-2.5">
					<span
						class="grid size-6 place-items-center rounded-full bg-select text-xs font-semibold text-brand-blue"
					>
						{i + 1}
					</span>
					{#if i === 0}
						<select class="input" disabled aria-label={m.mon_rule_after()}>
							<option>{m.mon_dur_now()}</option>
						</select>
					{:else}
						<select class="input" bind:value={s.afterMinutes} aria-label={m.mon_rule_after()}>
							{#each afters as a (a)}<option value={a}>{m.mon_after_min({ n: a })}</option>{/each}
						</select>
					{/if}
					<select class="input" bind:value={s.channelId} aria-label={m.mon_rule_channel()}>
						{#each channels as c (c.id)}<option value={c.id}>{channelText(c)}</option>{/each}
					</select>
					{#if i > 0}
						<button
							type="button"
							class="grid size-8 place-items-center rounded text-ink-muted hover:bg-page"
							aria-label={m.mon_rule_step_remove()}
							onclick={() => (form.steps = (form.steps ?? []).filter((_, j) => j !== i))}
						>
							<X class="size-4" aria-hidden="true" />
						</button>
					{:else}<span></span>{/if}
				</div>
			{/each}
			{#if pro && channels.length && (form.steps?.length ?? 0) < 5}
				<button
					type="button"
					class="btn btn-ghost btn-sm self-start"
					onclick={() =>
						(form.steps = [
							...(form.steps ?? []),
							{
								afterMinutes: Math.max(15, ((form.steps ?? []).at(-1)?.afterMinutes ?? 0) + 15),
								channelId: channels[0]!.id
							} satisfies AlertStep
						])}
				>
					<Plus class="size-3.5" aria-hidden="true" />{m.mon_rule_step_add()}
				</button>
			{/if}
			<p class="text-xs text-ink-muted">{m.mon_rule_ack_hint()}</p>
		</div>
	</form>
	<div
		class="flex flex-wrap items-center justify-between gap-2 border-t border-line bg-[#f8fafc] px-5 py-4"
	>
		<span class="text-[13px] text-ink-muted">
			{rule ? m.mon_rule_triggered({ n: rule.triggered30d }) : ''}
		</span>
		<span class="flex flex-wrap gap-2">
			{#if rule}
				<button type="button" class="btn btn-ghost" onclick={remove}>{m.mon_delete()}</button>
				<button type="button" class="btn btn-neutral" onclick={testAlert}>
					{m.mon_rule_test()}
				</button>
			{/if}
			<button type="submit" form="alert-rule-form" class="btn btn-primary" disabled={busy}>
				{m.mon_save()}
			</button>
		</span>
	</div>
</section>
