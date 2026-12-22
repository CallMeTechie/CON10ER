<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Pencil, Plus, Trash2 } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import CodeEditor from '#lib/components/CodeEditor.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import HelpButton from '#lib/components/HelpButton.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import SwarmGate from '#lib/components/swarm/SwarmGate.svelte';
	import SwarmHeader from '#lib/components/swarm/SwarmHeader.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';
	import {
		STACK_TEMPLATE,
		swarmEnvId,
		swarmReady,
		swarmSubtitle,
		UPDATE_TONE_CLASS,
		updateText,
		validStackName,
		type SwarmStack,
		type SwarmStackDetail
	} from '#lib/swarm.ts';

	const uid = $props.id();
	let environments = $state<Environment[] | undefined>();
	let stacks = $state<SwarmStack[] | undefined>();
	let failure = $state('');
	let detail = $state<SwarmStackDetail | undefined>();
	let compose = $state('');
	let envText = $state('');
	let newName = $state('');
	let prune = $state(true);
	let deploying = $state(false);
	let output = $state('');
	let deployError = $state('');
	let removeTarget = $state('');
	let removeOpen = $state(false);
	let removing = $state(false);

	const envId = $derived(swarmEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(environments?.find((e) => e.id === envId));
	const ready = $derived(swarmReady(env));
	const canDeploy = $derived(session.canEnv('stack:deploy', envId));
	const editing = $derived(page.url.searchParams.get('stack') ?? '');
	const creating = $derived(page.url.searchParams.get('new') === '1' && !editing);
	const open = $derived(!!editing || creating);
	const name = $derived(editing || newName.trim());
	const nameValid = $derived(validStackName(name));

	useBreadcrumbs(() => [
		...(env ? [{ label: env.name, href: '/hosts' }] : []),
		{ label: m.swarm_stacks_page_title(), href: open ? `/swarm/stacks?env=${envId}` : undefined },
		...(open ? [{ label: editing || m.swarm_stack_editor_new() }] : [])
	]);

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!swarmReady(environments.find((e) => e.id === envId))) {
				stacks = [];
				return;
			}
			stacks = await call(
				api.GET('/environments/{envId}/swarm/stacks', { params: { path: { envId } } })
			);
			if (editing) {
				detail = await call(
					api.GET('/environments/{envId}/swarm/stacks/{stackName}', {
						params: { path: { envId, stackName: editing } }
					})
				);
			}
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 10_000);

	// Fill the editor when another stack is opened.
	let editorKey = $state('');
	$effect(() => {
		const key = `${envId}/${editing}/${creating}`;
		untrack(async () => {
			if (key === editorKey) return;
			output = deployError = '';
			detail = undefined;
			if (editing && envId) {
				try {
					const d = await call(
						api.GET('/environments/{envId}/swarm/stacks/{stackName}', {
							params: { path: { envId, stackName: editing } }
						})
					);
					detail = d;
					compose = d.compose ?? '';
					envText = d.env ?? '';
				} catch (err) {
					deployError = errorMessage(err);
					compose = envText = '';
				}
			} else if (creating) {
				compose = STACK_TEMPLATE;
				envText = '';
				newName = '';
			}
			editorKey = key;
		});
	});

	function openStack(n: string) {
		void goto(`/swarm/stacks?env=${encodeURIComponent(envId)}&stack=${encodeURIComponent(n)}`);
	}

	async function deploy() {
		if (!nameValid || !compose.trim() || deploying) return;
		deploying = true;
		output = deployError = '';
		try {
			const res = await call(
				api.PUT('/environments/{envId}/swarm/stacks/{stackName}', {
					params: { path: { envId, stackName: name } },
					body: { compose, env: envText, prune }
				})
			);
			output = res.output;
			toasts.success(m.swarm_stack_deployed({ name: res.name, rev: res.revision }));
			await refresh();
			if (creating) openStack(res.name);
		} catch (err) {
			deployError = errorMessage(err);
		} finally {
			deploying = false;
		}
	}

	async function remove() {
		removing = true;
		try {
			await call(
				api.DELETE('/environments/{envId}/swarm/stacks/{stackName}', {
					params: { path: { envId, stackName: removeTarget } }
				})
			);
			toasts.success(m.swarm_stack_removed({ name: removeTarget }));
			removeOpen = false;
			if (editing === removeTarget) void goto(`/swarm/stacks?env=${encodeURIComponent(envId)}`);
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			removing = false;
		}
	}
</script>

<svelte:head><title>{m.swarm_stacks_page_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<SwarmHeader title={m.swarm_stacks_page_title()} subtitle={swarmSubtitle(env)}>
		{#snippet actions()}
			{#if canDeploy && !creating}
				<a
					href="/swarm/stacks?new=1&env={encodeURIComponent(envId)}"
					class="btn btn-primary h-10 text-[13px] font-semibold {ready
						? ''
						: 'pointer-events-none opacity-50'}"
				>
					<Plus class="size-4" aria-hidden="true" />{m.swarm_stack_new()}
				</a>
			{/if}
		{/snippet}
	</SwarmHeader>
	<SwarmGate {environments} {env} {failure} />

	{#if ready && stacks}
		<div class="card relative overflow-x-auto rounded-xl">
			<table class="data-table min-w-[760px]">
				<caption class="sr-only">{m.swarm_stacks_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.swarm_col_stack()}</th>
						<th scope="col" class="text-right">{m.swarm_col_services()}</th>
						<th scope="col">{m.swarm_col_replicas()}</th>
						<th scope="col">{m.swarm_col_deployed()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each stacks as s (s.name)}
						<tr class={s.name === editing ? 'bg-select' : ''}>
							<td>
								<button
									type="button"
									class="font-semibold text-brand-blue hover:underline"
									onclick={() => openStack(s.name)}
								>
									{s.name}
								</button>
							</td>
							<td class="text-right tabular-nums">{s.services}</td>
							<td>
								<b class="tabular-nums {s.running < s.desired ? 'text-[#B91C1C]' : ''}">
									{s.running}/{s.desired}
								</b>
							</td>
							<td class="text-ink-muted">
								{#if s.managed && s.deployedAt}
									<span title={formatDateTime(s.deployedAt)}>
										{m.swarm_rev({ rev: s.revision ?? 0 })} · {formatRelative(
											s.deployedAt
										)}{s.deployedBy ? ` · ${m.swarm_stack_by({ name: s.deployedBy })}` : ''}
									</span>
								{:else}
									{m.swarm_stack_external()}
								{/if}
							</td>
							<td class="w-24 text-right whitespace-nowrap">
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md"
									title={m.swarm_stack_edit()}
									aria-label={m.swarm_stack_edit() + ' ' + s.name}
									onclick={() => openStack(s.name)}
								>
									<Pencil class="size-4" aria-hidden="true" />
								</button>
								{#if canDeploy}
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
										title={m.swarm_stack_remove()}
										aria-label={m.swarm_stack_remove() + ' ' + s.name}
										onclick={() => {
											removeTarget = s.name;
											removeOpen = true;
										}}
									>
										<Trash2 class="size-4" aria-hidden="true" />
									</button>
								{/if}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="5" class="py-10 text-center text-ink-muted">{m.swarm_stacks_empty()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>

		{#if open && editorKey === `${envId}/${editing}/${creating}`}
			<section class="card flex flex-col gap-4 rounded-xl p-5" aria-labelledby="{uid}-title">
				<div class="flex flex-wrap items-center justify-between gap-3">
					<h2 id="{uid}-title" class="font-display text-base font-bold">
						{editing ? m.swarm_stack_editor_title({ name: editing }) : m.swarm_stack_editor_new()}
					</h2>
					{#if detail?.managed && detail.revision}
						<span class="text-xs text-ink-muted">
							{m.swarm_rev({ rev: detail.revision })} · {formatDateTime(detail.deployedAt)}
						</span>
					{/if}
				</div>
				{#if creating}
					<label class="flex max-w-md flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted">{m.swarm_stack_name()}</span>
						<input
							class="input font-mono text-[13px]"
							bind:value={newName}
							maxlength={63}
							autocomplete="off"
							spellcheck="false"
							aria-invalid={!!newName && !nameValid}
						/>
						<span class="text-xs {newName && !nameValid ? 'text-danger-ink' : 'text-ink-muted'}">
							{newName && !nameValid ? m.swarm_stack_name_invalid() : m.swarm_stack_name_hint()}
						</span>
					</label>
				{/if}
				{#if detail && !detail.managed}
					<Notice kind="info">{m.swarm_stack_unmanaged()}</Notice>
				{/if}
				<div class="flex flex-col gap-1.5">
					<span class="flex items-center gap-1.5 text-xs font-semibold text-ink-muted">
						{m.swarm_stack_compose()}<HelpButton
							id="swarm.stacks.deploy"
							label={m.swarm_stack_compose()}
						/>
					</span>
					<CodeEditor
						doc={compose}
						language="yaml"
						readOnly={!canDeploy}
						label={m.swarm_stack_compose()}
						onchange={(d) => (compose = d)}
						onsave={deploy}
					/>
				</div>
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.swarm_stack_env()}</span>
					<textarea
						class="input h-auto min-h-20 py-2 font-mono text-[13px]"
						rows="3"
						bind:value={envText}
						readonly={!canDeploy}
						spellcheck="false"
						placeholder="TAG=1.2.3"></textarea>
					<span class="text-xs text-ink-muted">{m.swarm_stack_env_hint()}</span>
				</label>
				{#if canDeploy}
					<label class="flex items-center gap-2 text-sm">
						<input type="checkbox" bind:checked={prune} />{m.swarm_stack_prune()}
					</label>
				{/if}
				{#if deployError}<Notice kind="error">{deployError}</Notice>{/if}
				{#if output}
					<div class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted">{m.swarm_stack_output()}</span>
						<pre
							class="on-dark overflow-x-auto rounded-lg bg-brand-anthracite px-3 py-2.5 font-mono text-xs leading-[1.7] text-[#e2e8f0]">{output}</pre>
					</div>
				{/if}
				{#if canDeploy}
					<div class="flex justify-end gap-2">
						<a href="/swarm/stacks?env={encodeURIComponent(envId)}" class="btn btn-ghost">
							{m.common_cancel()}
						</a>
						<button
							type="button"
							class="btn btn-primary"
							disabled={!nameValid || !compose.trim() || deploying}
							onclick={deploy}
						>
							{deploying ? m.swarm_stack_deploying() : m.swarm_stack_deploy_submit()}
						</button>
					</div>
				{/if}
				{#if detail && detail.serviceList.length}
					<div class="flex flex-col gap-2">
						<h3 class="text-[13px] font-semibold">
							{m.swarm_stack_services_of({ name: detail.name })}
						</h3>
						<div class="overflow-hidden rounded-lg border border-line text-xs">
							{#each detail.serviceList as s (s.id)}
								{@const u = updateText(s.update)}
								<a
									href="/swarm/services?env={encodeURIComponent(envId)}"
									class="grid grid-cols-[1.2fr_1.6fr_0.6fr_1fr] gap-2 border-t border-line-soft px-3 py-2 first:border-t-0 hover:bg-page"
								>
									<span class="truncate font-semibold">{s.name}</span>
									<span class="truncate font-mono">{s.image}</span>
									<span class="tabular-nums">{s.running}/{s.desired}</span>
									<span class="truncate font-semibold {UPDATE_TONE_CLASS[u.tone]}">{u.text}</span>
								</a>
							{/each}
						</div>
					</div>
				{/if}
			</section>
		{:else if open}
			<div class="card p-6"><Spinner label={m.common_loading()} /></div>
		{/if}
	{:else if env && env.status === 'online' && !stacks && !failure}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
</div>

<ConfirmDialog
	bind:open={removeOpen}
	title={m.swarm_stack_remove_title({ name: removeTarget })}
	description={m.swarm_stack_remove_text()}
	confirmLabel={m.swarm_stack_remove()}
	danger
	busy={removing}
	onconfirm={remove}
/>
