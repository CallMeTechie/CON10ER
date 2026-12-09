<script lang="ts">
	import { untrack } from 'svelte';
	import JobTargetForm from './JobTargetForm.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		canStartJobType,
		jobTypeDescription,
		jobTypeLabel,
		type Job,
		type JobTarget,
		type JobTypeInfo
	} from '#lib/jobs.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		environments,
		jobTypes,
		envId: preferredEnv = '',
		onstarted
	}: {
		open?: boolean;
		environments: Environment[] | undefined;
		jobTypes: JobTypeInfo[] | undefined;
		/** Host to preselect. */
		envId?: string;
		onstarted: (job: Job) => void;
	} = $props();

	const uid = $props.id();
	let envId = $state('');
	let type = $state('');
	let target = $state<JobTarget>({});
	let valid = $state(false);
	let busy = $state(false);
	let failure = $state('');

	const hosts = $derived((environments ?? []).filter((e) => session.canEnv('job:manage', e.id)));
	const types = $derived((jobTypes ?? []).filter((t) => envId && canStartJobType(t, envId)));
	const info = $derived(types.find((t) => t.name === type));
	const env = $derived(environments?.find((e) => e.id === envId));

	$effect(() => {
		if (!open) return;
		untrack(() => {
			const list = hosts;
			envId =
				list.find((e) => e.id === preferredEnv)?.id ??
				(list.find((e) => e.status === 'online') ?? list[0])?.id ??
				'';
			type = '';
			failure = '';
		});
	});

	// Keep the type valid for the chosen host.
	$effect(() => {
		if (type && !types.some((t) => t.name === type)) type = '';
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!envId || !type || !valid) return;
		busy = true;
		failure = '';
		try {
			const job = await call(api.POST('/jobs', { body: { type, environmentId: envId, target } }));
			open = false;
			onstarted(job);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.jobs_new_title()} description={m.jobs_new_description()} size="lg">
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if hosts.length === 0}
			<Notice kind="info">{m.jobs_new_no_hosts()}</Notice>
		{:else}
			<div class="grid gap-4 sm:grid-cols-2">
				<div class="flex flex-col gap-1.5">
					<label for="{uid}-env" class="text-sm font-medium">{m.jobs_col_host()}</label>
					<select id="{uid}-env" class="input" bind:value={envId} disabled={busy}>
						{#each hosts as h (h.id)}
							<option value={h.id}>{h.name}</option>
						{/each}
					</select>
				</div>
				<div class="flex flex-col gap-1.5">
					<label for="{uid}-type" class="text-sm font-medium">{m.jobs_col_type()}</label>
					<select id="{uid}-type" class="input" bind:value={type} disabled={busy} required>
						<option value="" disabled>{m.jobs_field_type_pick()}</option>
						{#each types as t (t.name)}
							<option value={t.name}>{jobTypeLabel(t.name)}</option>
						{/each}
					</select>
				</div>
			</div>
			{#if env && env.status !== 'online'}
				<Notice kind="warning">{m.jobs_host_offline({ name: env.name })}</Notice>
			{/if}
			{#if info}
				<p class="text-sm text-ink-muted">{jobTypeDescription(info)}</p>
				<JobTargetForm {envId} {type} bind:target bind:valid disabled={busy} />
			{:else if types.length === 0 && envId}
				<Notice kind="info">{m.jobs_new_no_types()}</Notice>
			{/if}
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{uid}-form"
			class="btn btn-primary"
			disabled={busy || !envId || !type || !valid}
		>
			{m.jobs_start()}
		</button>
	{/snippet}
</Modal>
