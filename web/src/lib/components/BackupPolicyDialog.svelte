<script lang="ts">
	import { untrack } from 'svelte';
	import { ArrowDown, ArrowUp, Plus, Trash2 } from '@lucide/svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type ContainerSummary,
		type Environment,
		type StackSummary,
		type VolumeSummary
	} from '#lib/api/client.ts';
	import {
		describeRetention,
		hasRetention,
		retentionCounts,
		type BackupHook,
		type BackupPolicy,
		type BackupPolicyRequest,
		type BackupRepository,
		type BackupRetention,
		type BackupBindMount,
		type BackupSource
	} from '#lib/backups.ts';
	import { getLocale, m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';

	let {
		open = $bindable(false),
		policy,
		environments,
		repositories,
		onsaved,
		ondelete
	}: {
		open?: boolean;
		/** Policy to edit; undefined to create one. */
		policy?: BackupPolicy;
		/** Hosts the user may manage backups on. */
		environments: Environment[];
		repositories: BackupRepository[];
		onsaved: (p: BackupPolicy) => void;
		/** Offered when editing: closes the dialog and asks for confirmation. */
		ondelete?: (p: BackupPolicy) => void;
	} = $props();

	interface HookRow {
		key: number;
		when: BackupHook['when'];
		kind: BackupHook['kind'];
		container: string;
		command: string;
		timeout: string;
	}

	let name = $state('');
	let environmentId = $state('');
	let repositoryId = $state('');
	let volumes = $state<string[]>([]);
	let stackIds = $state<string[]>([]);
	/** Selected bind mounts as "<stackId>|<host path>". */
	let binds = $state<string[]>([]);
	let database = $state(false);
	let beforeUpdate = $state(true);
	let hooks = $state<HookRow[]>([]);
	let tags = $state('');
	let excludes = $state('');
	let retention = $state<Record<string, string>>({});
	let prune = $state(false);
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);
	let nextKey = 0;

	// Volumes, stacks and containers of the selected host.
	let hostVolumes = $state<VolumeSummary[] | undefined>();
	let hostStacks = $state<StackSummary[]>([]);
	let hostContainers = $state<ContainerSummary[]>([]);
	let hostBinds = $state<{ stack: StackSummary; mount: BackupBindMount }[]>([]);
	let hostFailure = $state('');

	const editing = $derived(!!policy);
	const formId = $props.id();

	/** Splits a command line into arguments; quotes group words, no shell is involved. */
	function splitArgs(line: string): string[] {
		const out: string[] = [];
		let cur = '';
		let quote = '';
		let has = false;
		for (const ch of line) {
			if (quote) {
				if (ch === quote) quote = '';
				else cur += ch;
			} else if (ch === '"' || ch === "'") {
				quote = ch;
				has = true;
			} else if (/\s/.test(ch)) {
				if (has || cur) out.push(cur);
				cur = '';
				has = false;
			} else {
				cur += ch;
			}
		}
		if (has || cur) out.push(cur);
		return out;
	}

	function joinArgs(args: string[] | undefined): string {
		return (args ?? []).map((a) => (/[\s"']/.test(a) || a === '' ? `'${a}'` : a)).join(' ');
	}

	$effect(() => {
		if (!open) return;
		const p = untrack(() => policy);
		const envs = untrack(() => environments);
		name = p?.name ?? '';
		environmentId = p?.environmentId ?? envs[0]?.id ?? '';
		repositoryId = p?.repositoryId ?? '';
		volumes = p?.sources.filter((s) => s.type === 'volume').map((s) => s.name ?? '') ?? [];
		stackIds = p?.sources.filter((s) => s.type === 'stack').map((s) => s.stackId ?? '') ?? [];
		binds =
			p?.sources
				.filter((s) => s.type === 'bindMount')
				.map((s) => `${s.stackId ?? ''}|${s.path ?? ''}`) ?? [];
		const db = p?.sources.find((s) => s.type === 'database');
		database = !!db;
		beforeUpdate = db ? !!db.beforeUpdate : true;
		hooks =
			p?.hooks.map((h) => ({
				key: nextKey++,
				when: h.when,
				kind: h.kind,
				container: h.container,
				command: joinArgs(h.command),
				timeout: h.timeoutSeconds ? String(h.timeoutSeconds) : ''
			})) ?? [];
		tags = p?.tags.join(', ') ?? '';
		excludes = p?.excludes.join('\n') ?? '';
		const r: Record<string, string> = {};
		for (const [k, v] of Object.entries(p?.retention ?? (p ? {} : { keepDaily: 7, keepWeekly: 4 })))
			if (v != null) r[k] = String(v);
		retention = r;
		prune = p?.prune ?? false;
		failure = '';
		touched = false;
	});

	// Repositories usable on the selected host: unbound or bound to it.
	const usableRepos = $derived(
		repositories.filter((r) => !r.environmentId || r.environmentId === environmentId)
	);
	$effect(() => {
		if (open && repositoryId && !usableRepos.some((r) => r.id === repositoryId) && !editing)
			repositoryId = '';
		if (open && !repositoryId && usableRepos.length === 1) repositoryId = usableRepos[0]!.id;
	});

	async function loadHost(envId: string) {
		hostVolumes = undefined;
		hostBinds = [];
		hostFailure = '';
		try {
			const [v, s, c] = await Promise.all([
				call(api.GET('/environments/{envId}/volumes', { params: { path: { envId } } })),
				session.canEnv('stack:read', envId)
					? call(api.GET('/environments/{envId}/stacks', { params: { path: { envId } } })).catch(
							() => []
						)
					: Promise.resolve([]),
				session.canEnv('container:read', envId)
					? call(
							api.GET('/environments/{envId}/containers', {
								params: { path: { envId }, query: { all: true } }
							})
						).catch(() => [])
					: Promise.resolve([])
			]);
			if (envId !== environmentId) return;
			// CON10ER's own restic cache is no backup source.
			hostVolumes = v
				.filter((x) => x.name !== 'con10er-restic-cache')
				.sort((a, b) => a.name.localeCompare(b.name));
			hostStacks = s.filter((x) => x.managed && x.id);
			hostContainers = c;
			const lists = await Promise.all(
				hostStacks.map((st) =>
					call(
						api.GET('/backup-bind-mounts', {
							params: { query: { environmentId: envId, stackId: st.id! } }
						})
					)
						.then((list) => list.map((mount) => ({ stack: st, mount })))
						.catch(() => [])
				)
			);
			if (envId !== environmentId) return;
			hostBinds = lists.flat();
		} catch (err) {
			if (envId !== environmentId) return;
			hostVolumes = [];
			hostFailure = errorMessage(err);
		}
	}

	$effect(() => {
		if (open && environmentId) void loadHost(environmentId);
	});

	/** Volumes picked earlier that the host does not have (any more). */
	const missingVolumes = $derived(
		hostVolumes ? volumes.filter((v) => !hostVolumes!.some((h) => h.name === v)) : []
	);

	function toggle(list: string[], value: string, on: boolean): string[] {
		return on ? [...new Set([...list, value])] : list.filter((x) => x !== value);
	}

	function addHook() {
		hooks.push({
			key: nextKey++,
			when: 'before',
			kind: 'exec',
			container: '',
			command: '',
			timeout: ''
		});
	}

	function moveHook(i: number, d: number) {
		const j = i + d;
		if (j < 0 || j >= hooks.length) return;
		const copy = [...hooks];
		[copy[i], copy[j]] = [copy[j]!, copy[i]!];
		hooks = copy;
	}

	const retentionValue = $derived.by((): BackupRetention | undefined => {
		const r: BackupRetention = {};
		for (const [k] of retentionCounts) {
			const n = Number.parseInt(retention[k] ?? '', 10);
			if (n > 0) r[k] = n;
		}
		if (retention.keepWithin?.trim()) r.keepWithin = retention.keepWithin.trim();
		return hasRetention(r) ? r : undefined;
	});
	const retentionText = $derived(describeRetention(retentionValue));

	const errors = $derived.by(() => {
		const e: Record<string, string | undefined> = {};
		if (!touched) return e;
		if (!name.trim()) e.name = m.backup_field_required();
		if (!environmentId) e.env = m.backup_field_required();
		if (!repositoryId) e.repo = m.backup_field_required();
		if (!database && !volumes.length && !stackIds.length && !binds.length)
			e.sources = m.backup_sources_required();
		if (retention.keepWithin?.trim() && !/^(\d+[yMdh])+$/.test(retention.keepWithin.trim()))
			e.keepWithin = m.backup_keep_within_invalid();
		hooks.forEach((h, i) => {
			if (!h.container.trim()) e[`hook${i}`] = m.backup_hook_container_required();
			else if (h.kind === 'exec' && !splitArgs(h.command).length)
				e[`hook${i}`] = m.backup_hook_command_required();
		});
		return e;
	});

	async function submit(ev: SubmitEvent) {
		ev.preventDefault();
		touched = true;
		if (Object.values(errors).some(Boolean)) return;
		busy = true;
		failure = '';
		const sources: BackupSource[] = database
			? [{ type: 'database', beforeUpdate }]
			: [
					...volumes.map((v) => ({ type: 'volume' as const, name: v })),
					...stackIds.map((id) => ({ type: 'stack' as const, stackId: id })),
					...binds.map((b) => {
						const [stackId, ...rest] = b.split('|');
						return { type: 'bindMount' as const, stackId, path: rest.join('|') };
					})
				];
		const body: BackupPolicyRequest = {
			name: name.trim(),
			environmentId,
			repositoryId,
			sources,
			hooks: (database ? [] : hooks).map((h) => ({
				when: h.when,
				kind: h.kind,
				container: h.container.trim(),
				command: h.kind === 'exec' ? splitArgs(h.command) : undefined,
				timeoutSeconds:
					Number.parseInt(h.timeout, 10) > 0 ? Number.parseInt(h.timeout, 10) : undefined
			})),
			tags: tags
				.split(/[,\s]+/)
				.map((t) => t.trim())
				.filter(Boolean),
			excludes: database
				? []
				: excludes
						.split('\n')
						.map((x) => x.trim())
						.filter(Boolean),
			retention: retentionValue,
			prune: retentionValue ? prune : false
		};
		const lang = getLocale() === 'en' ? 'en' : 'de';
		try {
			const saved = policy
				? await call(
						api.PUT('/backup-policies/{policyId}', {
							params: { path: { policyId: policy.id }, query: { lang } },
							body
						})
					)
				: await call(api.POST('/backup-policies', { params: { query: { lang } }, body }));
			onsaved(saved);
			open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const title = $derived(
		policy ? m.backup_policy_edit_title({ name: policy.name }) : m.backup_policy_create_title()
	);
	const retentionLabels: Record<string, () => string> = {
		keepLast: m.backup_field_keep_last,
		keepHourly: m.backup_field_keep_hourly,
		keepDaily: m.backup_field_keep_daily,
		keepWeekly: m.backup_field_keep_weekly,
		keepMonthly: m.backup_field_keep_monthly,
		keepYearly: m.backup_field_keep_yearly
	};
</script>

<Modal bind:open size="xl" {title}>
	<form id={formId} class="flex flex-col gap-5" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<fieldset class="flex flex-col gap-4" disabled={busy}>
			<legend class="sr-only">{title}</legend>
			<div class="grid gap-4 sm:grid-cols-3">
				<Field
					label={m.backup_field_name()}
					error={errors.name}
					bind:value={name}
					maxlength={100}
					autocomplete="off"
					required
				/>
				<div class="flex flex-col gap-1.5">
					<label for="{formId}-env" class="text-sm font-medium">{m.backup_field_host()}</label>
					<select
						id="{formId}-env"
						class="input"
						bind:value={environmentId}
						disabled={editing}
						aria-invalid={errors.env ? 'true' : undefined}
					>
						{#each environments as e (e.id)}
							<option value={e.id}>{e.name}</option>
						{/each}
					</select>
					{#if editing}<p class="text-xs text-ink-faint">{m.backup_policy_host_fixed()}</p>{/if}
				</div>
				<div class="flex flex-col gap-1.5">
					<label for="{formId}-repo" class="text-sm font-medium">
						{m.backup_field_repository()}
					</label>
					<select
						id="{formId}-repo"
						class="input"
						bind:value={repositoryId}
						aria-invalid={errors.repo ? 'true' : undefined}
						aria-describedby={errors.repo ? `${formId}-repo-err` : undefined}
					>
						<option value="" disabled>{m.backup_choose()}</option>
						{#each usableRepos as r (r.id)}
							<option value={r.id}>{r.name}</option>
						{/each}
					</select>
					{#if errors.repo}
						<p id="{formId}-repo-err" class="text-xs font-medium text-danger-ink">{errors.repo}</p>
					{/if}
					{#if !usableRepos.length}
						<p class="text-xs text-ink-faint">{m.backup_policy_no_repos()}</p>
					{/if}
				</div>
			</div>

			<!-- Sources -->
			<fieldset class="flex flex-col gap-2" aria-describedby="{formId}-src-hint">
				<legend class="text-sm font-semibold">{m.backup_sources()}</legend>
				<p id="{formId}-src-hint" class="text-xs text-ink-faint">{m.backup_sources_hint()}</p>
				{#if hostFailure}<Notice kind="error">{hostFailure}</Notice>{/if}
				<div class="flex flex-col gap-1.5 rounded-lg border border-line p-3">
					<label class="flex items-start gap-2 text-sm">
						<input
							type="checkbox"
							class="mt-0.5 size-4 accent-brand-blue"
							bind:checked={database}
						/>
						<span class="flex flex-col gap-0.5">
							<span class="font-semibold">
								{m.bkp2_source_database()}
								<span
									class="ml-1 rounded-full bg-brand-anthracite px-2 py-0.5 text-[10px] font-bold tracking-[.04em] text-white uppercase"
								>
									{m.bkp2_builtin()}
								</span>
							</span>
							<span class="text-xs text-ink-muted">{m.bkp2_source_database_hint()}</span>
						</span>
					</label>
					{#if database}
						<label class="ml-6 flex items-center gap-2 text-sm">
							<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={beforeUpdate} />
							{m.bkp2_source_before_update()}
						</label>
					{/if}
				</div>
				{#if database}
					<!-- The database is the only source of its policy. -->
				{:else if !hostVolumes}
					<Spinner label={m.common_loading()} />
				{:else}
					<div class="grid gap-4 md:grid-cols-2">
						<div class="flex flex-col gap-1">
							<span class="text-xs font-semibold tracking-wide text-ink-muted uppercase">
								{m.backup_sources_volumes()}
							</span>
							<div
								class="flex max-h-48 flex-col gap-1 overflow-y-auto rounded-lg border border-line p-2"
							>
								{#each hostVolumes as v (v.name)}
									<label class="flex items-center gap-2 text-sm">
										<input
											type="checkbox"
											class="size-4 accent-brand-blue"
											checked={volumes.includes(v.name)}
											onchange={(e) => (volumes = toggle(volumes, v.name, e.currentTarget.checked))}
										/>
										<span class="truncate font-mono text-[13px]" title={v.name}>{v.name}</span>
									</label>
								{:else}
									<span class="text-sm text-ink-muted">{m.backup_sources_no_volumes()}</span>
								{/each}
								{#each missingVolumes as v (v)}
									<label class="flex items-center gap-2 text-sm text-warning-ink">
										<input
											type="checkbox"
											class="size-4 accent-brand-blue"
											checked
											onchange={(e) => (volumes = toggle(volumes, v, e.currentTarget.checked))}
										/>
										<span class="font-mono text-[13px]">{v}</span>
										<span class="text-xs">({m.backup_sources_missing()})</span>
									</label>
								{/each}
							</div>
						</div>
						<div class="flex flex-col gap-1">
							<span class="text-xs font-semibold tracking-wide text-ink-muted uppercase">
								{m.backup_sources_stacks()}
							</span>
							<div
								class="flex max-h-48 flex-col gap-1 overflow-y-auto rounded-lg border border-line p-2"
							>
								{#each hostStacks as s (s.id)}
									<label class="flex items-center gap-2 text-sm">
										<input
											type="checkbox"
											class="size-4 accent-brand-blue"
											checked={stackIds.includes(s.id!)}
											onchange={(e) =>
												(stackIds = toggle(stackIds, s.id!, e.currentTarget.checked))}
										/>
										<span class="truncate">{s.name}</span>
									</label>
								{:else}
									<span class="text-sm text-ink-muted">{m.backup_sources_no_stacks()}</span>
								{/each}
							</div>
							<p class="text-xs text-ink-faint">{m.bkp2_sources_stack_hint()}</p>
						</div>
					</div>
					<div class="flex flex-col gap-1">
						<span class="text-xs font-semibold tracking-wide text-ink-muted uppercase">
							{m.bkp2_sources_binds()}
						</span>
						<div
							class="flex max-h-48 flex-col gap-1 overflow-y-auto rounded-lg border border-line p-2"
						>
							{#each hostBinds as b (b.stack.id + b.mount.source)}
								{@const key = `${b.stack.id}|${b.mount.source}`}
								<label class="flex items-center gap-2 text-sm">
									<input
										type="checkbox"
										class="size-4 accent-brand-blue"
										checked={binds.includes(key)}
										onchange={(e) => (binds = toggle(binds, key, e.currentTarget.checked))}
									/>
									<span class="truncate" title={b.mount.source}>
										{b.stack.name} ·
										<span class="font-mono text-[13px]">{b.mount.label}</span>
										<span class="text-xs text-ink-muted">→ {b.mount.destination}</span>
									</span>
								</label>
							{:else}
								<span class="text-sm text-ink-muted">{m.bkp2_sources_no_binds()}</span>
							{/each}
						</div>
						<p class="text-xs text-ink-faint">{m.bkp2_sources_binds_hint()}</p>
					</div>
				{/if}
				{#if errors.sources}<p class="text-xs font-medium text-danger-ink">{errors.sources}</p>{/if}
			</fieldset>

			<!-- Hooks -->
			<fieldset class="flex flex-col gap-2" hidden={database}>
				<legend class="text-sm font-semibold">{m.backup_hooks()}</legend>
				<p class="text-xs text-ink-faint">{m.backup_hooks_hint()}</p>
				<datalist id="{formId}-containers">
					{#each hostContainers as c (c.id)}<option value={c.name}></option>{/each}
				</datalist>
				{#each hooks as h, i (h.key)}
					{@const err = errors[`hook${i}`]}
					<div class="flex flex-col gap-2 rounded-lg border border-line p-3">
						<div class="grid items-end gap-2 sm:grid-cols-[9rem_12rem_1fr_auto]">
							<label class="flex flex-col gap-1 text-xs font-medium">
								{m.backup_hook_when()}
								<select class="input h-9" bind:value={h.when}>
									<option value="before">{m.backup_hook_before()}</option>
									<option value="after">{m.backup_hook_after()}</option>
								</select>
							</label>
							<label class="flex flex-col gap-1 text-xs font-medium">
								{m.backup_hook_kind()}
								<select class="input h-9" bind:value={h.kind}>
									<option value="exec">{m.backup_hook_exec()}</option>
									<option value="stop">{m.backup_hook_stop()}</option>
									<option value="start">{m.backup_hook_start()}</option>
								</select>
							</label>
							<label class="flex flex-col gap-1 text-xs font-medium">
								{m.backup_hook_container()}
								<input
									class="input h-9 font-mono"
									list="{formId}-containers"
									autocomplete="off"
									spellcheck="false"
									bind:value={h.container}
								/>
							</label>
							<div class="flex gap-1">
								<button
									type="button"
									class="btn btn-ghost btn-sm"
									disabled={i === 0}
									onclick={() => moveHook(i, -1)}
								>
									<ArrowUp class="size-3.5" aria-hidden="true" /><span class="sr-only">
										{m.backup_hook_up()}
									</span>
								</button>
								<button
									type="button"
									class="btn btn-ghost btn-sm"
									disabled={i === hooks.length - 1}
									onclick={() => moveHook(i, 1)}
								>
									<ArrowDown class="size-3.5" aria-hidden="true" /><span class="sr-only">
										{m.backup_hook_down()}
									</span>
								</button>
								<button
									type="button"
									class="btn btn-ghost btn-sm text-danger-ink"
									onclick={() => (hooks = hooks.filter((x) => x.key !== h.key))}
								>
									<Trash2 class="size-3.5" aria-hidden="true" /><span class="sr-only">
										{m.backup_hook_remove()}
									</span>
								</button>
							</div>
						</div>
						{#if h.kind !== 'start'}
							<div class="grid gap-2 sm:grid-cols-[1fr_8rem]">
								{#if h.kind === 'exec'}
									<label class="flex flex-col gap-1 text-xs font-medium">
										{m.backup_hook_command()}
										<input
											class="input h-9 font-mono"
											autocomplete="off"
											spellcheck="false"
											placeholder="pg_dump -U app -f /var/lib/postgresql/data/dump.sql app"
											bind:value={h.command}
										/>
									</label>
								{:else}
									<span></span>
								{/if}
								<label class="flex flex-col gap-1 text-xs font-medium">
									{m.backup_hook_timeout()}
									<input
										class="input h-9"
										type="number"
										min="1"
										max="86400"
										placeholder={h.kind === 'exec' ? '300' : '60'}
										bind:value={h.timeout}
									/>
								</label>
							</div>
						{/if}
						{#if err}<p class="text-xs font-medium text-danger-ink">{err}</p>{/if}
					</div>
				{/each}
				<div>
					<button type="button" class="btn btn-ghost btn-sm" onclick={addHook}>
						<Plus class="size-3.5" aria-hidden="true" />{m.backup_hook_add()}
					</button>
				</div>
				{#if hooks.some((h) => h.kind === 'exec')}
					<p class="text-xs text-ink-faint">{m.backup_hook_exec_permission()}</p>
				{/if}
			</fieldset>

			<!-- Retention -->
			<fieldset class="flex flex-col gap-2">
				<legend class="text-sm font-semibold">{m.backup_retention()}</legend>
				<div class="grid gap-3 sm:grid-cols-4 lg:grid-cols-7">
					{#each retentionCounts as [key] (key)}
						<label class="flex flex-col gap-1 text-xs font-medium">
							{retentionLabels[key]?.()}
							<input
								class="input h-9"
								type="number"
								min="0"
								max="100000"
								bind:value={retention[key]}
							/>
						</label>
					{/each}
					<label class="flex flex-col gap-1 text-xs font-medium">
						{m.backup_field_keep_within()}
						<input
							class="input h-9 font-mono"
							placeholder="30d"
							autocomplete="off"
							aria-invalid={errors.keepWithin ? 'true' : undefined}
							bind:value={retention.keepWithin}
						/>
					</label>
				</div>
				{#if errors.keepWithin}
					<p class="text-xs font-medium text-danger-ink">{errors.keepWithin}</p>
				{/if}
				<p class="rounded-lg bg-line-soft px-3 py-2 text-sm" aria-live="polite">{retentionText}</p>
				<label class="flex items-center gap-2 text-sm">
					<input
						type="checkbox"
						class="size-4 accent-brand-blue"
						bind:checked={prune}
						disabled={!retentionValue}
					/>
					{m.backup_prune_after_forget()}
				</label>
			</fieldset>

			<details class="rounded-lg border border-line p-3">
				<summary class="cursor-pointer text-sm font-semibold">{m.backup_advanced()}</summary>
				<div class="mt-3 grid gap-4 md:grid-cols-2">
					<Field
						label={m.backup_field_tags()}
						hint={m.backup_field_tags_hint()}
						bind:value={tags}
						autocomplete="off"
						spellcheck={false}
					/>
					<div class="flex flex-col gap-1.5">
						<label for="{formId}-excl" class="text-sm font-medium">
							{m.backup_field_excludes()}
						</label>
						<textarea
							id="{formId}-excl"
							class="input h-24 resize-y py-2 font-mono text-[12.5px]"
							spellcheck="false"
							placeholder="*.tmp&#10;/data/app/cache"
							aria-describedby="{formId}-excl-hint"
							bind:value={excludes}></textarea>
						<p id="{formId}-excl-hint" class="text-xs text-ink-faint">
							{m.backup_field_excludes_hint()}
						</p>
					</div>
				</div>
			</details>
		</fieldset>
	</form>
	{#snippet footer()}
		{#if policy && ondelete}
			<button
				type="button"
				class="btn btn-ghost mr-auto text-danger-ink"
				onclick={() => {
					open = false;
					ondelete(policy);
				}}
			>
				{m.common_delete()}
			</button>
		{/if}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form={formId} class="btn btn-primary" disabled={busy}>
			{editing ? m.common_save() : m.backup_policy_create()}
		</button>
	{/snippet}
</Modal>
