<script lang="ts">
	import { page } from '$app/state';
	import { Plus, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import HelpButton from '#lib/components/HelpButton.svelte';
	import Modal from '#lib/components/Modal.svelte';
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
	import { swarmEnvId, swarmReady, type SwarmNetwork } from '#lib/swarm.ts';

	const uid = $props.id();
	let environments = $state<Environment[] | undefined>();
	let networks = $state<SwarmNetwork[] | undefined>();
	let failure = $state('');
	let createOpen = $state(false);
	let name = $state('');
	let attachable = $state(true);
	let internal = $state(false);
	let encrypted = $state(false);
	let subnet = $state('');
	let createError = $state('');
	let busy = $state(false);
	let removeTarget = $state<SwarmNetwork | undefined>();
	let removeOpen = $state(false);

	const envId = $derived(swarmEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(environments?.find((e) => e.id === envId));
	const ready = $derived(swarmReady(env));
	const canManage = $derived(session.canEnv('network:manage', envId));

	useBreadcrumbs(() => [
		...(env ? [{ label: env.name, href: '/hosts' }] : []),
		{ label: m.swarm_networks_title() }
	]);

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!swarmReady(environments.find((e) => e.id === envId))) {
				networks = [];
				return;
			}
			networks = await call(
				api.GET('/environments/{envId}/swarm/networks', { params: { path: { envId } } })
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);

	function openCreate() {
		name = subnet = createError = '';
		attachable = true;
		internal = encrypted = false;
		createOpen = true;
	}

	async function create(e: SubmitEvent) {
		e.preventDefault();
		if (!name.trim() || busy) return;
		busy = true;
		createError = '';
		try {
			const n = await call(
				api.POST('/environments/{envId}/swarm/networks', {
					params: { path: { envId } },
					body: {
						name: name.trim(),
						attachable,
						internal,
						encrypted,
						subnet: subnet.trim() || undefined
					}
				})
			);
			toasts.success(m.swarm_network_created({ name: n.name }));
			createOpen = false;
			await refresh();
		} catch (err) {
			createError = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function remove() {
		const n = removeTarget;
		if (!n) return;
		busy = true;
		try {
			await call(
				api.DELETE('/environments/{envId}/networks/{networkId}', {
					params: { path: { envId, networkId: n.id } }
				})
			);
			toasts.success(m.swarm_network_removed({ name: n.name }));
			removeOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{m.swarm_networks_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<SwarmHeader title={m.swarm_networks_title()} subtitle={m.swarm_networks_subtitle()}>
		{#snippet actions()}
			{#if canManage}
				<button
					type="button"
					class="btn btn-primary h-10 text-[13px] font-semibold"
					disabled={!ready}
					onclick={openCreate}
				>
					<Plus class="size-4" aria-hidden="true" />{m.swarm_network_create()}
				</button>
			{/if}
		{/snippet}
	</SwarmHeader>
	<SwarmGate {environments} {env} {failure} />

	{#if ready && networks}
		<div class="card relative overflow-x-auto rounded-xl">
			<table class="data-table min-w-[900px]">
				<caption class="sr-only">{m.swarm_networks_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.networks_col_driver()}</th>
						<th scope="col">{m.swarm_col_flags()}</th>
						<th scope="col">{m.networks_col_subnets()}</th>
						<th scope="col">{m.swarm_col_services()}</th>
						<th scope="col">{m.col_created()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each networks as n (n.id)}
						<tr>
							<td>
								<div class="font-semibold">{n.name}</div>
								<div class="text-xs text-ink-muted">
									{n.stack ? m.swarm_stack_of({ name: n.stack }) : n.id.slice(0, 12)}
								</div>
							</td>
							<td>{n.driver}</td>
							<td>
								<div class="flex flex-wrap gap-1">
									{#each [[n.ingress, m.swarm_flag_ingress()], [n.attachable, m.swarm_flag_attachable()], [n.internal, m.swarm_flag_internal()], [n.encrypted, m.swarm_flag_encrypted()]] as [on, label] (label)}
										{#if on}
											<span
												class="rounded-full bg-chip-neutral px-2 py-0.5 text-[11px] font-semibold"
											>
												{label}
											</span>
										{/if}
									{/each}
								</div>
							</td>
							<td class="font-mono text-xs text-ink-muted">{n.subnets?.join(', ') || '–'}</td>
							<td class="max-w-72 text-[13px]">
								{n.services.length ? n.services.join(', ') : '–'}
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								{#if n.created}
									<time datetime={n.created} title={formatDateTime(n.created)}>
										{formatRelative(n.created)}
									</time>
								{:else}–{/if}
							</td>
							<td class="w-12 text-right">
								{#if canManage && !n.ingress}
									<button
										type="button"
										class="btn-ghost grid size-8 place-items-center rounded-md text-danger-ink"
										aria-label={m.network_remove_label({ name: n.name })}
										title={m.action_remove()}
										onclick={() => {
											removeTarget = n;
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
							<td colspan="7" class="py-10 text-center text-ink-muted">
								{m.swarm_networks_empty()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{:else if env && env.status === 'online' && !networks && !failure}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
</div>

<Modal bind:open={createOpen} title={m.swarm_network_create()} size="form">
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={create} novalidate>
		<label class="flex flex-col gap-1.5">
			<span class="text-xs font-semibold text-ink-muted">{m.col_name()}</span>
			<input class="input" bind:value={name} maxlength={63} autocomplete="off" required />
		</label>
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" bind:checked={attachable} />{m.swarm_network_attachable()}
		</label>
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" bind:checked={internal} />{m.swarm_network_internal()}
		</label>
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" bind:checked={encrypted} />{m.swarm_network_encrypted()}
		</label>
		<label class="flex flex-col gap-1.5">
			<span class="text-xs font-semibold text-ink-muted">{m.swarm_network_subnet()}</span>
			<input
				class="input font-mono text-[13px]"
				bind:value={subnet}
				placeholder="10.20.0.0/24"
				autocomplete="off"
			/>
		</label>
		{#if createError}<Notice kind="error">{createError}</Notice>{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (createOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={!name.trim() || busy}>
			{m.swarm_network_create()}
		</button>
	{/snippet}
</Modal>

<ConfirmDialog
	bind:open={removeOpen}
	title={m.swarm_network_remove_title({ name: removeTarget?.name ?? '' })}
	description={m.swarm_network_remove_text()}
	confirmLabel={m.action_remove()}
	danger
	{busy}
	onconfirm={remove}
/>
