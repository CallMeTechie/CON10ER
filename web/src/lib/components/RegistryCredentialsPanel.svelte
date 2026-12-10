<script lang="ts">
	import HelpButton from './HelpButton.svelte';
	import PageHelpButton from './PageHelpButton.svelte';
	import { CircleAlert, CircleCheck, X } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type RegistryCredential,
		type RegistryCredentialInput,
		type RegistryTestResult
	} from '#lib/api/client.ts';
	import { validLabel } from '#lib/hostlabels.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	let list = $state<RegistryCredential[] | undefined>();
	let failure = $state('');

	async function load() {
		try {
			list = await call(api.GET('/registry-credentials'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	// ---- form ----
	let editing = $state<RegistryCredential | undefined>();
	let creating = $state(false);
	let host = $state('');
	let username = $state('');
	let password = $state('');
	let description = $state('');
	let usePulls = $state(true);
	let useScans = $state(true);
	let labels = $state<string[]>([]);
	let labelDraft = $state('');
	let caCert = $state('');
	let caName = $state('');
	let clearCa = $state(false);
	let busy = $state(false);
	let formFailure = $state('');
	let lastTest = $state<RegistryTestResult | undefined>();
	let deleteOpen = $state(false);
	let caInput = $state<HTMLInputElement | undefined>();
	const uid = $props.id();

	function edit(c: RegistryCredential) {
		creating = false;
		editing = c;
		host = c.host;
		username = c.username;
		password = '';
		description = c.description ?? '';
		usePulls = c.usePulls;
		useScans = c.useScans;
		labels = [...c.label];
		labelDraft = '';
		caCert = '';
		caName = '';
		clearCa = false;
		formFailure = '';
		lastTest = c.lastTestAt
			? { ok: c.lastTestOk, message: c.lastTestMessage ?? '', testedAt: c.lastTestAt }
			: undefined;
	}

	function startCreate() {
		editing = undefined;
		creating = true;
		host = '';
		username = '';
		password = '';
		description = '';
		usePulls = true;
		useScans = true;
		labels = [];
		labelDraft = '';
		caCert = '';
		caName = '';
		clearCa = false;
		formFailure = '';
		lastTest = undefined;
	}

	function close() {
		editing = undefined;
		creating = false;
	}

	function addLabel() {
		const v = labelDraft.trim().replace(/,+$/, '');
		if (!v) return;
		if (!validLabel(v)) {
			formFailure = m.host2_label_invalid({ label: v });
			return;
		}
		if (!labels.includes(v)) labels = [...labels, v];
		labelDraft = '';
	}

	async function pickCa(e: Event) {
		const f = (e.currentTarget as HTMLInputElement).files?.[0];
		if (!f) return;
		caCert = await f.text();
		caName = f.name;
		clearCa = false;
	}

	function body(): RegistryCredentialInput {
		if (labelDraft.trim()) addLabel();
		return {
			host: host.trim(),
			username: username.trim(),
			password: password || undefined,
			description: description.trim() || undefined,
			usePulls,
			useScans,
			label: labels,
			caCert: caCert || undefined,
			caName: caName || undefined,
			clearCa: clearCa || undefined
		};
	}

	async function test(id?: string) {
		const b = body();
		lastTest = await call(
			api.POST('/registry-credentials/test', {
				body: {
					credentialId: id,
					host: b.host,
					username: b.username,
					password: b.password,
					caCert: b.caCert
				}
			})
		);
	}

	async function onlyTest() {
		busy = true;
		formFailure = '';
		try {
			await test(editing?.id);
			if (editing) await load();
		} catch (err) {
			formFailure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function saveAndTest() {
		busy = true;
		formFailure = '';
		try {
			const b = body();
			const saved = editing
				? await call(
						api.PUT('/registry-credentials/{credentialId}', {
							params: { path: { credentialId: editing.id } },
							body: b
						})
					)
				: await call(api.POST('/registry-credentials', { body: b }));
			toasts.success(m.scan2_registry_saved({ host: saved.host }));
			password = '';
			caCert = '';
			await test(saved.id);
			await load();
			const fresh = list?.find((c) => c.id === saved.id);
			if (fresh) {
				const t = lastTest;
				edit(fresh);
				lastTest = t;
			}
		} catch (err) {
			formFailure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function remove() {
		if (!editing) return;
		busy = true;
		try {
			await call(
				api.DELETE('/registry-credentials/{credentialId}', {
					params: { path: { credentialId: editing.id } }
				})
			);
			toasts.success(m.scan2_registry_deleted({ host: editing.host }));
			deleteOpen = false;
			close();
			await load();
		} catch (err) {
			formFailure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	function statusChip(c: RegistryCredential): { tone: 'ok' | 'error' | 'neutral'; label: string } {
		if (!c.lastTestAt) return { tone: 'neutral', label: m.scan2_registry_untested() };
		if (c.lastTestOk) return { tone: 'ok', label: 'OK' };
		return {
			tone: 'error',
			label: (c.lastTestMessage ?? '').startsWith('401')
				? m.scan2_registry_denied()
				: m.scan2_registry_error()
		};
	}
</script>

<div class="flex flex-col gap-5">
	{#if failure}<Notice kind="error" title={m.scan2_registry_load_failed()}>{failure}</Notice>{/if}
	<section
		aria-labelledby="{uid}-title"
		class="overflow-hidden rounded-xl border border-line bg-card"
	>
		<div class="flex items-start justify-between gap-4 border-b border-line px-[18px] py-4">
			<div>
				<h2 id="{uid}-title" class="font-display text-base font-bold">
					{m.scan2_registry_title()}
				</h2>
				<p class="mt-1 text-[13px] text-ink-muted">{m.scan2_registry_text()}</p>
			</div>
			<span class="flex shrink-0 items-center gap-2">
				<PageHelpButton id="registries" compact />
				<button
					type="button"
					class="btn btn-primary h-9 shrink-0 text-[13px]"
					onclick={startCreate}
				>
					+ {m.scan2_registry_add()}
				</button>
			</span>
		</div>
		{#if !list}
			{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
		{:else}
			<div class="overflow-x-auto">
				<table class="t w-full min-w-[900px]">
					<thead>
						<tr>
							<th scope="col" class="w-[24%]">{m.scan2_registry_col_registry()}</th>
							<th scope="col" class="w-[20%]">{m.scan2_registry_col_user()}</th>
							<th scope="col" class="w-[14%]">{m.scan2_registry_col_use()}</th>
							<th scope="col" class="w-[14%]">{m.scan2_registry_col_scope()}</th>
							<th scope="col" class="w-[21%]">{m.scan2_registry_col_status()}</th>
							<th scope="col" class="w-[7%]">
								<span class="sr-only">{m.scan2_col_actions()}</span>
							</th>
						</tr>
					</thead>
					<tbody>
						{#each list as c (c.id)}
							{@const sel = editing?.id === c.id}
							{@const st = statusChip(c)}
							<tr class={sel ? 'bg-select' : ''}>
								<th scope="row" class={sel ? 'shadow-[inset_3px_0_0_var(--color-brand-blue)]' : ''}>
									<div class="flex flex-col gap-0.5">
										<span class="font-mono text-[13px] font-medium">{c.host}</span>
										{#if c.description}<span class="text-xs text-ink-muted">
												{c.description}
											</span>{/if}
									</div>
								</th>
								<td><span class="font-mono text-xs">{c.username}</span></td>
								<td>
									<div class="flex flex-wrap gap-1">
										{#if c.usePulls}
											<span class="rounded-md bg-[#f1f3f7] px-2 py-0.5 text-xs text-[#344054]">
												{m.scan2_registry_pulls()}
											</span>
										{/if}
										{#if c.useScans}
											<span class="rounded-md bg-[#f1f3f7] px-2 py-0.5 text-xs text-[#344054]">
												{m.scan2_registry_scans()}
											</span>
										{/if}
									</div>
								</td>
								<td>
									{#if c.label.length}
										<div class="flex flex-wrap gap-1">
											{#each c.label as l (l)}
												<span
													class="rounded-md bg-select px-2 py-0.5 font-mono text-xs text-brand-blue"
												>
													{l}
												</span>
											{/each}
										</div>
									{:else}
										<span class="text-xs text-ink-muted">{m.scan2_registry_all_envs()}</span>
									{/if}
								</td>
								<td>
									<div class="flex flex-col items-start gap-1">
										<span
											class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[0.04em] whitespace-nowrap {st.tone ===
											'ok'
												? 'bg-chip-ok text-success-ink'
												: st.tone === 'error'
													? 'bg-chip-error text-danger-ink'
													: 'bg-chip-neutral text-ink-muted'}"
										>
											<span
												class="size-1.5 rounded-full {st.tone === 'ok'
													? 'bg-dot-ok'
													: st.tone === 'error'
														? 'bg-status-danger'
														: 'bg-dot-neutral'}"
											></span>
											{st.label}
										</span>
										{#if c.lastTestAt}
											<span class="text-xs text-ink-muted" title={c.lastTestMessage}>
												{c.lastTestOk
													? m.scan2_registry_tested({ when: formatRelative(c.lastTestAt) })
													: m.scan2_registry_failed_since({ when: formatRelative(c.lastTestAt) })}
											</span>
										{/if}
									</div>
								</td>
								<td class="text-right">
									<button
										type="button"
										class="font-semibold text-brand-blue hover:underline"
										onclick={() => edit(c)}
									>
										{m.scan2_change()}
									</button>
								</td>
							</tr>
						{:else}
							<tr>
								<td colspan="6" class="py-8 text-center text-ink-muted">
									{m.scan2_registry_empty()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>

	<div class="grid items-start gap-4 lg:grid-cols-[minmax(0,1.6fr)_minmax(300px,1fr)]">
		{#if editing || creating}
			<section
				aria-labelledby="{uid}-form-title"
				class="flex flex-col gap-3.5 rounded-xl border border-line-strong bg-card p-5"
			>
				<div class="flex items-center justify-between gap-3">
					<h2 id="{uid}-form-title" class="font-display text-base font-bold">
						{editing
							? m.scan2_registry_edit_title({ host: editing.host })
							: m.scan2_registry_new_title()}
					</h2>
					{#if editing}
						<button
							type="button"
							class="h-8 rounded-lg border border-[#f5b5b5] bg-card px-3 text-[13px] font-semibold text-danger-ink hover:bg-chip-error"
							onclick={() => (deleteOpen = true)}
						>
							{m.scan2_registry_remove()}
						</button>
					{:else}
						<button type="button" class="btn btn-ghost btn-sm" onclick={close}>
							{m.common_cancel()}
						</button>
					{/if}
				</div>
				{#if formFailure}<Notice kind="error">{formFailure}</Notice>{/if}
				<div class="grid grid-cols-1 gap-x-4 gap-y-3.5 md:grid-cols-2">
					<label class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted">{m.scan2_registry_host()}</span>
						<input
							class="input font-mono text-[13px]"
							bind:value={host}
							autocomplete="off"
							required
						/>
						<span class="text-xs text-ink-muted">{m.scan2_registry_host_hint()}</span>
					</label>
					<label class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted">{m.scan2_registry_col_user()}</span>
						<input
							class="input font-mono text-[13px]"
							bind:value={username}
							autocomplete="off"
							required
						/>
					</label>
					<label class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted">{m.scan2_registry_password()}</span>
						<input
							class="input"
							type="password"
							bind:value={password}
							autocomplete="new-password"
							placeholder={m.scan2_registry_password_placeholder()}
						/>
						<span class="text-xs text-ink-muted">
							{editing ? m.scan2_registry_password_keep() : m.scan2_registry_password_required()}
						</span>
					</label>
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-2 text-xs font-semibold text-ink-muted">
							{m.scan2_registry_col_use()}
						</legend>
						<label class="flex items-center gap-2 text-[13px]">
							<input type="checkbox" class="accent-brand-blue" bind:checked={usePulls} />
							{m.scan2_registry_use_pulls()}
						</label>
						<label class="flex items-center gap-2 text-[13px]">
							<input type="checkbox" class="accent-brand-blue" bind:checked={useScans} />
							{m.scan2_registry_use_scans()}
						</label>
					</fieldset>
				</div>
				<div class="flex flex-col gap-1.5">
					<label
						for="{uid}-labels"
						class="flex items-center gap-1.5 text-xs font-semibold text-ink-muted"
					>
						{m.scan2_registry_scope_label()}
						<HelpButton id="registries.scope" label={m.scan2_registry_scope_label()} />
					</label>
					<div
						class="flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-line-strong px-2 py-[5px] focus-within:border-brand-blue"
					>
						{#each labels as l (l)}
							<span
								class="inline-flex items-center gap-1 rounded-md bg-select px-2 py-0.5 font-mono text-xs text-brand-blue"
							>
								{l}
								<button
									type="button"
									class="grid"
									aria-label={m.host2_label_remove({ label: l })}
									onclick={() => (labels = labels.filter((x) => x !== l))}
								>
									<X class="size-2.5" strokeWidth={3} aria-hidden="true" />
								</button>
							</span>
						{/each}
						<input
							id="{uid}-labels"
							class="min-w-24 flex-1 border-0 bg-transparent font-mono text-[13px] outline-none placeholder:font-sans placeholder:text-ink-faint"
							bind:value={labelDraft}
							placeholder={labels.length ? '' : m.scan2_registry_scope_placeholder()}
							onkeydown={(e) => {
								if (e.key === 'Enter' || e.key === ',') {
									e.preventDefault();
									addLabel();
								}
							}}
						/>
					</div>
				</div>
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.scan2_registry_description()}</span>
					<input
						class="input text-[13px]"
						bind:value={description}
						maxlength={200}
						placeholder={m.scan2_registry_description_placeholder()}
					/>
				</label>
				<div class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.scan2_registry_ca()}</span>
					<div
						class="flex items-center justify-between gap-3 rounded-lg border border-dashed border-line-strong px-3 py-2 text-[13px]"
					>
						<span>
							{#if caCert}
								<span class="font-mono">{caName}</span>
								<span class="text-ink-muted">· {m.scan2_registry_ca_new()}</span>
							{:else if editing?.hasCa && !clearCa}
								<span class="font-mono">{editing.caName}</span>
								{#if editing.caExpiresAt}
									<span class="text-ink-muted">
										· {m.scan2_registry_ca_valid({
											year: new Date(editing.caExpiresAt).getFullYear()
										})}
									</span>
								{/if}
							{:else}
								<span class="text-ink-muted">{m.scan2_registry_ca_none()}</span>
							{/if}
						</span>
						<span class="flex gap-3">
							{#if editing?.hasCa && !clearCa && !caCert}
								<button
									type="button"
									class="font-semibold text-ink-muted hover:underline"
									onclick={() => (clearCa = true)}
								>
									{m.scan2_registry_ca_clear()}
								</button>
							{/if}
							<button
								type="button"
								class="font-semibold text-brand-blue hover:underline"
								onclick={() => caInput?.click()}
							>
								{(editing?.hasCa && !clearCa) || caCert
									? m.scan2_registry_ca_replace()
									: m.scan2_registry_ca_upload()}
							</button>
							<input
								bind:this={caInput}
								type="file"
								accept=".pem,.crt,.cer"
								class="hidden"
								aria-label={m.scan2_registry_ca()}
								onchange={pickCa}
							/>
						</span>
					</div>
				</div>
				{#if lastTest}
					<div
						class="flex items-center gap-2.5 rounded-lg px-3 py-2.5 text-[13px] {lastTest.ok
							? 'bg-chip-ok text-success-ink'
							: 'bg-chip-error text-danger-ink'}"
						role="status"
					>
						{#if lastTest.ok}
							<CircleCheck class="size-4 shrink-0" aria-hidden="true" />
						{:else}
							<CircleAlert class="size-4 shrink-0" aria-hidden="true" />
						{/if}
						{m.scan2_registry_last_test({ message: lastTest.message })}
					</div>
				{/if}
				<div class="flex justify-end gap-2">
					<button
						type="button"
						class="h-9 rounded-lg border border-line bg-card px-3.5 text-[13px] font-medium hover:border-line-strong disabled:opacity-50"
						disabled={busy || !host.trim()}
						onclick={onlyTest}
					>
						{m.scan2_registry_test_only()}
					</button>
					<button
						type="button"
						class="btn btn-primary h-9 text-[13px]"
						disabled={busy || !host.trim() || !username.trim() || (!editing && !password)}
						onclick={saveAndTest}
					>
						{m.scan2_registry_save_test()}
					</button>
				</div>
			</section>
		{:else}
			<div></div>
		{/if}
		<section class="flex flex-col gap-3 rounded-xl border border-line bg-card p-5">
			<h2 class="font-display text-base font-bold">{m.scan2_registry_how_title()}</h2>
			<div class="flex flex-col gap-2.5 text-[13px] leading-[1.55] text-ink-muted">
				<span>
					<b class="text-ink">{m.scan2_registry_how_pull_label()}</b>
					{m.scan2_registry_how_pull()}
				</span>
				<span>
					<b class="text-ink">{m.scan2_registry_how_scan_label()}</b>
					{m.scan2_registry_how_scan()}
				</span>
				<span>
					<b class="text-ink">{m.scan2_registry_how_rule_label()}</b>
					{m.scan2_registry_how_rule_before()}
					<span class="font-mono">ghcr.io/acme</span>
					{m.scan2_registry_how_rule_middle()}
					<span class="font-mono">ghcr.io</span>.
				</span>
				<span>
					<b class="text-ink">{m.scan2_registry_how_ca_label()}</b>
					{m.scan2_registry_how_ca()}
				</span>
			</div>
			<div class="flex justify-between border-t border-line-soft pt-3 text-[13px]">
				<span class="text-ink-muted">{m.scan2_registry_without()}</span>
				<span>{m.scan2_registry_without_value()}</span>
			</div>
			<div class="flex justify-between text-[13px]">
				<span class="text-ink-muted">{m.scan2_registry_rights()}</span>
				<span class="font-mono">registry:manage</span>
			</div>
		</section>
	</div>
</div>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.scan2_registry_delete_title({ host: editing?.host ?? '' })}
	description={m.scan2_registry_delete_text()}
	confirmLabel={m.scan2_registry_remove()}
	danger
	{busy}
	onconfirm={remove}
/>

<style>
	.t {
		border-collapse: separate;
		border-spacing: 0;
	}
	.t thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: var(--color-brand-light);
		border-bottom: 1px solid var(--color-line);
	}
	.t tbody th {
		text-align: left;
		font-weight: 400;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.t td {
		font-size: 13px;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.t tbody tr:last-child td,
	.t tbody tr:last-child th {
		border-bottom: 0;
	}
</style>
