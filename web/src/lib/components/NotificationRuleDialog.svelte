<script lang="ts">
	import { X } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import StatusChip from './StatusChip.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		NOTIFY_SEVERITIES,
		eventGroup,
		eventLabel,
		notifySeverityLabel,
		notifySeverityTone,
		type NotificationChannel,
		type NotificationEventInfo,
		type NotificationRule,
		type NotificationSeverity
	} from '#lib/notify.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		rule,
		channelId,
		channels,
		events,
		environments,
		onsaved
	}: {
		open?: boolean;
		/** Rule to edit; undefined creates one for `channelId`. */
		rule?: NotificationRule;
		channelId?: string;
		channels: NotificationChannel[];
		events: NotificationEventInfo[] | undefined;
		environments: Environment[] | undefined;
		onsaved: (r: NotificationRule) => void;
	} = $props();

	const uid = $props.id();

	let channel = $state('');
	let selected = $state<string[]>([]);
	let envs = $state<string[]>([]);
	let minSeverity = $state<NotificationSeverity | ''>('');
	let enabled = $state(true);
	let busy = $state(false);
	let failure = $state('');

	$effect(() => {
		if (!open) return;
		untrack(() => {
			failure = '';
			channel = rule?.channelId ?? channelId ?? channels[0]?.id ?? '';
			selected = rule ? [...rule.events] : [];
			envs = rule ? [...rule.environments] : [];
			minSeverity = rule?.minSeverity ?? '';
			enabled = rule?.enabled ?? true;
		});
	});

	const groups = $derived.by(() => {
		const map = new Map<string, NotificationEventInfo[]>();
		for (const e of events ?? []) {
			const g = eventGroup(e.name);
			map.set(g, [...(map.get(g) ?? []), e]);
		}
		return [...map.entries()];
	});

	const all = $derived(selected.includes('*'));
	const known = $derived(
		new Set([...(events ?? []).map((e) => e.name), '*', ...groups.map(([g]) => `${g}.*`)])
	);
	const extra = $derived(selected.filter((p) => !known.has(p)));

	function toggle(pattern: string, on: boolean) {
		const without = selected.filter((p) => p !== pattern);
		selected = on ? [...without, pattern] : without;
	}

	function toggleGroup(group: string, on: boolean) {
		// The wildcard replaces the single events of the group.
		const prefix = `${group}.`;
		const rest = selected.filter((p) => p !== `${group}.*` && !p.startsWith(prefix));
		selected = on ? [...rest, `${group}.*`] : rest;
	}

	function toggleEnv(id: string, on: boolean) {
		envs = on ? [...envs.filter((e) => e !== id), id] : envs.filter((e) => e !== id);
	}

	const ready = $derived(!!channel && selected.length > 0 && !busy);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!ready) return;
		busy = true;
		failure = '';
		const body = {
			channelId: channel,
			events: all ? ['*'] : selected,
			environments: envs,
			minSeverity: minSeverity || undefined,
			enabled
		};
		try {
			const saved = rule
				? await call(
						api.PUT('/notification-rules/{ruleId}', { params: { path: { ruleId: rule.id } }, body })
					)
				: await call(api.POST('/notification-rules', { body }));
			open = false;
			onsaved(saved);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={rule ? m.notify_rule_edit_title() : m.notify_rule_new_title()}
	description={m.notify_rule_description()}
	size="lg"
>
	<form id="{uid}-form" class="flex flex-col gap-5" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div class="flex flex-col gap-1.5">
			<label for="{uid}-channel" class="text-sm font-medium">{m.notify_rule_channel()}</label>
			<select id="{uid}-channel" class="input" bind:value={channel} disabled={busy}>
				{#each channels as c (c.id)}
					<option value={c.id}>{c.name}</option>
				{/each}
			</select>
		</div>

		<fieldset class="flex flex-col gap-3 rounded-lg border border-line p-4">
			<legend class="px-1 text-sm font-semibold">{m.notify_rule_events()}</legend>
			<label class="flex items-start gap-3 text-sm">
				<input
					type="checkbox"
					class="mt-0.5 size-4 accent-brand-blue"
					checked={all}
					disabled={busy}
					onchange={(e) => (selected = e.currentTarget.checked ? ['*'] : [])}
				/>
				<span>
					<span class="font-medium">{m.notify_events_all()}</span>
					<span class="block text-ink-muted">{m.notify_events_all_hint()}</span>
				</span>
			</label>
			{#each groups as [group, list] (group)}
				{@const wildcard = all || selected.includes(`${group}.*`)}
				<div class="flex flex-col gap-2 border-t border-line-soft pt-3">
					{#if list.length > 1}
						<label class="flex items-center gap-3 text-sm {all ? 'opacity-60' : ''}">
							<input
								type="checkbox"
								class="size-4 accent-brand-blue"
								checked={wildcard}
								disabled={busy || all}
								onchange={(e) => toggleGroup(group, e.currentTarget.checked)}
							/>
							<span class="font-medium">
								{m.notify_events_group({ group })}
								<code class="ml-1 text-xs text-ink-faint">{group}.*</code>
							</span>
						</label>
					{/if}
					<ul class="flex flex-col gap-2 {list.length > 1 ? 'ml-7' : ''}">
						{#each list as ev (ev.name)}
							<li>
								<label
									class="flex items-start gap-3 text-sm {all || (wildcard && list.length > 1)
										? 'opacity-60'
										: ''}"
								>
									<input
										type="checkbox"
										class="mt-0.5 size-4 accent-brand-blue"
										checked={wildcard || selected.includes(ev.name)}
										disabled={busy || all || (wildcard && list.length > 1)}
										onchange={(e) => {
											if (!e.currentTarget.checked && selected.includes(`${group}.*`))
												toggleGroup(group, false);
											toggle(ev.name, e.currentTarget.checked);
										}}
									/>
									<span class="flex flex-wrap items-center gap-2">
										<span>{eventLabel(ev.name, ev.description)}</span>
										<code class="text-xs text-ink-faint">{ev.name}</code>
										<StatusChip
											small
											tone={notifySeverityTone(ev.severity)}
											label={notifySeverityLabel(ev.severity)}
										/>
									</span>
								</label>
							</li>
						{/each}
					</ul>
				</div>
			{/each}
			{#if extra.length}
				<div class="flex flex-wrap items-center gap-2 border-t border-line-soft pt-3 text-sm">
					<span class="text-ink-muted">{m.notify_events_other()}</span>
					{#each extra as p (p)}
						<span
							class="inline-flex items-center gap-1 rounded-full bg-chip-neutral px-2 py-0.5 font-mono text-xs"
						>
							{p}
							<button
								type="button"
								class="grid size-4 place-items-center rounded-full hover:bg-line"
								aria-label={m.notify_pattern_remove({ pattern: p })}
								onclick={() => toggle(p, false)}
							>
								<X class="size-3" aria-hidden="true" />
							</button>
						</span>
					{/each}
				</div>
			{/if}
			{#if selected.length === 0}
				<p class="text-xs font-medium text-danger-ink">{m.notify_events_none()}</p>
			{/if}
		</fieldset>

		<fieldset class="flex flex-col gap-2 rounded-lg border border-line p-4">
			<legend class="px-1 text-sm font-semibold">{m.notify_rule_envs()}</legend>
			<p class="text-xs text-ink-faint">{m.notify_rule_envs_hint()}</p>
			<div class="grid gap-2 sm:grid-cols-2">
				{#each environments ?? [] as env (env.id)}
					<label class="flex items-center gap-3 text-sm">
						<input
							type="checkbox"
							class="size-4 accent-brand-blue"
							checked={envs.includes(env.id)}
							disabled={busy}
							onchange={(e) => toggleEnv(env.id, e.currentTarget.checked)}
						/>
						{env.name}
					</label>
				{/each}
			</div>
		</fieldset>

		<div class="grid gap-4 sm:grid-cols-2">
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-sev" class="text-sm font-medium">{m.notify_rule_min_severity()}</label>
				<select id="{uid}-sev" class="input" bind:value={minSeverity} disabled={busy}>
					<option value="">{m.notify_rule_any_severity()}</option>
					{#each NOTIFY_SEVERITIES as s (s)}
						<option value={s}>{m.scans_at_least({ severity: notifySeverityLabel(s) })}</option>
					{/each}
				</select>
			</div>
			<label class="flex items-start gap-3 self-end pb-2 text-sm">
				<input
					type="checkbox"
					class="mt-0.5 size-4 accent-brand-blue"
					bind:checked={enabled}
					disabled={busy}
				/>
				<span class="font-medium">{m.notify_rule_enabled()}</span>
			</label>
		</div>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={!ready}>
			{rule ? m.common_save() : m.notify_rule_create()}
		</button>
	{/snippet}
</Modal>
