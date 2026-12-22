<script lang="ts">
	import { isCloud, pickable } from '#lib/cloudenv.ts';
	import { untrack } from 'svelte';
	import CronField from './CronField.svelte';
	import JobTargetForm from './JobTargetForm.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		browserTimeZone,
		canStartJobType,
		jobTypeDescription,
		jobTypeLabel,
		timeZones,
		type JobTarget,
		type JobTypeInfo,
		type Schedule
	} from '#lib/jobs.ts';
	import { session } from '#lib/session.svelte.ts';
	import { getLocale, m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		environments,
		jobTypes,
		schedule,
		envId: preferredEnv = '',
		onsaved
	}: {
		open?: boolean;
		environments: Environment[] | undefined;
		jobTypes: JobTypeInfo[] | undefined;
		/** Schedule to edit; undefined creates a new one. */
		schedule?: Schedule;
		envId?: string;
		onsaved: (s: Schedule) => void;
	} = $props();

	const uid = $props.id();
	const zones = timeZones();

	let name = $state('');
	let envId = $state('');
	let type = $state('');
	let target = $state<JobTarget>({});
	let initial = $state<JobTarget | undefined>();
	let targetValid = $state(false);
	let cron = $state('');
	let cronValid = $state(false);
	let timezone = $state('UTC');
	let jitter = $state<number | null>(0);
	let enabled = $state(true);
	let busy = $state(false);
	let failure = $state('');

	const editing = $derived(!!schedule);
	const hosts = $derived(pickable(environments).filter((e) => session.canEnv('job:manage', e.id)));
	/** Jobs CON10ER Cloud runs; scans, pruning and own backups are for hosts. */
	const CLOUD_JOBS = ['image_update_check', 'git_sync', 'stack_update', 'container_exec'];
	const inCloud = $derived(isCloud(environments?.find((e) => e.id === envId)));
	const types = $derived(
		(jobTypes ?? []).filter(
			(t) =>
				envId && (editing || canStartJobType(t, envId)) && (!inCloud || CLOUD_JOBS.includes(t.name))
		)
	);
	const info = $derived(types.find((t) => t.name === type));

	$effect(() => {
		if (!open) return;
		untrack(() => {
			failure = '';
			if (schedule) {
				name = schedule.name;
				envId = schedule.environmentId;
				type = schedule.jobType;
				initial = schedule.target;
				cron = schedule.cron;
				timezone = schedule.timezone || 'UTC';
				jitter = schedule.jitterSeconds;
				enabled = schedule.enabled;
			} else {
				name = '';
				envId =
					hosts.find((e) => e.id === preferredEnv)?.id ??
					(hosts.find((e) => e.status === 'online') ?? hosts[0])?.id ??
					'';
				type = '';
				initial = undefined;
				cron = '0 3 * * *';
				timezone = browserTimeZone();
				jitter = 0;
				enabled = true;
			}
		});
	});

	$effect(() => {
		if (!editing && type && !types.some((t) => t.name === type)) type = '';
	});

	const jitterNum = $derived(Number(jitter ?? 0));
	const jitterError = $derived(
		!Number.isInteger(jitterNum) || jitterNum < 0 || jitterNum > 86400
			? m.schedules_jitter_range()
			: undefined
	);
	const nameError = $derived(name.trim().length > 100 ? m.schedules_name_too_long() : undefined);
	const ready = $derived(
		!!name.trim() &&
			!nameError &&
			!!envId &&
			!!type &&
			targetValid &&
			cronValid &&
			!jitterError &&
			!busy
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!ready) return;
		busy = true;
		failure = '';
		const lang = getLocale() === 'en' ? 'en' : 'de';
		try {
			const common = {
				name: name.trim(),
				target,
				cron: cron.trim(),
				timezone,
				jitterSeconds: jitterNum,
				enabled
			};
			const saved = schedule
				? await call(
						api.PUT('/schedules/{scheduleId}', {
							params: { path: { scheduleId: schedule.id }, query: { lang } },
							body: common
						})
					)
				: await call(
						api.POST('/schedules', {
							params: { query: { lang } },
							body: { ...common, jobType: type, environmentId: envId }
						})
					);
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
	title={schedule ? m.schedules_edit_title({ name: schedule.name }) : m.schedules_new_title()}
	size="lg"
>
	<form id="{uid}-form" class="flex flex-col gap-5" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if !editing && hosts.length === 0}
			<Notice kind="info">{m.jobs_new_no_hosts()}</Notice>
		{/if}
		<div class="flex flex-col gap-1.5">
			<label for="{uid}-name" class="text-sm font-medium">{m.col_name()}</label>
			<input
				id="{uid}-name"
				class="input"
				bind:value={name}
				maxlength={100}
				autocomplete="off"
				required
				disabled={busy}
				aria-invalid={nameError ? 'true' : undefined}
			/>
			{#if nameError}<p class="text-xs font-medium text-danger-ink">{nameError}</p>{/if}
		</div>
		<div class="grid gap-4 sm:grid-cols-2">
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-env" class="text-sm font-medium">{m.jobs_col_host()}</label>
				<select id="{uid}-env" class="input" bind:value={envId} disabled={busy || editing}>
					{#each editing ? (environments ?? []) : hosts as h (h.id)}
						<option value={h.id}>{h.name}</option>
					{/each}
				</select>
			</div>
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-type" class="text-sm font-medium">{m.jobs_col_type()}</label>
				<select id="{uid}-type" class="input" bind:value={type} disabled={busy || editing} required>
					<option value="" disabled>{m.jobs_field_type_pick()}</option>
					{#each types as t (t.name)}
						<option value={t.name}>{jobTypeLabel(t.name)}</option>
					{/each}
					{#if editing && !types.some((t) => t.name === type)}
						<option value={type}>{jobTypeLabel(type)}</option>
					{/if}
				</select>
			</div>
		</div>
		{#if editing}
			<p class="-mt-2 text-xs text-ink-faint">{m.schedules_fixed_hint()}</p>
		{/if}

		{#if type && envId}
			<fieldset class="flex flex-col gap-3 rounded-lg border border-line p-4">
				<legend class="px-1 text-sm font-semibold">{m.schedules_section_target()}</legend>
				{#if info}<p class="text-sm text-ink-muted">{jobTypeDescription(info)}</p>{/if}
				<JobTargetForm
					{envId}
					{type}
					{initial}
					bind:target
					bind:valid={targetValid}
					disabled={busy}
				/>
			</fieldset>
		{/if}

		<fieldset class="flex flex-col gap-4 rounded-lg border border-line p-4">
			<legend class="px-1 text-sm font-semibold">{m.schedules_section_timing()}</legend>
			<CronField bind:value={cron} {timezone} bind:valid={cronValid} disabled={busy} />
			<div class="grid gap-4 sm:grid-cols-2">
				<div class="flex flex-col gap-1.5">
					<label for="{uid}-tz" class="text-sm font-medium">{m.schedules_field_timezone()}</label>
					<select id="{uid}-tz" class="input" bind:value={timezone} disabled={busy}>
						{#each zones as z (z)}
							<option value={z}>{z}</option>
						{/each}
						{#if !zones.includes(timezone)}<option value={timezone}>{timezone}</option>{/if}
					</select>
				</div>
				<div class="flex flex-col gap-1.5">
					<label for="{uid}-jitter" class="text-sm font-medium">{m.schedules_field_jitter()}</label>
					<input
						id="{uid}-jitter"
						class="input"
						type="number"
						min="0"
						max="86400"
						bind:value={jitter}
						disabled={busy}
						aria-invalid={jitterError ? 'true' : undefined}
						aria-describedby="{uid}-jitter-hint"
					/>
					<p
						id="{uid}-jitter-hint"
						class="text-xs {jitterError ? 'font-medium text-danger-ink' : 'text-ink-faint'}"
					>
						{jitterError ?? m.schedules_jitter_hint()}
					</p>
				</div>
			</div>
			<label class="flex items-start gap-3 text-sm">
				<input
					type="checkbox"
					class="mt-0.5 size-4 accent-brand-blue"
					bind:checked={enabled}
					disabled={busy}
				/>
				<span>
					<span class="font-medium">{m.schedules_field_enabled()}</span>
					<span class="block text-ink-muted">{m.schedules_field_enabled_hint()}</span>
				</span>
			</label>
		</fieldset>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={!ready}>
			{schedule ? m.common_save() : m.schedules_create()}
		</button>
	{/snippet}
</Modal>
