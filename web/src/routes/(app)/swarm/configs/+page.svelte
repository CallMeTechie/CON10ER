<script lang="ts">
	import { page } from '$app/state';
	import { FileText, KeyRound, Plus, Trash2 } from '@lucide/svelte';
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
	import { swarmEnvId, swarmReady, type SwarmObject } from '#lib/swarm.ts';

	type Kind = 'configs' | 'secrets';

	const uid = $props.id();
	let environments = $state<Environment[] | undefined>();
	let configs = $state<SwarmObject[] | undefined>();
	let secrets = $state<SwarmObject[] | undefined>();
	let failure = $state('');
	let createKind = $state<Kind>('configs');
	let createOpen = $state(false);
	let name = $state('');
	let data = $state('');
	let createError = $state('');
	let busy = $state(false);
	let removeTarget = $state<{ kind: Kind; obj: SwarmObject } | undefined>();
	let removeOpen = $state(false);

	const envId = $derived(swarmEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(environments?.find((e) => e.id === envId));
	const ready = $derived(swarmReady(env));
	const canManage = $derived(session.canEnv('swarm:manage', envId));
	const nameValid = $derived(/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/.test(name.trim()));

	useBreadcrumbs(() => [
		...(env ? [{ label: env.name, href: '/hosts' }] : []),
		{ label: m.swarm_configs_title() }
	]);

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!swarmReady(environments.find((e) => e.id === envId))) {
				configs = secrets = [];
				return;
			}
			const path = { params: { path: { envId } } };
			[configs, secrets] = await Promise.all([
				call(api.GET('/environments/{envId}/swarm/configs', path)),
				call(api.GET('/environments/{envId}/swarm/secrets', path))
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);

	function openCreate(kind: Kind) {
		createKind = kind;
		name = data = createError = '';
		createOpen = true;
	}

	async function create(e: SubmitEvent) {
		e.preventDefault();
		if (!nameValid || !data || busy) return;
		busy = true;
		createError = '';
		try {
			const body = { name: name.trim(), data };
			const path = { params: { path: { envId } }, body };
			const o =
				createKind === 'configs'
					? await call(api.POST('/environments/{envId}/swarm/configs', path))
					: await call(api.POST('/environments/{envId}/swarm/secrets', path));
			data = '';
			toasts.success(m.swarm_object_created({ name: o.name }));
			createOpen = false;
			await refresh();
		} catch (err) {
			createError = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function remove() {
		const t = removeTarget;
		if (!t) return;
		busy = true;
		try {
			const path = { params: { path: { envId, objectId: t.obj.id } } };
			if (t.kind === 'configs') {
				await call(api.DELETE('/environments/{envId}/swarm/configs/{objectId}', path));
			} else {
				await call(api.DELETE('/environments/{envId}/swarm/secrets/{objectId}', path));
			}
			toasts.success(m.swarm_object_removed({ name: t.obj.name }));
			removeOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const sections = $derived([
		{
			kind: 'configs' as Kind,
			title: m.swarm_configs_tab(),
			items: configs,
			icon: FileText,
			create: m.swarm_config_create(),
			empty: m.swarm_configs_empty(),
			caption: m.swarm_configs_caption()
		},
		{
			kind: 'secrets' as Kind,
			title: m.swarm_secrets_tab(),
			items: secrets,
			icon: KeyRound,
			create: m.swarm_secret_create(),
			empty: m.swarm_secrets_empty(),
			caption: m.swarm_secrets_caption()
		}
	]);
</script>

<svelte:head><title>{m.swarm_configs_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<SwarmHeader title={m.swarm_configs_title()} subtitle={m.swarm_configs_subtitle()} />
	<SwarmGate {environments} {env} {failure} />

	{#if ready && configs && secrets}
		<div class="grid items-start gap-4 @main-xl:grid-cols-2">
			{#each sections as sec (sec.kind)}
				{@const Icon = sec.icon}
				<section class="card overflow-hidden rounded-xl" aria-labelledby="{uid}-{sec.kind}">
					<div class="flex items-center justify-between gap-3 border-b border-line px-4 py-3">
						<h2
							id="{uid}-{sec.kind}"
							class="flex items-center gap-2 font-display text-base font-bold"
						>
							<Icon class="size-4 text-ink-muted" aria-hidden="true" />{sec.title}
						</h2>
						{#if canManage}
							<button
								type="button"
								class="btn btn-secondary btn-sm"
								onclick={() => openCreate(sec.kind)}
							>
								<Plus class="size-4" aria-hidden="true" />{sec.create}
							</button>
						{/if}
					</div>
					<div class="overflow-x-auto">
						<table class="data-table">
							<caption class="sr-only">{sec.caption}</caption>
							<thead>
								<tr>
									<th scope="col">{m.col_name()}</th>
									<th scope="col">{m.swarm_col_used_by()}</th>
									<th scope="col">{m.col_created()}</th>
									<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
								</tr>
							</thead>
							<tbody>
								{#each sec.items ?? [] as o (o.id)}
									<tr>
										<td>
											<div class="font-semibold break-all">{o.name}</div>
											<div class="text-xs text-ink-muted">
												{o.stack
													? m.swarm_stack_of({ name: o.stack })
													: o.id.slice(0, 12)}{sec.kind === 'secrets'
													? ` · ${m.swarm_value_hidden()}`
													: ''}
											</div>
										</td>
										<td class="text-[13px]">
											{#if o.services.length}{o.services.join(', ')}{:else}<span
													class="text-ink-muted"
												>
													{m.swarm_unused()}
												</span>{/if}
										</td>
										<td class="whitespace-nowrap text-ink-muted">
											{#if o.createdAt}
												<time datetime={o.createdAt} title={formatDateTime(o.createdAt)}>
													{formatRelative(o.createdAt)}
												</time>
											{:else}–{/if}
										</td>
										<td class="w-12 text-right">
											{#if canManage}
												<button
													type="button"
													class="btn-ghost grid size-8 place-items-center rounded-md text-danger-ink"
													aria-label={m.action_remove() + ' ' + o.name}
													title={m.action_remove()}
													onclick={() => {
														removeTarget = { kind: sec.kind, obj: o };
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
										<td colspan="4" class="py-8 text-center text-ink-muted">{sec.empty}</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				</section>
			{/each}
		</div>
	{:else if env && env.status === 'online' && !configs && !failure}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
</div>

<Modal
	bind:open={createOpen}
	title={createKind === 'configs' ? m.swarm_config_create() : m.swarm_secret_create()}
	size="form"
>
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={create} novalidate>
		<label class="flex flex-col gap-1.5">
			<span class="text-xs font-semibold text-ink-muted">{m.col_name()}</span>
			<input
				class="input font-mono text-[13px]"
				bind:value={name}
				maxlength={64}
				autocomplete="off"
				spellcheck="false"
				aria-invalid={!!name && !nameValid}
			/>
			{#if name && !nameValid}
				<span class="text-xs text-danger-ink">{m.swarm_object_name_invalid()}</span>
			{/if}
		</label>
		<label class="flex flex-col gap-1.5">
			<span class="flex items-center gap-1.5 text-xs font-semibold text-ink-muted">
				{createKind === 'configs' ? m.swarm_object_content() : m.swarm_secret_value()}
				{#if createKind === 'secrets'}
					<HelpButton id="swarm.secrets" label={m.swarm_secret_value()} />
				{/if}
			</span>
			{#if createKind === 'configs'}
				<textarea
					class="input h-auto min-h-40 py-2 font-mono text-[13px]"
					rows="8"
					bind:value={data}
					spellcheck="false"></textarea>
			{:else}
				<input
					class="input font-mono text-[13px]"
					type="password"
					bind:value={data}
					autocomplete="new-password"
				/>
				<span class="text-xs text-ink-muted">{m.swarm_secret_value_hint()}</span>
			{/if}
		</label>
		{#if createError}<Notice kind="error">{createError}</Notice>{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (createOpen = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{uid}-form"
			class="btn btn-primary"
			disabled={!nameValid || !data || busy}
		>
			{createKind === 'configs' ? m.swarm_config_create() : m.swarm_secret_create()}
		</button>
	{/snippet}
</Modal>

<ConfirmDialog
	bind:open={removeOpen}
	title={m.swarm_object_remove_title({ name: removeTarget?.obj.name ?? '' })}
	description={m.swarm_object_remove_text()}
	confirmLabel={m.action_remove()}
	danger
	{busy}
	onconfirm={remove}
/>
