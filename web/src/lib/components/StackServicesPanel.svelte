<script lang="ts">
	import { RotateCw } from '@lucide/svelte';
	import ImageUpdateBadge from './ImageUpdateBadge.svelte';
	import ImageUpdateCheckButton from './ImageUpdateCheckButton.svelte';
	import StatusChip from './StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackOperation
	} from '#lib/api/client.ts';
	import {
		formatPorts,
		healthLabel,
		healthTone,
		shortId,
		stateLabel,
		stateTone
	} from '#lib/containers.ts';
	import { findImageUpdate, type ImageUpdate } from '#lib/jobs.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		stack,
		canDeploy,
		busy,
		onstarted
	}: {
		stack: StackDetail;
		canDeploy: boolean;
		busy: boolean;
		onstarted: (op: StackOperation) => void;
	} = $props();

	let restarting = $state('');
	let updates = $state<ImageUpdate[] | undefined>();
	let updatesFailure = $state('');

	async function loadUpdates() {
		if (!stack.id || !session.canEnv('image:read', stack.environmentId)) return;
		try {
			updates = await call(
				api.GET('/environments/{envId}/image-updates', {
					params: { path: { envId: stack.environmentId }, query: { stackId: stack.id } }
				})
			);
			updatesFailure = '';
		} catch (err) {
			updatesFailure = errorMessage(err);
		}
	}

	$effect(() => {
		void stack.id;
		void loadUpdates();
	});

	const available = $derived((updates ?? []).filter((u) => u.status === 'update-available').length);
	const lastCheck = $derived(
		(updates ?? []).reduce<string | undefined>(
			(max, u) => (!max || u.checkedAt > max ? u.checkedAt : max),
			undefined
		)
	);

	async function restart(service: string) {
		if (!stack.id) return;
		restarting = service;
		try {
			const op = await call(
				api.POST('/stacks/{stackId}/actions/{action}', {
					params: { path: { stackId: stack.id, action: 'restart' } },
					body: { services: [service] }
				})
			);
			onstarted(op);
		} catch (err) {
			toasts.error(m.services_restart_failed({ service }), errorMessage(err));
		} finally {
			restarting = '';
		}
	}

	const containerHref = (id: string) =>
		`/containers/${encodeURIComponent(stack.environmentId)}/${encodeURIComponent(id)}`;
</script>

{#if stack.id && session.canEnv('image:read', stack.environmentId)}
	<div
		class="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border px-4 py-3 text-sm {available
			? 'border-status-warning/50 bg-chip-warn'
			: 'border-line bg-card'}"
		role="status"
	>
		<span>
			{#if updatesFailure}
				<span class="text-danger-ink">{updatesFailure}</span>
			{:else if !updates}
				{m.common_loading()}
			{:else if !lastCheck}
				{m.imgupd_stack_never()}
			{:else if available}
				<strong>{m.imgupd_stack_available({ count: available })}</strong>
				<span class="text-ink-muted">
					· {m.imgupd_checked_at({ when: formatRelative(lastCheck) })}
				</span>
			{:else}
				{m.imgupd_stack_current()}
				<span class="text-ink-muted">
					· {m.imgupd_checked_at({ when: formatRelative(lastCheck) })}
				</span>
			{/if}
		</span>
		<ImageUpdateCheckButton
			small
			envId={stack.environmentId}
			stackId={stack.id}
			onchecked={() => void loadUpdates()}
		/>
	</div>
{/if}

{#if stack.servicesDetail.length === 0}
	<div class="card p-6 text-sm text-ink-muted">
		{stack.activeRevision == null ? m.services_none_draft() : m.services_none()}
	</div>
{:else}
	<div class="flex flex-col gap-4">
		{#each stack.servicesDetail as svc (svc.name)}
			{@const running = svc.containers.filter((c) => c.state === 'running').length}
			<section class="card relative overflow-x-auto" aria-labelledby="svc-{svc.name}">
				<div
					class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3"
				>
					<div class="flex flex-wrap items-baseline gap-3">
						<h2 id="svc-{svc.name}" class="font-mono font-semibold">{svc.name}</h2>
						<span class="text-sm text-ink-muted">
							{m.stacks_counts({ running, total: svc.containers.length })}
						</span>
					</div>
					{#if canDeploy}
						<button
							type="button"
							class="btn btn-secondary btn-sm"
							disabled={busy || restarting !== ''}
							onclick={() => restart(svc.name)}
						>
							<RotateCw class="size-3.5" aria-hidden="true" />{m.action_restart()}
							<span class="sr-only">: {svc.name}</span>
						</button>
					{/if}
				</div>
				<table class="data-table min-w-[760px]">
					<caption class="sr-only">{m.services_table_caption({ service: svc.name })}</caption>
					<thead>
						<tr>
							<th scope="col">{m.col_name()}</th>
							<th scope="col">{m.col_state()}</th>
							<th scope="col">{m.col_health()}</th>
							<th scope="col">{m.col_image()}</th>
							<th scope="col">{m.col_ports()}</th>
							<th scope="col">{m.col_created()}</th>
						</tr>
					</thead>
					<tbody>
						{#each svc.containers as c (c.id)}
							{@const ports = formatPorts(c.ports)}
							<tr>
								<td class="max-w-72">
									<a
										href={containerHref(c.id)}
										class="truncate font-semibold text-ink hover:text-brand-blue hover:underline"
									>
										{c.name}
									</a>
									<div class="font-mono text-xs text-ink-faint">{shortId(c.id)}</div>
								</td>
								<td title={c.status}>
									<StatusChip tone={stateTone(c)} label={stateLabel(c)} />
								</td>
								<td>
									{#if c.health === 'none'}
										<span class="text-ink-faint">
											–<span class="sr-only">{healthLabel(c.health)}</span>
										</span>
									{:else}
										<StatusChip small tone={healthTone(c.health)} label={healthLabel(c.health)} />
									{/if}
								</td>
								<td class="max-w-64 font-mono text-xs text-ink-muted" title={c.image}>
									<div class="truncate">{c.image}</div>
									<ImageUpdateBadge update={findImageUpdate(updates, [c.image])} quiet />
								</td>
								<td class="font-mono text-xs text-ink-muted">
									{ports.length ? ports.join(', ') : '–'}
								</td>
								<td class="whitespace-nowrap text-ink-muted">
									<time datetime={c.createdAt} title={formatDateTime(c.createdAt)}>
										{formatRelative(c.createdAt)}
									</time>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</section>
		{/each}
	</div>
{/if}
