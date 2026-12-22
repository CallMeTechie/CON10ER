<script lang="ts">
	import { secretField } from '#lib/autofill.ts';
	import { goto } from '$app/navigation';
	import { Archive, Check, Eye, EyeOff, Info, TriangleAlert } from '@lucide/svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		bytes,
		passphraseStrength,
		suggestPassphrase,
		type FullBackupEstimate,
		type FullBackupOverview,
		type Scope
	} from '#lib/fullbackup.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		overview,
		scope = 'tenant',
		stacks,
		tenantId,
		tenantName,
		tenantKey = false,
		everything = false,
		oncreated
	}: {
		open?: boolean;
		overview: FullBackupOverview | undefined;
		scope?: Scope;
		/** Preselected stacks: a partial backup (steps 2–4 of the partial page). */
		stacks?: string[];
		/** Platform administrators: export this tenant (its admins are told). */
		tenantId?: string;
		tenantName?: string;
		/** Whether that tenant has a backup key. */
		tenantKey?: boolean;
		/** "Alles herunterladen" of CON10ER Cloud: with the data, as a download. */
		everything?: boolean;
		oncreated?: () => void;
	} = $props();

	const partial = $derived(!!stacks?.length);
	const kind = $derived(scope === 'server' ? 'server' : partial ? 'partial' : 'tenant');
	const name = $derived(
		tenantName ?? (scope === 'server' ? m.fb_the_server() : (overview?.tenant?.name ?? ''))
	);

	let withData = $state(false);
	let selected = $state<Record<string, boolean>>({});
	let encryption = $state<'key' | 'passphrase'>('key');
	let passphrase = $state('');
	let repeat = $state('');
	let show = $state(false);
	let hint = $state('');
	let destination = $state<'download' | 'target' | 'both'>('download');
	let repositoryId = $state('');
	let estimate = $state<FullBackupEstimate | undefined>();
	let busy = $state(false);
	let failure = $state('');

	const keyOK = $derived(tenantId ? tenantKey : !!overview?.key.configured);
	// The operator's export of a tenant is downloaded (the tenant's targets are its own).
	const targets = $derived(tenantId ? [] : (overview?.targets ?? []));

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			wasOpen = true;
			failure = '';
			passphrase = repeat = hint = '';
			encryption = keyOK ? 'key' : 'passphrase';
			withData = partial || everything;
			repositoryId = overview?.schedule?.repositoryId ?? targets[0]?.id ?? '';
			destination = repositoryId && !everything ? 'both' : 'download';
			void loadEstimate();
		}
		if (!open) wasOpen = false;
	});

	async function loadEstimate() {
		estimate = undefined;
		try {
			const e = await call(
				api.POST('/full-backups/estimate', {
					params: { query: { scope } },
					body: {
						kind,
						stacks,
						withData: true,
						encryption: 'key',
						destination: 'download',
						tenantId,
						repositoryId: repositoryId || undefined
					}
				})
			);
			estimate = e;
			selected = Object.fromEntries(e.volumes.map((v) => [v.key, !v.cache]));
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const chosen = $derived(estimate?.volumes.filter((v) => selected[v.key]) ?? []);
	const dataBytes = $derived(chosen.reduce((a, v) => a + (v.size ?? 0), 0));
	const totalBytes = $derived((estimate?.refBytes ?? 0) + (withData ? dataBytes : 0));
	const minutes = $derived(Math.max(1, Math.round(totalBytes / (40 * 1024 * 1024) / 60)));
	const strength = $derived(passphraseStrength(passphrase));
	const passOK = $derived(passphrase.length >= 12 && passphrase === repeat);
	const ready = $derived(
		!busy &&
			(encryption === 'key' ? keyOK : passOK) &&
			(destination === 'download' || !!repositoryId)
	);
	const repoName = $derived(targets.find((t) => t.id === repositoryId)?.name ?? '');
	const folder = $derived(overview?.schedule?.folder || 'komplett');

	function suggest() {
		passphrase = suggestPassphrase();
		repeat = passphrase;
		show = true;
	}

	async function submit() {
		busy = true;
		failure = '';
		try {
			await call(
				api.POST('/full-backups', {
					params: { query: { scope } },
					body: {
						kind,
						stacks,
						tenantId,
						withData,
						volumes: withData ? chosen.map((v) => v.key) : undefined,
						encryption,
						passphrase: encryption === 'passphrase' ? passphrase : undefined,
						hint: hint.trim() || undefined,
						destination,
						repositoryId: destination === 'download' ? undefined : repositoryId,
						folder: overview?.schedule?.folder || undefined
					}
				})
			);
			toasts.success(m.fb_started(), m.fb_started_detail());
			open = false;
			oncreated?.();
			if (partial) void goto('/backups?tab=complete');
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={partial ? m.fb_create_partial_title() : m.fb_create_title()}
	description={m.fb_create_sub({ name })}
	size="xl"
	top
>
	{#snippet leading()}
		<span class="grid size-9 place-items-center rounded-lg bg-select text-brand-blue">
			<Archive class="size-4" aria-hidden="true" />
		</span>
	{/snippet}
	<div class="flex flex-col gap-5">
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if scope !== 'server'}
			<fieldset class="flex flex-col gap-2">
				<legend class="label-caps mb-2">{m.fb_sec_scope()}</legend>
				<div class="grid gap-3 sm:grid-cols-2">
					<label class="fb-choice" class:fb-on={!partial}>
						<input type="radio" name="fb-scope" checked={!partial} disabled={partial} />
						<span>
							<b>{meCloud() ? m.cloud_fb_scope_tenant() : m.fb_scope_tenant()}</b>
							<span class="fb-hint">{m.fb_scope_tenant_hint({ name })}</span>
						</span>
					</label>
					<label class="fb-choice" class:fb-on={partial}>
						<input
							type="radio"
							name="fb-scope"
							checked={partial}
							onchange={() => {
								open = false;
								void goto('/backups/complete/partial');
							}}
						/>
						<span>
							<b>{m.fb_partial()}</b>
							<span class="fb-hint">
								{partial
									? m.fb_partial_chosen({ n: stacks?.length ?? 0 })
									: meCloud()
										? m.cloud_fb_partial_hint()
										: m.fb_partial_hint()}
							</span>
						</span>
					</label>
				</div>
			</fieldset>
		{/if}

		<fieldset class="flex flex-col gap-2">
			<legend class="label-caps mb-2">{scope === 'server' ? '1' : '2'} · {m.fb_sec_data()}</legend>
			<div class="grid gap-3 sm:grid-cols-2">
				<label class="fb-choice" class:fb-on={!withData}>
					<input
						type="radio"
						name="fb-data"
						checked={!withData}
						onchange={() => (withData = false)}
					/>
					<span class="flex-1">
						<span class="flex justify-between gap-2">
							<b>{meCloud() ? m.cloud_fb_data_leave() : m.fb_data_leave()}</b><span
								class="font-mono text-xs text-ink-muted"
							>
								≈ {bytes(estimate?.refBytes)}
							</span>
						</span>
						<span class="fb-hint">
							{meCloud() ? m.cloud_fb_data_leave_hint() : m.fb_data_leave_hint()}
						</span>
					</span>
				</label>
				<label class="fb-choice" class:fb-on={withData}>
					<input
						type="radio"
						name="fb-data"
						checked={withData}
						onchange={() => (withData = true)}
					/>
					<span class="flex-1">
						<span class="flex justify-between gap-2">
							<b>{meCloud() ? m.cloud_fb_data_include() : m.fb_data_include()}</b><span
								class="font-mono text-xs font-bold"
							>
								≈ {bytes(dataBytes)}
							</span>
						</span>
						<span class="fb-hint">
							{meCloud() ? m.cloud_fb_data_include_hint() : m.fb_data_include_hint()}
						</span>
					</span>
				</label>
			</div>
			{#if withData}
				<div class="rounded-lg border border-line bg-brand-light p-3">
					{#if !estimate}
						<p class="text-sm text-ink-muted">{m.common_loading()}</p>
					{:else if !estimate.volumes.length}
						<p class="text-sm text-ink-muted">{m.fb_no_volumes()}</p>
					{:else}
						<ul class="flex flex-col gap-1.5">
							{#each estimate.volumes as v (v.key)}
								<li class="flex items-center gap-3 text-[13px]">
									<input
										id="fbv-{v.key}"
										type="checkbox"
										class="size-4"
										bind:checked={selected[v.key]}
									/>
									<label for="fbv-{v.key}" class="min-w-0 flex-1 truncate font-mono">
										{v.name}
									</label>
									<span class="text-xs text-ink-muted">
										{v.bind ? m.fb_bind_mount() + ' · ' : ''}{m.fb_stack_named({
											name: v.stack ?? ''
										})}{v.cache ? ' · ' + m.fb_cache() : ''}
									</span>
									<span class="w-20 text-right font-mono tabular-nums">
										{v.size != null ? bytes(v.size) : '–'}
									</span>
								</li>
							{/each}
						</ul>
					{/if}
					<p class="mt-2 text-xs text-ink-muted">
						{meCloud() ? m.cloud_fb_data_stop_hint() : m.fb_data_stop_hint()}
					</p>
				</div>
			{/if}
		</fieldset>

		<fieldset class="flex flex-col gap-2">
			<legend class="label-caps mb-2">
				{scope === 'server' ? '2' : '3'} · {m.fb_sec_crypto()}
			</legend>
			<div class="grid gap-3 sm:grid-cols-2">
				<label class="fb-choice" class:fb-on={encryption === 'key'} class:opacity-60={!keyOK}>
					<input
						type="radio"
						name="fb-crypto"
						checked={encryption === 'key'}
						disabled={!keyOK}
						onchange={() => (encryption = 'key')}
					/>
					<span>
						<b>
							{scope === 'server'
								? m.fb_key_server()
								: meCloud()
									? m.cloud_fb_key_tenant()
									: m.fb_key_tenant()}
						</b>
						<span class="fb-hint">
							{#if tenantId}
								{keyOK ? m.fb_key_foreign() : m.fb_key_missing_tenant()}
							{:else if keyOK}
								{m.fb_key_hint()}
								{m.fb_fingerprint()} <code class="font-mono">{overview?.key.fingerprint}</code>.
							{:else}
								{m.fb_key_missing()}
							{/if}
						</span>
					</span>
				</label>
				<label class="fb-choice" class:fb-on={encryption === 'passphrase'}>
					<input
						type="radio"
						name="fb-crypto"
						checked={encryption === 'passphrase'}
						onchange={() => (encryption = 'passphrase')}
					/>
					<span>
						<b>{m.fb_own_passphrase()}</b>
						<span class="fb-hint">
							{meCloud() ? m.cloud_fb_own_passphrase_hint() : m.fb_own_passphrase_hint()}
						</span>
					</span>
				</label>
			</div>
			{#if encryption === 'passphrase'}
				<div class="grid gap-4 rounded-lg border border-line bg-brand-light p-4 sm:grid-cols-2">
					<div class="flex flex-col gap-1.5">
						<label for="fb-pass" class="text-sm font-semibold">{m.fb_passphrase()}</label>
						<div class="relative">
							<input
								id="fb-pass"
								class="input pr-10 font-mono"
								{...secretField('fullbackup-phrase')}
								type={show ? 'text' : 'password'}
								bind:value={passphrase}
							/>
							<button
								type="button"
								class="btn-ghost absolute top-1/2 right-2 grid size-7 -translate-y-1/2 place-items-center rounded"
								aria-label={show ? m.fb_hide() : m.fb_show()}
								onclick={() => (show = !show)}
							>
								{#if show}<EyeOff class="size-4" aria-hidden="true" />{:else}<Eye
										class="size-4"
										aria-hidden="true"
									/>{/if}
							</button>
						</div>
						<div class="grid grid-cols-5 gap-1" aria-hidden="true">
							{#each [0, 1, 2, 3, 4] as i (i)}
								<span
									class="h-1 rounded-full {i < strength.score
										? strength.score >= 4
											? 'bg-success-ink'
											: strength.score >= 2
												? 'bg-status-warning'
												: 'bg-status-danger'
										: 'bg-line'}"
								></span>
							{/each}
						</div>
						<span class="text-xs text-ink-muted">
							{passphrase
								? m.fb_strength({
										level:
											strength.score >= 4
												? m.fb_strong()
												: strength.score >= 2
													? m.fb_medium()
													: m.fb_weak(),
										words: strength.words
									})
								: m.fb_min_chars()}
							·
							<button
								type="button"
								class="font-semibold text-brand-blue hover:underline"
								onclick={suggest}
							>
								{m.fb_suggest()}
							</button>
						</span>
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="fb-repeat" class="text-sm font-semibold">{m.fb_repeat()}</label>
						<div class="relative">
							<input
								id="fb-repeat"
								class="input pr-10 font-mono"
								{...secretField('fullbackup-phrase-repeat')}
								type={show ? 'text' : 'password'}
								bind:value={repeat}
								aria-invalid={repeat.length > 0 && repeat !== passphrase}
							/>
							{#if repeat && repeat === passphrase}
								<Check
									class="absolute top-1/2 right-3 size-4 -translate-y-1/2 text-success-ink"
									aria-hidden="true"
								/>
							{/if}
						</div>
						<span class="text-xs text-ink-muted">
							{repeat ? (repeat === passphrase ? m.fb_match() : m.fb_no_match()) : ''}
						</span>
					</div>
					<div class="flex flex-col gap-1.5 sm:col-span-2">
						<label for="fb-hint" class="text-sm font-semibold">
							{m.fb_hint_label()} <span class="font-normal text-ink-muted">{m.fb_hint_note()}</span>
						</label>
						<input id="fb-hint" class="input" maxlength="200" bind:value={hint} />
					</div>
				</div>
				<div
					class="flex gap-3 rounded-lg border border-status-warning/50 bg-chip-warn p-3 text-[13px]"
				>
					<TriangleAlert class="mt-0.5 size-4 flex-none text-warning-ink" aria-hidden="true" />
					<span><b>{m.fb_no_way_back()}</b> {m.fb_no_way_back_text()}</span>
				</div>
			{/if}
		</fieldset>

		<fieldset class="flex flex-col gap-2">
			<legend class="label-caps mb-2">{scope === 'server' ? '3' : '4'} · {m.fb_sec_where()}</legend>
			<div class="grid gap-3 sm:grid-cols-3">
				<label class="fb-choice" class:fb-on={destination === 'download'}>
					<input
						type="radio"
						name="fb-dest"
						checked={destination === 'download'}
						onchange={() => (destination = 'download')}
					/>
					<span>
						<b>{m.fb_dest_download()}</b><span class="fb-hint">{m.fb_dest_download_hint()}</span>
					</span>
				</label>
				<label
					class="fb-choice"
					class:fb-on={destination === 'target'}
					class:opacity-60={!targets.length}
				>
					<input
						type="radio"
						name="fb-dest"
						checked={destination === 'target'}
						disabled={!targets.length}
						onchange={() => (destination = 'target')}
					/>
					<span>
						<b>{m.fb_dest_target()}</b><span class="fb-hint">
							{repoName ? `${repoName} · /${folder}` : m.fb_no_target()}
						</span>
					</span>
				</label>
				<label
					class="fb-choice"
					class:fb-on={destination === 'both'}
					class:opacity-60={!targets.length}
				>
					<input
						type="radio"
						name="fb-dest"
						checked={destination === 'both'}
						disabled={!targets.length}
						onchange={() => (destination = 'both')}
					/>
					<span><b>{m.fb_dest_both()}</b><span class="fb-hint">{m.fb_dest_both_hint()}</span></span>
				</label>
			</div>
			{#if destination !== 'download' && targets.length > 1}
				<label class="flex items-center gap-3 text-sm">
					{m.fb_target_label()}
					<select class="input max-w-xs" bind:value={repositoryId}>
						{#each targets as t (t.id)}<option value={t.id}>{t.name}</option>{/each}
					</select>
				</label>
			{/if}
		</fieldset>

		<div class="flex gap-3 rounded-lg border border-select-line bg-select p-3.5 text-[13px]">
			<Info class="mt-0.5 size-4 flex-none text-brand-blue" aria-hidden="true" />
			<span>
				<b>
					{m.fb_estimate({ size: bytes(totalBytes), min: minutes })}{estimate?.freeOnTarget !=
						null && destination !== 'download'
						? ' · ' + m.fb_free_on_target({ size: bytes(estimate.freeOnTarget) })
						: ''}
				</b>
				<span class="mt-0.5 block text-xs text-ink-muted">
					{m.fb_filename()} <code class="font-mono">{estimate?.fileName ?? '…'}</code> · {m.fb_after_probe()}
				</span>
			</span>
		</div>
	</div>
	{#snippet footer()}
		<p class="mr-auto max-w-sm text-xs text-ink-muted">
			{scope === 'server'
				? m.fb_footer_server()
				: meCloud()
					? m.cloud_fb_footer_tenant()
					: m.fb_footer_tenant()}
		</p>
		<button type="button" class="btn btn-neutral" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="button" class="btn btn-primary" disabled={!ready} onclick={submit}>
			<Archive class="size-4" aria-hidden="true" />{busy ? m.fb_creating() : m.fb_create()}
		</button>
	{/snippet}
</Modal>

<style>
	.fb-choice {
		display: flex;
		gap: 12px;
		align-items: flex-start;
		padding: 14px 16px;
		border: 1px solid var(--color-line);
		border-radius: 10px;
		background: var(--color-card);
		cursor: pointer;
		font-size: 14px;
	}
	.fb-choice.fb-on {
		border: 2px solid var(--color-brand-blue);
		background: var(--color-select);
		padding: 13px 15px;
	}
	.fb-choice input {
		margin-top: 3px;
		width: 16px;
		height: 16px;
		flex: none;
		accent-color: var(--color-brand-blue);
	}
	.fb-choice b {
		display: block;
		font-weight: 600;
	}
	.fb-hint {
		display: block;
		margin-top: 2px;
		font-size: 13px;
		line-height: 1.45;
		color: var(--color-ink-muted);
	}
</style>
