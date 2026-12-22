<script lang="ts">
	import {
		Building2,
		ExternalLink,
		FlaskConical,
		KeyRound,
		Network,
		Pencil,
		Plus,
		Trash2
	} from '@lucide/svelte';
	import ConfirmDialog from '../ConfirmDialog.svelte';
	import CopyButton from '../CopyButton.svelte';
	import GroupMappingsDialog from '../GroupMappingsDialog.svelte';
	import IdentityProviderDialog from '../IdentityProviderDialog.svelte';
	import Notice from '../Notice.svelte';
	import PageHeader from '../PageHeader.svelte';
	import Spinner from '../Spinner.svelte';
	import StatusChip from '../StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type IdentityProvider,
		type IdentityProviderTestResult
	} from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { planName } from '#lib/cloud.svelte.ts';
	import { idpTestProblem } from '#lib/idp.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	let sso = $state<components['schemas']['CloudSso'] | undefined>();
	let failure = $state('');
	let editOpen = $state(false);
	let editing = $state<IdentityProvider | undefined>();
	let mappingsOpen = $state(false);
	let deleteOpen = $state(false);
	let target = $state<IdentityProvider | undefined>();
	let busy = $state(false);
	/** Provider whose connection is being tested. */
	let testing = $state('');
	let results = $state<Record<string, IdentityProviderTestResult>>({});

	const active = $derived(sso?.providers.find((p) => p.enabled));
	const full = $derived(!!sso && sso.providers.length >= sso.maxProviders);

	const steps = [
		{ title: m.csso_step1, text: m.csso_step1_text },
		{ title: m.csso_step2, text: m.csso_step2_text },
		{ title: m.csso_step3, text: m.csso_step3_text },
		{ title: m.csso_step4, text: m.csso_step4_text }
	];

	async function load() {
		try {
			sso = await call(api.GET('/cloud/workspace/sso'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	function edit(p?: IdentityProvider) {
		editing = p;
		editOpen = true;
	}

	function saved(p: IdentityProvider) {
		toasts.success(m.idp_saved({ name: p.name }));
		delete results[p.id];
		void load();
	}

	async function test(p: IdentityProvider) {
		testing = p.id;
		delete results[p.id];
		try {
			results[p.id] = await call(
				api.POST('/cloud/workspace/sso/{providerId}/test', {
					params: { path: { providerId: p.id } }
				})
			);
		} catch (err) {
			results[p.id] = { ok: false, error: errorMessage(err) };
		} finally {
			testing = '';
		}
	}

	async function confirmDelete() {
		const p = target;
		if (!p) return;
		busy = true;
		try {
			await call(
				api.DELETE('/cloud/workspace/sso/{providerId}', { params: { path: { providerId: p.id } } })
			);
			toasts.success(m.idp_deleted({ name: p.name }));
			deleteOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.idp_delete_failed({ name: p.name }), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

{#snippet copyLine(label: string, value: string, hint?: string)}
	<div class="flex min-w-0 flex-col gap-1.5">
		<span class="text-sm font-medium">{label}</span>
		<div class="flex items-center gap-2">
			<code class="min-w-0 flex-1 rounded-md bg-chip-neutral px-2 py-1.5 text-xs break-all">
				{value}
			</code>
			<CopyButton text={value} />
		</div>
		{#if hint}<p class="text-xs text-ink-faint">{hint}</p>{/if}
	</div>
{/snippet}

<div class="flex flex-col gap-5">
	<PageHeader title={m.csso_nav()} subtitle={m.csso_subtitle()}>
		{#snippet actions()}
			{#if sso?.available}
				<button type="button" class="btn btn-primary" onclick={() => edit()} disabled={full}>
					<Plus class="size-4" aria-hidden="true" />{m.csso_add()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	{#if failure}<Notice kind="error" title={m.idp_load_failed()}>{failure}</Notice>{/if}
	{#if !sso}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		{#if !sso.available}
			<section
				class="card flex items-start gap-4 p-5 max-sm:flex-col"
				aria-labelledby="csso-plan-heading"
			>
				<span
					class="grid size-11 shrink-0 place-items-center rounded-xl bg-chip-warn text-warning-ink"
					aria-hidden="true"
				>
					<Building2 class="size-[22px]" />
				</span>
				<div class="flex min-w-0 flex-1 flex-col gap-3">
					<h2 id="csso-plan-heading" class="font-display text-lg font-semibold">
						{m.csso_plan_title({ plan: planName(sso.plan) })}
					</h2>
					<p class="text-sm text-ink-muted">{m.csso_plan_text()}</p>
					{#if sso.providers.length}
						<p class="text-sm text-ink-muted">{m.csso_plan_kept()}</p>
					{/if}
					<div>
						<a class="btn btn-primary" href={sso.upgradeUrl} target="_blank" rel="noopener">
							<ExternalLink class="size-4" aria-hidden="true" />{m.cloud_lim_upgrade()}
						</a>
					</div>
				</div>
			</section>
		{:else}
			<section class="card flex flex-col gap-4 p-5" aria-labelledby="csso-link-heading">
				<div>
					<h2 id="csso-link-heading" class="font-display text-lg font-semibold">
						{m.csso_link_title()}
					</h2>
					<p class="mt-1 text-sm text-ink-muted">{m.csso_link_text()}</p>
				</div>
				<div class="grid gap-4 sm:grid-cols-[2fr_1fr]">
					{@render copyLine(
						m.csso_link_direct(),
						sso.loginUrl,
						active ? m.csso_link_first({ name: active.name }) : m.csso_link_none()
					)}
					{@render copyLine(m.csso_link_slug(), sso.slug)}
				</div>
				<p class="flex items-center gap-2 text-xs text-ink-muted">
					<KeyRound class="size-3.5 shrink-0" aria-hidden="true" />{m.csso_link_password()}
				</p>
			</section>
		{/if}

		{#if sso.available || sso.providers.length}
			<section class="flex flex-col gap-3" aria-labelledby="csso-providers-heading">
				<h2 id="csso-providers-heading" class="font-display text-lg font-semibold">
					{m.csso_providers()}
				</h2>
				{#each sso.providers as p (p.id)}
					{@const result = results[p.id]}
					<article class="card flex flex-col gap-4 p-5" aria-label={p.name}>
						<div class="flex flex-wrap items-start justify-between gap-3">
							<div class="min-w-0">
								<h3 class="flex flex-wrap items-center gap-2 font-semibold">
									{p.name}
									<StatusChip
										small
										tone={p.enabled && sso.available ? 'ok' : 'neutral'}
										label={p.enabled ? m.idp_status_enabled() : m.idp_status_disabled()}
									/>
								</h3>
								<p class="mt-0.5 text-xs break-all text-ink-faint">{p.oidc?.issuer}</p>
								<p class="mt-1 text-xs text-ink-muted">
									{m.csso_new_accounts()}: {p.jitProvisioning
										? m.idp_jit_on({ role: roleLabel(p.defaultRole ?? '') })
										: m.idp_jit_off()}
								</p>
							</div>
							<div class="flex flex-wrap gap-2">
								{#if sso.available}
									<button
										type="button"
										class="btn btn-secondary btn-sm"
										disabled={!!testing}
										onclick={() => test(p)}
									>
										<FlaskConical class="size-4" aria-hidden="true" />
										{testing === p.id ? m.idp_test_running() : m.csso_test()}
									</button>
									<button
										type="button"
										class="btn btn-secondary btn-sm"
										onclick={() => {
											target = p;
											mappingsOpen = true;
										}}
									>
										<Network class="size-4" aria-hidden="true" />{m.csso_mappings()}
									</button>
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md"
										aria-label={m.idp_edit_label({ name: p.name })}
										onclick={() => edit(p)}
									>
										<Pencil class="size-4" aria-hidden="true" />
									</button>
								{/if}
								<button
									type="button"
									class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
									aria-label="{m.common_delete()}: {p.name}"
									onclick={() => {
										target = p;
										deleteOpen = true;
									}}
								>
									<Trash2 class="size-4" aria-hidden="true" />
								</button>
							</div>
						</div>
						{#if result}
							<div role="status">
								{#if result.ok}
									<Notice kind="success" title={m.csso_test_ok()}>{m.csso_test_next()}</Notice>
								{:else}
									<Notice kind="error" title={m.idp_test_failed()}>{idpTestProblem(result)}</Notice>
								{/if}
							</div>
						{/if}
						{#if sso.available}
							{@render copyLine(
								m.idp_field_callback(),
								p.callbackUrl ?? '',
								m.csso_redirect_hint()
							)}
							{#if sso.providers.length > 1 && p.enabled && p.loginUrl}
								{@render copyLine(m.csso_own_link(), p.loginUrl)}
							{/if}
						{/if}
					</article>
				{:else}
					<div class="card flex flex-col items-center gap-2 px-5 py-8 text-center">
						<Building2 class="size-6 text-ink-faint" aria-hidden="true" />
						<p class="font-medium">{m.csso_empty_title()}</p>
						<p class="text-sm text-ink-muted">{m.csso_empty_text()}</p>
					</div>
				{/each}
				{#if full}
					<p class="text-xs text-ink-faint">{m.csso_max({ max: sso.maxProviders })}</p>
				{/if}
			</section>
		{/if}

		{#if sso.available}
			<section class="card flex flex-col gap-4 p-5" aria-labelledby="csso-guide-heading">
				<h2 id="csso-guide-heading" class="font-display text-lg font-semibold">
					{m.csso_guide_title()}
				</h2>
				<ol class="flex flex-col gap-4">
					{#each steps as s, i (i)}
						<li class="flex gap-3">
							<span
								class="grid size-6 shrink-0 place-items-center rounded-full bg-lv-tenant-bg text-xs font-bold text-lv-tenant"
								aria-hidden="true"
							>
								{i + 1}
							</span>
							<div class="min-w-0">
								<h3 class="text-sm font-semibold">{s.title()}</h3>
								<p class="mt-0.5 text-sm text-ink-muted">{s.text()}</p>
							</div>
						</li>
					{/each}
				</ol>
				<ul class="flex list-disc flex-col gap-1 pl-5 text-xs text-ink-muted">
					<li>{m.csso_note_accounts()}</li>
					<li>{m.csso_note_limit()}</li>
				</ul>
			</section>
		{/if}
	{/if}
</div>

<IdentityProviderDialog bind:open={editOpen} provider={editing} tenant onsaved={saved} />
<GroupMappingsDialog bind:open={mappingsOpen} provider={target} tenant />

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.idp_delete_title({ name: target?.name ?? '' })}
	description={m.csso_delete_text()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirmDelete}
/>
