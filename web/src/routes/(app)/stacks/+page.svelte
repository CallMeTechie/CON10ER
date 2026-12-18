<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Import, Plus } from '@lucide/svelte';
	import CreateStackDialog from '#lib/components/CreateStackDialog.svelte';
	import DomainWizard from '#lib/components/domains/DomainWizard.svelte';
	import { canInEnvironment } from '#lib/git.ts';
	import HostPicker from '#lib/components/HostPicker.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { api, call, errorMessage, type Environment, type StackSummary } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { envStatusReason, selectedEnvId } from '#lib/environments.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import {
		operationKindLabel,
		operationStatusLabel,
		operationStatusTone,
		stackHref,
		stackStatusLabel,
		stackStatusTone
	} from '#lib/stacks.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_stacks() }]);

	let environments = $state<Environment[] | undefined>();
	let stacks = $state<StackSummary[] | undefined>();
	let failure = $state('');
	let query = $state('');
	let createOpen = $state(false);
	let adoptName = $state<string | undefined>();

	const envId = $derived(selectedEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(environments?.find((e) => e.id === envId));
	const canWrite = $derived(session.can('stack:write'));
	const canDomains = $derived(
		!!envId &&
			canInEnvironment('proxy:manage', envId) &&
			canWrite &&
			session.can('stack:deploy') &&
			env?.runtime !== 'swarm' &&
			env?.runtime !== 'kubernetes'
	);
	let wizardOpen = $state(false);
	let wizardStack = $state<StackSummary | undefined>();

	function assignDomain(s: StackSummary) {
		wizardStack = s;
		wizardOpen = true;
	}

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!envId || (env && env.status !== 'online')) {
				stacks = [];
				failure = '';
				return;
			}
			stacks = await call(api.GET('/environments/{envId}/stacks', { params: { path: { envId } } }));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 5_000);

	function pickEnv(id: string) {
		stacks = undefined;
		const url = new URL(page.url.href);
		url.searchParams.set('env', id);
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (stacks ?? []).filter((s) => !q || s.name.toLowerCase().includes(q));
	});

	const managedCount = $derived((stacks ?? []).filter((s) => s.managed).length);
	const unmanagedCount = $derived((stacks ?? []).length - managedCount);

	function create() {
		adoptName = undefined;
		createOpen = true;
	}

	// ?new=1 (e.g. "Container starten" on the container list) opens the create dialog once.
	let newHandled = false;
	$effect(() => {
		if (newHandled || !env || page.url.searchParams.get('new') !== '1') return;
		newHandled = true;
		if (canWrite && env.status === 'online') create();
		const url = new URL(page.url.href);
		url.searchParams.delete('new');
		void goto(url, { replace: true, reset: false });
	});

	function adopt(s: StackSummary) {
		adoptName = s.name;
		createOpen = true;
	}
</script>

<svelte:head><title>{m.nav_stacks()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.nav_stacks()}
		subtitle={stacks
			? m.stacks_subtitle({ count: managedCount, host: env?.name ?? '' }) +
				(unmanagedCount ? ` · ${m.v041_unmanaged_more({ count: unmanagedCount })}` : '')
			: undefined}
	>
		{#snippet actions()}
			{#if canWrite}
				<button
					type="button"
					class="btn btn-primary"
					disabled={!env || env.status !== 'online'}
					onclick={create}
				>
					<Plus class="size-4" aria-hidden="true" />{m.stack_new()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<div class="flex flex-wrap items-center gap-3">
		<HostPicker {environments} value={envId} onpick={pickEnv} />
		<SearchField
			bind:value={query}
			label={m.stacks_filter_label()}
			placeholder={m.stacks_filter_placeholder()}
		/>
	</div>

	{#if env && env.status !== 'online'}
		<Notice kind="warning" title={m.containers_host_not_online({ name: env.name })}>
			{envStatusReason(env)}
			<a href="/hosts" class="ml-1 font-semibold text-brand-blue underline">
				{m.containers_to_hosts()}
			</a>
		</Notice>
	{/if}

	{#if failure}
		<Notice kind="error" title={m.stacks_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card overflow-x-auto">
		{#if !stacks}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[900px]">
				<caption class="sr-only">{m.stacks_table_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.col_state()}</th>
						<th scope="col">{m.stacks_col_containers()}</th>
						<th scope="col">{m.stacks_col_revision()}</th>
						<th scope="col">{m.stacks_col_deployed()}</th>
						<th scope="col">{m.stacks_col_last_operation()}</th>
						<th scope="col">{m.dom_col_domain()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each visible as s (s.id ?? `unmanaged:${s.name}`)}
						<tr>
							<td class="max-w-72">
								{#if s.id}
									<a
										href={stackHref(s.id)}
										class="truncate font-semibold text-ink hover:text-brand-blue hover:underline"
									>
										{s.name}
									</a>
								{:else}
									<span class="font-semibold">{s.name}</span>
									{#if s.self}
										<span
											class="ml-1.5 rounded bg-chip-info px-1.5 py-0.5 text-[11px] font-semibold text-brand-blue"
										>
											{m.v041_self_badge()}
										</span>
										<span class="block text-xs text-ink-faint">{m.v041_self_hint()}</span>
									{:else}
										<span class="block text-xs text-ink-faint">{m.stacks_unmanaged_hint()}</span>
									{/if}
								{/if}
							</td>
							<td>
								<StatusChip tone={stackStatusTone(s.status)} label={stackStatusLabel(s.status)} />
							</td>
							<td class="whitespace-nowrap tabular-nums">
								{#if s.services.total === 0}
									<span class="text-ink-faint">–</span>
								{:else}
									<span title={m.stacks_counts_title(s.services)}>
										{m.stacks_counts({ running: s.services.running, total: s.services.total })}
									</span>
								{/if}
							</td>
							<td class="tabular-nums">
								{s.activeRevision != null ? `#${s.activeRevision}` : '–'}
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								{#if s.deployedAt}
									<time datetime={s.deployedAt} title={formatDateTime(s.deployedAt)}>
										{formatRelative(s.deployedAt)}
									</time>
								{:else}–{/if}
							</td>
							<td>
								{#if s.lastOperation}
									<div class="flex flex-wrap items-center gap-2">
										<span class="text-sm">{operationKindLabel(s.lastOperation.kind)}</span>
										<StatusChip
											small
											tone={operationStatusTone(s.lastOperation.status)}
											label={operationStatusLabel(s.lastOperation.status)}
										/>
										<time
											class="text-xs text-ink-faint"
											datetime={s.lastOperation.startedAt}
											title={formatDateTime(s.lastOperation.startedAt)}
										>
											{formatRelative(s.lastOperation.startedAt)}
										</time>
									</div>
								{:else}<span class="text-ink-faint">–</span>{/if}
							</td>
							<td class="whitespace-nowrap">
								{#if s.domain && s.id}
									<a
										href="{stackHref(s.id)}?tab=domains"
										class="font-mono text-[13px] text-ink hover:text-brand-blue hover:underline"
									>
										{s.domain}
									</a>
								{:else if s.id && canDomains}
									<button
										type="button"
										class="text-[13px] font-semibold text-brand-blue hover:underline"
										onclick={() => assignDomain(s)}
									>
										{m.dom_assign()}<span class="sr-only">: {s.name}</span>
									</button>
								{:else}<span class="text-ink-faint">–</span>{/if}
							</td>
							<td class="text-right whitespace-nowrap">
								{#if s.id}
									<a href={stackHref(s.id)} class="btn btn-secondary btn-sm">{m.stack_open()}</a>
								{:else if s.self}
									{#if session.can('system:update')}
										<a href="/settings/server/updates" class="btn btn-ghost btn-sm">
											{m.v041_self_updates()}
										</a>
									{/if}
								{:else if canWrite}
									<button type="button" class="btn btn-secondary btn-sm" onclick={() => adopt(s)}>
										<Import class="size-3.5" aria-hidden="true" />{m.stack_adopt()}
										<span class="sr-only">: {s.name}</span>
									</button>
								{/if}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="8" class="py-10 text-center text-ink-muted">
								{stacks.length === 0 ? m.stacks_empty() : m.stacks_no_match()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
			<div
				class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.containers_shown({ shown: visible.length, total: stacks.length })}</span>
				<span>{m.containers_auto_refresh()}</span>
			</div>
		{/if}
	</div>
</div>

{#if env && wizardStack?.id}
	<DomainWizard
		bind:open={wizardOpen}
		stackId={wizardStack.id}
		stackName={wizardStack.name}
		hostName={env.name}
		onapplied={refresh}
	/>
{/if}

{#if env}
	<CreateStackDialog bind:open={createOpen} {envId} hostName={env.name} {adoptName} />
{/if}
