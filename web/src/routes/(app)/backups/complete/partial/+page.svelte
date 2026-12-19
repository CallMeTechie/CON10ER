<script lang="ts">
	import {
		ArrowLeft,
		ArrowRight,
		Bell,
		Box,
		ChevronDown,
		ChevronRight,
		Clock,
		Archive,
		Database,
		Globe,
		Layers,
		Lock,
		Network,
		Search
	} from '@lucide/svelte';
	import FullBackupCreateDialog from '#lib/components/fullbackup/FullBackupCreateDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		bytes,
		kindName,
		type FullBackupOverview,
		type FullBackupSelection
	} from '#lib/fullbackup.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [
		{ label: m.nav_backups(), href: '/backups' },
		{ label: m.fb_tab(), href: '/backups?tab=complete' },
		{ label: m.fb_partial() }
	]);

	let overview = $state<FullBackupOverview | undefined>();
	let sel = $state<FullBackupSelection | undefined>();
	let failure = $state('');
	let chosen = $state<Record<string, boolean>>({});
	let open = $state<Record<string, boolean>>({});
	let query = $state('');
	let filter = $state<'all' | 'stacks' | 'containers' | 'networks'>('all');
	let dialogOpen = $state(false);

	$effect(() => {
		void Promise.all([call(api.GET('/full-backups')), call(api.GET('/full-backups/selection'))])
			.then(([o, s]) => {
				overview = o;
				sel = s;
			})
			.catch((err) => (failure = errorMessage(err)));
	});

	const ids = $derived(Object.keys(chosen).filter((k) => chosen[k]));
	// What the selection pulls in, from the server.
	let deps = $state<FullBackupSelection['dependencies']>([]);
	let depTimer: ReturnType<typeof setTimeout> | undefined;
	$effect(() => {
		const list = ids;
		clearTimeout(depTimer);
		if (!list.length) {
			deps = [];
			return;
		}
		depTimer = setTimeout(() => {
			void call(api.GET('/full-backups/selection', { params: { query: { stacks: list } } }))
				.then((s) => (deps = s.dependencies))
				.catch(() => undefined);
		}, 250);
	});

	const q = $derived(query.trim().toLowerCase());
	const stacks = $derived(
		(sel?.stacks ?? []).filter(
			(s) =>
				!q ||
				s.name.toLowerCase().includes(q) ||
				s.containers.some(
					(c) => c.name.toLowerCase().includes(q) || c.image.toLowerCase().includes(q)
				) ||
				(s.domains ?? []).some((d) => d.includes(q))
		)
	);
	const containers = $derived((sel?.stacks ?? []).reduce((a, s) => a + s.containers.length, 0));
	const picked = $derived((sel?.stacks ?? []).filter((s) => chosen[s.id]));
	const pickedContainers = $derived(picked.reduce((a, s) => a + s.containers.length, 0));
	const pickedVolumes = $derived(picked.flatMap((s) => s.volumes));
	const pickedBytes = $derived(pickedVolumes.reduce((a, v) => a + (v.size ?? 0), 0));
	const depIcons: Record<string, typeof Layers> = {
		vault: Lock,
		network: Network,
		route: Globe,
		schedule: Clock,
		policy: Archive,
		target: Archive,
		alert: Bell,
		channel: Bell,
		statuspage: Globe
	};
</script>

<svelte:head><title>{m.fb_partial()} · CON10ER</title></svelte:head>

<div class="flex min-w-0 flex-col gap-5">
	<a
		href="/backups?tab=complete"
		class="inline-flex items-center gap-1.5 text-sm font-semibold text-brand-blue hover:underline"
	>
		<ArrowLeft class="size-4" aria-hidden="true" />{m.fb_back()}
	</a>
	<div class="flex flex-wrap items-end justify-between gap-4">
		<div class="min-w-0">
			<span
				class="mb-2 inline-flex items-center gap-1.5 rounded-full border border-lv-tenant-line bg-lv-tenant-bg px-2.5 py-1 text-xs font-semibold text-lv-tenant"
			>
				{m.fb_tenant_chip({ name: overview?.tenant?.name ?? '' })}
			</span>
			<h1 class="font-display text-[28px] leading-tight font-bold">{m.fb_partial()}</h1>
			<p class="mt-1.5 text-sm text-ink-muted">{m.fb_partial_sub()}</p>
		</div>
		<div class="flex gap-2">
			<a href="/backups?tab=complete" class="btn btn-neutral h-10">{m.common_cancel()}</a>
			<button
				type="button"
				class="btn btn-primary h-10"
				disabled={!ids.length || !overview?.permissions.export}
				onclick={() => (dialogOpen = true)}
			>
				{m.fb_next_data()}<ArrowRight class="size-4" aria-hidden="true" />
			</button>
		</div>
	</div>

	<ol class="card flex flex-wrap items-center gap-3 px-5 py-4 text-sm" aria-label={m.fb_steps()}>
		{#each [m.fb_step_select(), m.fb_step_data(), m.fb_step_where(), m.fb_step_done()] as s, i (i)}
			<li
				class="flex items-center gap-2 {i === 0
					? 'font-semibold text-brand-blue'
					: 'text-ink-muted'}"
				aria-current={i === 0 ? 'step' : undefined}
			>
				<span
					class="grid size-6 place-items-center rounded-full text-xs {i === 0
						? 'bg-brand-blue text-white'
						: 'border border-line-strong'}"
				>
					{i + 1}
				</span>{s}
			</li>
			{#if i < 3}<li aria-hidden="true" class="h-px w-8 bg-line-strong"></li>{/if}
		{/each}
		<li class="ml-auto text-xs text-ink-muted">{m.fb_same_format()}</li>
	</ol>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if !sel}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<div class="grid gap-4 @main-xl:grid-cols-[minmax(0,1.98fr)_minmax(0,1fr)]">
			<section class="card overflow-hidden" aria-label={m.fb_selection()}>
				<div class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
					<label class="relative min-w-[200px] flex-1">
						<span class="sr-only">{m.fb_search()}</span>
						<Search
							class="absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-muted"
							aria-hidden="true"
						/>
						<input class="input pl-9" placeholder={m.fb_search_ph()} bind:value={query} />
					</label>
					{#each [['all', m.fb_f_all(), 0], ['stacks', m.fb_f_stacks(), sel.stacks.length], ['containers', m.fb_f_containers(), containers], ['networks', m.fb_f_networks(), sel.networks.length]] as [id, label, n] (id)}
						<button
							type="button"
							aria-pressed={filter === id}
							class="rounded-full border px-3 py-1.5 text-[13px] {filter === id
								? 'border-select-line bg-select font-semibold text-brand-blue'
								: 'border-line hover:bg-line-soft'}"
							onclick={() => (filter = id as typeof filter)}
						>
							{label}{n ? ` ${n}` : ''}
						</button>
					{/each}
				</div>
				<ul class="text-sm">
					<li class="flex items-center gap-3 border-b border-line bg-brand-light px-4 py-2.5">
						<input
							type="checkbox"
							class="size-4"
							aria-label={m.fb_all_stacks()}
							checked={sel.stacks.length > 0 && picked.length === sel.stacks.length}
							indeterminate={picked.length > 0 && picked.length < sel.stacks.length}
							onchange={(e) => {
								const on = (e.currentTarget as HTMLInputElement).checked;
								chosen = Object.fromEntries(sel!.stacks.map((s) => [s.id, on]));
							}}
						/>
						<span class="font-semibold">
							{m.fb_tenant_chip({ name: overview?.tenant?.name ?? '' })}
						</span>
						<span class="text-xs text-ink-muted">
							{m.fb_tree_summary({ stacks: sel.stacks.length, networks: sel.networks.length })}
						</span>
					</li>
					{#if filter !== 'networks'}
						{#each stacks as s (s.id)}
							<li class="border-b border-line-soft">
								<div class="flex items-center gap-3 px-4 py-2.5 pl-6">
									<button
										type="button"
										class="btn-ghost grid size-6 place-items-center rounded"
										aria-expanded={!!open[s.id] || filter === 'containers'}
										aria-label={m.fb_expand({ name: s.name })}
										onclick={() => (open = { ...open, [s.id]: !open[s.id] })}
									>
										{#if open[s.id] || filter === 'containers'}<ChevronDown
												class="size-4"
												aria-hidden="true"
											/>{:else}<ChevronRight class="size-4" aria-hidden="true" />{/if}
									</button>
									<input
										id="st-{s.id}"
										type="checkbox"
										class="size-4"
										bind:checked={chosen[s.id]}
									/>
									<Layers class="size-4 text-ink-muted" aria-hidden="true" />
									<label for="st-{s.id}" class="font-semibold">{s.name}</label>
									<span class="truncate text-xs text-ink-muted">
										{m.fb_stack_line({
											c: s.containers.length,
											v: s.volumes.length,
											host: s.envName
										})}{(s.domains ?? []).length ? ' · ' + (s.domains ?? []).join(', ') : ''}
									</span>
									<span class="ml-auto font-mono text-xs text-ink-muted tabular-nums">
										{s.volumes.some((v) => v.size != null)
											? bytes(s.volumes.reduce((a, v) => a + (v.size ?? 0), 0))
											: ''}
									</span>
								</div>
								{#if open[s.id] || filter === 'containers'}
									<ul class="pb-1">
										{#each s.containers as c (c.name)}
											<li class="flex items-center gap-3 py-1.5 pr-4 pl-[88px] text-[13px]">
												<Box class="size-4 text-ink-muted" aria-hidden="true" /><b
													class="font-semibold"
												>
													{c.name}
												</b>
												<span class="text-xs text-ink-muted">
													{m.fb_container_line({ image: c.image })}
												</span>
											</li>
										{/each}
										{#each s.volumes as v (v.key)}
											<li class="flex items-center gap-3 py-1.5 pr-4 pl-[88px] text-[13px]">
												<Database class="size-4 text-ink-muted" aria-hidden="true" /><b
													class="font-mono font-semibold"
												>
													{v.name}
												</b>
												<span class="text-xs text-ink-muted">
													{v.bind ? m.fb_bind_mount() : m.fb_volume()}
												</span>
												<span class="ml-auto font-mono text-xs tabular-nums">
													{v.size != null ? bytes(v.size) : ''}
												</span>
											</li>
										{/each}
									</ul>
								{/if}
							</li>
						{:else}
							<li class="px-6 py-6 text-center text-ink-muted">{m.fb_no_stacks()}</li>
						{/each}
					{/if}
					{#if filter === 'all' || filter === 'networks'}
						{#each sel.networks as n (n.envId + n.name)}
							<li class="flex items-center gap-3 border-b border-line-soft px-4 py-2.5 pl-[60px]">
								<input type="checkbox" class="size-4" disabled aria-label={n.name} />
								<Network class="size-4 text-ink-muted" aria-hidden="true" />
								<span class="font-semibold">{n.name}</span>
								<span class="text-xs text-ink-muted">{m.fb_network_line({ n: n.usedBy })}</span>
							</li>
						{/each}
					{/if}
				</ul>
			</section>

			<div class="flex min-w-0 flex-col gap-4">
				<section
					class="card flex flex-col gap-3 border-2 border-brand-blue p-5"
					aria-labelledby="fb-pick-title"
				>
					<h2 id="fb-pick-title" class="font-display text-lg font-bold">{m.fb_your_selection()}</h2>
					<dl class="grid grid-cols-[110px_minmax(0,1fr)] gap-y-1.5 text-sm">
						<dt class="text-ink-muted">{m.fb_f_stacks()}</dt>
						<dd>
							{picked.length}{picked.length ? ' · ' + picked.map((s) => s.name).join(', ') : ''}
						</dd>
						<dt class="text-ink-muted">{m.fb_f_containers()}</dt>
						<dd>{pickedContainers}</dd>
						<dt class="text-ink-muted">{m.fb_volumes()}</dt>
						<dd>{pickedVolumes.length}{pickedBytes ? ' · ' + bytes(pickedBytes) : ''}</dd>
					</dl>
					<div
						class="flex items-center justify-between rounded-lg bg-brand-light px-3 py-2 text-sm"
					>
						<span>{m.fb_estimated()}</span>
						<span class="font-mono font-bold">
							{m.fb_estimated_value({ data: bytes(pickedBytes) })}
						</span>
					</div>
				</section>

				<section class="card flex flex-col gap-3 p-5" aria-labelledby="fb-deps-title">
					<div class="flex items-center justify-between">
						<h2 id="fb-deps-title" class="font-display text-base font-bold">
							{m.fb_comes_along()}
						</h2>
						<span class="rounded-full bg-select px-2 py-0.5 text-xs font-bold text-brand-blue">
							{deps.length}
						</span>
					</div>
					<p class="text-[13px] text-ink-muted">{m.fb_comes_along_sub()}</p>
					<ul class="flex flex-col">
						{#each deps as d, i (i)}
							{@const Icon = depIcons[d.kind] ?? Layers}
							<li class="flex gap-3 border-b border-line-soft py-2 text-[13px] last:border-b-0">
								<Icon class="mt-0.5 size-4 flex-none text-ink-muted" aria-hidden="true" />
								<span>
									<b class="font-semibold">{kindName(d.kind)}: {d.label}</b>
									<span class="block text-xs text-ink-muted">
										{d.reference ? m.fb_dep_reference() : m.fb_dep_needed()}
									</span>
								</span>
							</li>
						{:else}
							<li class="py-2 text-[13px] text-ink-muted">
								{ids.length ? m.fb_dep_none() : m.fb_dep_choose()}
							</li>
						{/each}
					</ul>
					<p class="text-[13px] text-ink-muted">{m.fb_shared_note()}</p>
				</section>

				<section class="card flex flex-col gap-1.5 p-5 text-[13px]">
					<b class="text-sm">{m.fb_partial_for_title()}</b>
					<p class="text-ink-muted">{m.fb_partial_for_text()}</p>
				</section>
			</div>
		</div>
	{/if}
</div>

<FullBackupCreateDialog bind:open={dialogOpen} {overview} stacks={ids} />
