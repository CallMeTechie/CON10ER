<script lang="ts">
	import { Plus, Trash2 } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import Notice from './Notice.svelte';
	import {
		api,
		call,
		errorMessage,
		type ContainerSummary,
		type ImageSummary,
		type StackSummary
	} from '#lib/api/client.ts';
	import type { JobTarget } from '#lib/jobs.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		envId,
		type,
		initial,
		target = $bindable({}),
		valid = $bindable(false),
		disabled = false
	}: {
		envId: string;
		type: string;
		/** Target to start from, e.g. of a schedule being edited. */
		initial?: JobTarget;
		target?: JobTarget;
		valid?: boolean;
		disabled?: boolean;
	} = $props();

	const uid = $props.id();

	// Fields of all known types; only those of the selected type are used.
	let image = $state('');
	let allImages = $state(false);
	let scanner = $state('');
	let stackId = $state('');
	let pruneContainers = $state(false);
	let pruneImages = $state(false);
	let pruneAllImages = $state(false);
	let pruneNetworks = $state(false);
	let pruneVolumes = $state(false);
	let deploy = $state(false);
	let force = $state(false);
	let pull = $state(false);
	let container = $state('');
	let args = $state<string[]>(['']);
	let user = $state('');
	let workdir = $state('');
	let timeout = $state<number | null>(300);
	let rawJson = $state('{}');

	const str = (v: unknown) => (typeof v === 'string' ? v : '');

	// Start from `initial` whenever the type or host changes.
	$effect(() => {
		void type;
		void envId;
		const t = untrack(() => initial) ?? {};
		image = str(t.image) || (Array.isArray(t.images) ? str(t.images[0]) : '');
		allImages = !!t.allImages;
		scanner = str(t.scanner);
		stackId = str(t.stackId);
		pruneContainers = !!t.containers;
		pruneImages = !!t.images && !Array.isArray(t.images);
		pruneAllImages = !!t.allImages;
		pruneNetworks = !!t.networks;
		pruneVolumes = !!t.volumes;
		deploy = !!t.deploy;
		force = !!t.force;
		pull = !!t.pull;
		container = str(t.container);
		args = Array.isArray(t.cmd) && t.cmd.length ? t.cmd.map(str) : [''];
		user = str(t.user);
		workdir = str(t.workdir);
		timeout = typeof t.timeoutSeconds === 'number' ? t.timeoutSeconds : 300;
		rawJson = JSON.stringify(t, null, 2);
	});

	// Choices from the host.
	let images = $state<ImageSummary[] | undefined>();
	let stacks = $state<StackSummary[] | undefined>();
	let containers = $state<ContainerSummary[] | undefined>();
	let loadFailure = $state('');

	const needsImages = $derived(type === 'scan');
	const needsStacks = $derived(
		type === 'image_update_check' || type === 'git_sync' || type === 'stack_update'
	);
	const needsContainers = $derived(type === 'container_exec');

	$effect(() => {
		const id = envId;
		const [ni, ns, nc] = [needsImages, needsStacks, needsContainers];
		loadFailure = '';
		if (!id) return;
		let stale = false;
		const fail = (err: unknown) => {
			if (!stale) loadFailure = errorMessage(err);
		};
		if (ni) {
			images = undefined;
			call(api.GET('/environments/{envId}/images', { params: { path: { envId: id } } }))
				.then((list) => !stale && (images = list))
				.catch(fail);
		}
		if (ns) {
			stacks = undefined;
			call(api.GET('/environments/{envId}/stacks', { params: { path: { envId: id } } }))
				.then((list) => !stale && (stacks = list.filter((s) => s.managed && s.id)))
				.catch(fail);
		}
		if (nc) {
			containers = undefined;
			call(api.GET('/environments/{envId}/containers', { params: { path: { envId: id } } }))
				.then((list) => !stale && (containers = list))
				.catch(fail);
		}
		return () => {
			stale = true;
		};
	});

	const imageTags = $derived(
		[...new Set((images ?? []).flatMap((i) => i.tags))].sort((a, b) => a.localeCompare(b))
	);
	const runningContainers = $derived(
		(containers ?? [])
			.filter((c) => c.state === 'running' || c.name === container)
			.sort((a, b) => a.name.localeCompare(b.name))
	);

	const timeoutNum = $derived(Number(timeout));
	const timeoutError = $derived(
		!Number.isInteger(timeoutNum) || timeoutNum < 1 || timeoutNum > 3600
			? m.jobs_exec_timeout_range()
			: undefined
	);

	const parsedRaw = $derived.by((): JobTarget | undefined => {
		try {
			const v: unknown = JSON.parse(rawJson || '{}');
			return v && typeof v === 'object' && !Array.isArray(v) ? (v as JobTarget) : undefined;
		} catch {
			return undefined;
		}
	});

	const result = $derived.by((): { target: JobTarget; valid: boolean } => {
		switch (type) {
			case 'scan': {
				const t: JobTarget = allImages ? { allImages: true } : { image };
				if (scanner) t.scanner = scanner;
				return { target: t, valid: allImages || !!image };
			}
			case 'image_update_check':
				return { target: stackId ? { stackId } : {}, valid: true };
			case 'system_prune': {
				const t: JobTarget = {};
				if (pruneContainers) t.containers = true;
				if (pruneImages) t.images = true;
				if (pruneImages && pruneAllImages) t.allImages = true;
				if (pruneNetworks) t.networks = true;
				if (pruneVolumes) t.volumes = true;
				return { target: t, valid: Object.keys(t).length > 0 };
			}
			case 'git_sync': {
				const t: JobTarget = { stackId };
				if (deploy) t.deploy = true;
				if (force) t.force = true;
				if (deploy && pull) t.pull = true;
				return { target: t, valid: !!stackId };
			}
			case 'stack_update': {
				const t: JobTarget = { stackId };
				if (force) t.force = true;
				return { target: t, valid: !!stackId };
			}
			case 'container_exec': {
				const cmd = [...args];
				while (cmd.length > 1 && cmd[cmd.length - 1] === '') cmd.pop();
				const t: JobTarget = { container, cmd, timeoutSeconds: timeoutNum };
				if (user.trim()) t.user = user.trim();
				if (workdir.trim()) t.workdir = workdir.trim();
				return {
					target: t,
					valid: !!container && !!cmd[0] && !timeoutError
				};
			}
		}
		return { target: parsedRaw ?? {}, valid: !!parsedRaw };
	});

	$effect(() => {
		target = result.target;
		valid = result.valid;
	});

	const can = (p: Parameters<typeof session.canEnv>[0]) => session.canEnv(p, envId);
</script>

{#snippet check(
	label: string,
	hint: string,
	value: boolean,
	set: (v: boolean) => void,
	enabled = true,
	indent = false
)}
	<label
		class="flex items-start gap-3 text-sm {enabled ? '' : 'opacity-50'} {indent ? 'ml-7' : ''}"
	>
		<input
			type="checkbox"
			class="mt-0.5 size-4 accent-brand-blue"
			checked={value}
			disabled={!enabled || disabled}
			onchange={(e) => set(e.currentTarget.checked)}
		/>
		<span>
			<span class="font-medium">{label}</span>
			{#if hint}<span class="block text-ink-muted">{hint}</span>{/if}
		</span>
	</label>
{/snippet}

{#snippet stackSelect(optional: boolean)}
	<div class="flex flex-col gap-1.5">
		<label for="{uid}-stack" class="text-sm font-medium">{m.jobs_field_stack()}</label>
		<select
			id="{uid}-stack"
			class="input"
			bind:value={stackId}
			{disabled}
			required={!optional}
			aria-describedby={optional ? `${uid}-stack-hint` : undefined}
		>
			{#if optional}
				<option value="">{m.jobs_field_stack_all()}</option>
			{:else}
				<option value="" disabled>{m.jobs_field_stack_pick()}</option>
			{/if}
			{#each stacks ?? [] as s (s.id)}
				<option value={s.id}>{s.name}</option>
			{/each}
			{#if stackId && stacks && !stacks.some((s) => s.id === stackId)}
				<option value={stackId}>{stackId}</option>
			{/if}
		</select>
		{#if optional}
			<p id="{uid}-stack-hint" class="text-xs text-ink-faint">{m.jobs_field_stack_hint()}</p>
		{/if}
		{#if stacks && stacks.length === 0}
			<p class="text-xs text-ink-faint">{m.jobs_no_stacks()}</p>
		{/if}
	</div>
{/snippet}

<div class="flex flex-col gap-4">
	{#if loadFailure}<Notice kind="warning">{loadFailure}</Notice>{/if}

	{#if type === 'scan'}
		{@render check(
			m.jobs_scan_all_images(),
			m.jobs_scan_all_images_hint(),
			allImages,
			(v) => (allImages = v)
		)}
		{#if !allImages}
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-image" class="text-sm font-medium">{m.jobs_field_image()}</label>
				<select id="{uid}-image" class="input" bind:value={image} {disabled} required>
					<option value="" disabled>{m.jobs_field_image_pick()}</option>
					{#each imageTags as t (t)}
						<option value={t}>{t}</option>
					{/each}
					{#if image && images && !imageTags.includes(image)}
						<option value={image}>{image}</option>
					{/if}
				</select>
			</div>
		{/if}
		<div class="flex flex-col gap-1.5">
			<label for="{uid}-scanner" class="text-sm font-medium">{m.scans_field_scanner()}</label>
			<select id="{uid}-scanner" class="input" bind:value={scanner} {disabled}>
				<option value="">{m.scans_scanner_host_default()}</option>
				<option value="grype">Grype</option>
				<option value="trivy">Trivy</option>
			</select>
		</div>
	{:else if type === 'image_update_check'}
		{@render stackSelect(true)}
	{:else if type === 'system_prune'}
		<fieldset class="flex flex-col gap-3">
			<legend class="mb-2 text-sm font-medium">{m.jobs_prune_what()}</legend>
			{@render check(
				m.jobs_prune_containers(),
				m.jobs_prune_containers_hint(),
				pruneContainers,
				(v) => (pruneContainers = v),
				can('container:remove')
			)}
			{@render check(
				m.jobs_prune_images(),
				m.jobs_prune_images_hint(),
				pruneImages,
				(v) => (pruneImages = v),
				can('image:manage')
			)}
			{@render check(
				m.jobs_prune_all_images(),
				m.jobs_prune_all_images_hint(),
				pruneAllImages,
				(v) => (pruneAllImages = v),
				pruneImages && can('image:manage'),
				true
			)}
			{@render check(
				m.jobs_prune_networks(),
				m.jobs_prune_networks_hint(),
				pruneNetworks,
				(v) => (pruneNetworks = v),
				can('network:manage')
			)}
			{@render check(
				m.jobs_prune_volumes(),
				m.jobs_prune_volumes_hint(),
				pruneVolumes,
				(v) => (pruneVolumes = v),
				can('volume:manage')
			)}
		</fieldset>
		{#if pruneVolumes}<Notice kind="error">{m.jobs_prune_volumes_warning()}</Notice>{/if}
	{:else if type === 'git_sync'}
		{@render stackSelect(false)}
		<fieldset class="flex flex-col gap-3">
			<legend class="sr-only">{m.jobs_options()}</legend>
			{@render check(
				m.jobs_git_deploy(),
				m.jobs_git_deploy_hint(),
				deploy,
				(v) => (deploy = v),
				can('stack:deploy')
			)}
			{@render check(
				m.jobs_git_pull(),
				m.jobs_git_pull_hint(),
				pull,
				(v) => (pull = v),
				deploy,
				true
			)}
			{@render check(m.jobs_git_force(), m.jobs_git_force_hint(), force, (v) => (force = v))}
		</fieldset>
	{:else if type === 'stack_update'}
		{@render stackSelect(false)}
		{@render check(m.jobs_update_force(), m.jobs_update_force_hint(), force, (v) => (force = v))}
	{:else if type === 'container_exec'}
		<div class="flex flex-col gap-1.5">
			<label for="{uid}-container" class="text-sm font-medium">{m.jobs_field_container()}</label>
			<select id="{uid}-container" class="input" bind:value={container} {disabled} required>
				<option value="" disabled>{m.jobs_field_container_pick()}</option>
				{#each runningContainers as c (c.id)}
					<option value={c.name}>{c.name} ({c.image})</option>
				{/each}
				{#if container && containers && !containers.some((c) => c.name === container)}
					<option value={container}>{container}</option>
				{/if}
			</select>
			<p class="text-xs text-ink-faint">{m.jobs_field_container_hint()}</p>
		</div>
		<fieldset class="flex flex-col gap-2" aria-describedby="{uid}-args-hint">
			<legend class="text-sm font-medium">{m.jobs_exec_args()}</legend>
			<p id="{uid}-args-hint" class="text-xs text-ink-faint">{m.jobs_exec_args_hint()}</p>
			<ol class="flex flex-col gap-2">
				{#each args as _, i (i)}
					<li class="flex items-center gap-2">
						<span class="w-6 text-right font-mono text-xs text-ink-faint" aria-hidden="true">
							{i}
						</span>
						<input
							class="input font-mono text-[13px]"
							aria-label={m.jobs_exec_arg_label({ index: i })}
							bind:value={args[i]}
							{disabled}
							autocomplete="off"
							spellcheck="false"
						/>
						<button
							type="button"
							class="btn-ghost grid size-8 shrink-0 place-items-center rounded-md text-danger-ink disabled:opacity-40"
							aria-label={m.jobs_exec_arg_remove({ index: i })}
							disabled={disabled || args.length === 1}
							onclick={() => (args = args.filter((__, j) => j !== i))}
						>
							<Trash2 class="size-4" aria-hidden="true" />
						</button>
					</li>
				{/each}
			</ol>
			<div class="flex flex-wrap gap-2">
				<button
					type="button"
					class="btn btn-secondary btn-sm"
					{disabled}
					onclick={() => (args = [...args, ''])}
				>
					<Plus class="size-3.5" aria-hidden="true" />{m.jobs_exec_arg_add()}
				</button>
				<button
					type="button"
					class="btn btn-ghost btn-sm"
					{disabled}
					onclick={() => (args = ['sh', '-c', args.join(' ').trim()])}
				>
					{m.jobs_exec_shell()}
				</button>
			</div>
		</fieldset>
		<div class="grid gap-4 sm:grid-cols-3">
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-user" class="text-sm font-medium">{m.jobs_exec_user()}</label>
				<input
					id="{uid}-user"
					class="input"
					bind:value={user}
					placeholder={m.jobs_exec_user_placeholder()}
					maxlength={64}
					autocomplete="off"
					{disabled}
				/>
			</div>
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-workdir" class="text-sm font-medium">{m.jobs_exec_workdir()}</label>
				<input
					id="{uid}-workdir"
					class="input font-mono text-[13px]"
					bind:value={workdir}
					placeholder="/"
					maxlength={1024}
					autocomplete="off"
					{disabled}
				/>
			</div>
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-timeout" class="text-sm font-medium">{m.jobs_exec_timeout()}</label>
				<input
					id="{uid}-timeout"
					class="input"
					type="number"
					min="1"
					max="3600"
					bind:value={timeout}
					aria-invalid={timeoutError ? 'true' : undefined}
					aria-describedby={timeoutError ? `${uid}-timeout-err` : undefined}
					{disabled}
				/>
				{#if timeoutError}
					<p id="{uid}-timeout-err" class="text-xs font-medium text-danger-ink">{timeoutError}</p>
				{/if}
			</div>
		</div>
	{:else}
		<div class="flex flex-col gap-1.5">
			<label for="{uid}-raw" class="text-sm font-medium">{m.jobs_field_target_json()}</label>
			<textarea
				id="{uid}-raw"
				class="input min-h-32 font-mono text-[13px]"
				bind:value={rawJson}
				spellcheck="false"
				aria-invalid={parsedRaw ? undefined : 'true'}
				{disabled}></textarea>
			{#if !parsedRaw}
				<p class="text-xs font-medium text-danger-ink">{m.jobs_field_target_json_invalid()}</p>
			{/if}
		</div>
	{/if}
</div>
