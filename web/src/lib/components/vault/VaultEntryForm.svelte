<script lang="ts">
	import { IGNORE_MANAGERS } from '#lib/autofill.ts';
	import { goto } from '$app/navigation';
	import { ArrowLeft, Clock, EyeOff, Info, X } from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PemField from '#lib/components/PemField.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import VaultKindIcon from './VaultKindIcon.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		VAULT_KINDS,
		VENDOR_VAULT_KINDS,
		aiLabel,
		hasUsername,
		isSshKind,
		kindLabel,
		targetSuggestion,
		type VaultAIAccess,
		type VaultEntry,
		type VaultEntryInput,
		type VaultKind
	} from '#lib/vault.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import '#lib/vault.css';

	let { entry }: { entry?: VaultEntry } = $props();
	const id = $props.id();

	// The form starts from the entry it was opened with (the page re-creates it per entry).
	const e0 = (() => entry)();
	const editing = !!e0;
	let name = $state(e0?.name ?? '');
	let kind = $state<VaultKind>(e0?.kind ?? 'token');
	let authMode = $state<'https' | 'ssh'>(e0?.authMode ?? 'https');
	let username = $state(e0?.username ?? '');
	let host = $state(e0?.host ?? '');
	let description = $state(e0?.description ?? '');
	let value = $state('');
	let reveal = $state(false);
	let generateKey = $state(false);
	let knownHosts = $state(e0?.knownHosts ?? '');
	let expires = $state(e0?.expiresAt ? e0.expiresAt.slice(0, 10) : '');
	let remind = $state(String(e0?.remindDays ?? 14));
	let targets = $state<string[]>(e0 ? [...e0.targets] : []);
	let targetDraft = $state('');
	let aiAccess = $state<VaultAIAccess>(e0?.aiAccess ?? 'off');
	let needsApproval = $state(e0?.writeNeedsApproval ?? true);
	let forBuiltin = $state(e0?.aiForBuiltin ?? true);
	let forMcp = $state(e0?.aiForMcp ?? true);
	let usePulls = $state(e0?.usePulls ?? true);
	let useScans = $state(e0?.useScans ?? true);
	let hostLabel = $state((e0?.hostLabel ?? []).join(', '));
	let caCert = $state('');
	let clearCa = $state(false);

	// Remote support (0.8.0): the support person creates entries of a few kinds
	// and changes only value, username and description; never AI write access.
	const vendor = !!session.vendorView;
	const locked = vendor && editing;
	const kinds = vendor ? VAULT_KINDS.filter((k) => VENDOR_VAULT_KINDS.includes(k)) : VAULT_KINDS;
	const aiLevels = $derived(
		(
			[
				['off', m.v050_form_ai_off(), m.v050_form_ai_off_text()],
				['read', m.v050_form_ai_read(), m.v050_form_ai_read_text()],
				['write', m.v050_form_ai_write(), m.v050_form_ai_write_text()]
			] as const
		).filter(([level]) => !vendor || level !== 'write')
	);
	if (vendor && !editing) kind = 'secret';

	const ssh = $derived(isSshKind(kind, authMode));
	const withUser = $derived(hasUsername({ kind, authMode }));
	const suggestion = $derived(targetSuggestion(kind, host, name));
	let busy = $state(false);
	let failure = $state('');

	const valueLabel = $derived(
		ssh
			? m.v050_value_label_ssh()
			: kind === 'userpass' || kind === 'registry'
				? m.v050_value_label_password()
				: kind === 'secret'
					? m.v050_value_label_secret()
					: m.v050_value_label_token()
	);

	function addTarget() {
		const t = targetDraft.trim().replace(/,$/, '');
		if (t && !targets.includes(t.toLowerCase())) targets = [...targets, t.toLowerCase()];
		targetDraft = '';
	}

	function targetKey(ev: KeyboardEvent) {
		if (ev.key === 'Enter' || ev.key === ',') {
			ev.preventDefault();
			addTarget();
		} else if (ev.key === 'Backspace' && !targetDraft && targets.length) {
			targets = targets.slice(0, -1);
		}
	}

	async function save(ev: SubmitEvent) {
		ev.preventDefault();
		addTarget();
		busy = true;
		failure = '';
		const body: VaultEntryInput = {
			name: name.trim(),
			description: description.trim(),
			targets,
			aiAccess,
			writeNeedsApproval: needsApproval,
			aiForBuiltin: forBuiltin,
			aiForMcp: forMcp,
			remindDays: Number(remind)
		};
		if (!editing) body.kind = kind;
		if (kind === 'git') body.authMode = authMode;
		if (withUser) body.username = username.trim();
		if (kind === 'registry') {
			body.host = host.trim();
			body.usePulls = usePulls;
			body.useScans = useScans;
			body.hostLabel = hostLabel
				.split(/[\s,]+/)
				.map((t) => t.trim())
				.filter(Boolean);
			if (caCert.trim()) body.caCert = caCert.trim();
			else if (clearCa) body.clearCa = true;
		}
		if (ssh) body.knownHosts = knownHosts.trim();
		if (ssh && generateKey) body.generateKey = true;
		else if (value) body.value = value;
		if (expires) body.expiresAt = new Date(expires + 'T23:59:59').toISOString();
		else if (editing) body.clearExpiry = true;
		const sent: VaultEntryInput = locked
			? { description: body.description, username: body.username, value: body.value }
			: body;
		try {
			const saved = editing
				? await call(
						api.PATCH('/vault/{entryId}', { params: { path: { entryId: e0!.id } }, body: sent })
					)
				: await call(api.POST('/vault', { body: sent }));
			value = '';
			toasts.success(
				editing ? m.v050_saved({ name: saved.name }) : m.v050_created({ name: saved.name })
			);
			await goto(`/settings/tenant/tresor/${saved.id}`);
		} catch (err) {
			failure = errorMessage(err);
			busy = false;
		}
	}

	const preview = $derived(
		[
			`name: ${name || '…'}`,
			`art: ${kindLabel(kind)}`,
			`ziele: ${targets.length ? targets.join(', ') : m.v050_preview_no_targets()}`,
			`ki: ${aiLabel(aiAccess).toLowerCase()}`,
			...(aiAccess === 'write'
				? [`freigabe: ${needsApproval ? m.v050_preview_approval() : m.v050_preview_no_approval()}`]
				: [])
		].join('\n')
	);
</script>

<form class="flex flex-col gap-5" onsubmit={save} novalidate>
	<div class="flex flex-col gap-1.5">
		<a
			href={editing ? `/settings/tenant/tresor/${e0!.id}` : '/settings/tenant/tresor'}
			class="flex items-center gap-1.5 text-[13px] font-semibold text-brand-blue"
		>
			<ArrowLeft class="size-[15px]" aria-hidden="true" />{editing
				? m.v050_back_entry()
				: m.v050_back()}
		</a>
		<h1 class="font-display text-[28px] leading-tight font-bold">
			{editing ? m.v050_edit_title() : m.v050_new_title()}
		</h1>
		<p class="text-sm text-ink-muted">{m.v050_new_subtitle()}</p>
	</div>

	<div class="grid grid-cols-1 items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_340px]">
		<div class="flex flex-col gap-4">
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			{#if vendor}<Notice kind="info">{m.v080_vault_vendor_hint()}</Notice>{/if}
			<section class="card flex flex-col gap-4 p-5">
				<h2 class="font-display text-base font-bold">{m.v050_form_what()}</h2>
				<div class="flex flex-col gap-1.5">
					<label for="{id}-name" class="vt-lbl">{m.v050_form_name()}</label>
					<input
						id="{id}-name"
						class="input"
						bind:value={name}
						maxlength="100"
						disabled={locked}
						required
						autocomplete="off"
						{...IGNORE_MANAGERS}
					/>
					<span class="vt-hint">{m.v050_form_name_hint()}</span>
				</div>
				<div class="flex flex-col gap-1.5">
					<span class="vt-lbl" id="{id}-kind">{m.v050_form_kind()}</span>
					<div
						class="grid grid-cols-1 gap-2 sm:grid-cols-3"
						role="radiogroup"
						aria-labelledby="{id}-kind"
					>
						{#each kinds as k (k)}
							<button
								type="button"
								role="radio"
								aria-checked={kind === k}
								class="vt-opt items-center"
								disabled={editing && kind !== k}
								onclick={() => (kind = k)}
							>
								<VaultKindIcon kind={k} size={28} /><b class="text-[13px]">{kindLabel(k)}</b>
							</button>
						{/each}
					</div>
					{#if editing}<span class="vt-hint">{m.v050_form_kind_fixed()}</span>{/if}
				</div>
				{#if kind === 'git' || withUser || kind === 'registry'}
					<div class="grid grid-cols-1 gap-4 md:grid-cols-2">
						{#if kind === 'git'}
							<div class="flex flex-col gap-1.5">
								<span class="vt-lbl" id="{id}-mode">{m.v050_form_auth()}</span>
								<div class="flex gap-1.5" role="radiogroup" aria-labelledby="{id}-mode">
									{#each [['https', m.v050_form_auth_https()], ['ssh', m.v050_form_auth_ssh()]] as [mode, label] (mode)}
										<button
											type="button"
											role="radio"
											aria-checked={authMode === mode}
											class="vt-opt flex-1 items-center !px-3 !py-2"
											onclick={() => (authMode = mode as 'https' | 'ssh')}
										>
											<span class="vt-radio {authMode === mode ? 'on' : ''} !mt-0"></span>
											<span class="text-[13px] {authMode === mode ? 'font-bold' : ''}">
												{label}
											</span>
										</button>
									{/each}
								</div>
							</div>
						{/if}
						{#if kind === 'registry'}
							<div class="flex flex-col gap-1.5">
								<label for="{id}-host" class="vt-lbl">{m.v050_form_registry()}</label>
								<input
									id="{id}-host"
									class="input font-mono"
									bind:value={host}
									placeholder="ghcr.io"
									autocomplete="off"
									{...IGNORE_MANAGERS}
								/>
								<span class="vt-hint">
									{meCloud() ? m.cloud_v050_form_registry_hint() : m.v050_form_registry_hint()}
								</span>
							</div>
						{/if}
						{#if withUser}
							<div class="flex flex-col gap-1.5">
								<label for="{id}-user" class="vt-lbl">
									{kind === 'git' ? m.v050_form_user_optional() : m.v050_form_user()}
								</label>
								<input
									id="{id}-user"
									class="input"
									bind:value={username}
									placeholder={kind === 'git' ? 'git' : ''}
									autocomplete="off"
									{...IGNORE_MANAGERS}
								/>
								{#if kind === 'git'}<span class="vt-hint">{m.v050_form_user_hint()}</span>{/if}
							</div>
						{/if}
					</div>
				{/if}
				<div class="flex flex-col gap-1.5">
					<label for="{id}-desc" class="vt-lbl">{m.v050_form_purpose()}</label>
					<textarea
						id="{id}-desc"
						class="input h-[62px] resize-y py-2 leading-normal"
						bind:value={description}
						maxlength="1000"></textarea>
					<span class="vt-hint">{m.v050_form_purpose_hint()}</span>
				</div>
			</section>

			<section class="card flex flex-col gap-4 p-5">
				<h2 class="font-display text-base font-bold">{m.v050_form_value()}</h2>
				<div class="flex flex-col gap-1.5">
					<label for="{id}-value" class="vt-lbl">{valueLabel}</label>
					{#if ssh}
						<textarea
							id="{id}-value"
							class="input h-28 resize-y py-2 font-mono text-[12.5px]"
							bind:value
							disabled={generateKey}
							spellcheck="false"
							autocomplete="off"
							placeholder={editing
								? m.v050_form_value_keep()
								: '-----BEGIN OPENSSH PRIVATE KEY-----'}></textarea>
						<label class="flex items-center gap-2 text-sm">
							<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={generateKey} />
							{meCloud() ? m.cloud_v050_form_generate() : m.v050_form_generate()}
						</label>
					{:else}
						<div class="relative">
							<input
								id="{id}-value"
								class="input pr-28 font-mono"
								type={reveal ? 'text' : 'password'}
								bind:value
								autocomplete="new-password"
								name="vault-value"
								{...IGNORE_MANAGERS}
								spellcheck="false"
								placeholder={editing ? m.v050_form_value_keep() : ''}
							/>
							<button
								type="button"
								class="absolute top-1/2 right-3 flex -translate-y-1/2 items-center gap-1.5 text-xs text-[#6b7488]"
								onclick={() => (reveal = !reveal)}
								aria-pressed={reveal}
							>
								<EyeOff class="size-[15px]" aria-hidden="true" />{reveal
									? m.v050_form_shown()
									: m.v050_form_hidden()}
							</button>
						</div>
					{/if}
					<span class="vt-hint">
						{editing ? m.v050_form_value_hint_edit() : m.v050_form_value_hint()}
					</span>
				</div>
				{#if ssh}
					<div class="flex flex-col gap-1.5">
						<label for="{id}-kh" class="vt-lbl">{m.v050_form_known_hosts()}</label>
						<textarea
							id="{id}-kh"
							class="input h-16 resize-y py-2 font-mono text-[12px]"
							bind:value={knownHosts}
							spellcheck="false"></textarea>
						<span class="vt-hint">{m.v050_form_known_hosts_hint()}</span>
					</div>
				{/if}
				<div class="grid grid-cols-1 gap-4 md:grid-cols-2" class:hidden={locked}>
					<div class="flex flex-col gap-1.5">
						<label for="{id}-exp" class="vt-lbl">{m.v050_form_expires()}</label>
						<div class="relative">
							<input id="{id}-exp" class="input" type="date" bind:value={expires} />
							<Clock
								class="pointer-events-none absolute top-1/2 right-3 hidden size-[15px] -translate-y-1/2 text-[#6b7488]"
								aria-hidden="true"
							/>
						</div>
						<span class="vt-hint">{m.v050_form_expires_hint()}</span>
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="{id}-remind" class="vt-lbl">{m.v050_form_remind()}</label>
						<select id="{id}-remind" class="input" bind:value={remind}>
							<option value="0">{m.v050_form_remind_none()}</option>
							{#each [3, 7, 14, 30] as d (d)}
								<option value={String(d)}>{m.v050_form_remind_days({ days: d })}</option>
							{/each}
						</select>
						<span class="vt-hint">{m.v050_form_remind_hint()}</span>
					</div>
				</div>
			</section>

			<section class="card flex flex-col gap-3.5 p-5" class:hidden={locked}>
				<div class="flex items-center justify-between gap-3">
					<h2 class="font-display text-base font-bold">{m.v050_form_targets()}</h2>
					{#if suggestion && suggestion.targets.some((t) => !targets.includes(t))}
						<button
							type="button"
							class="text-[13px] font-semibold text-brand-blue"
							onclick={() => (targets = [...new Set([...targets, ...suggestion.targets])])}
						>
							{suggestion.label}
						</button>
					{/if}
				</div>
				<p class="vt-hint -mt-1.5">
					{kind === 'secret' || kind === 'userpass'
						? m.v050_form_targets_hint_stack()
						: m.v050_form_targets_hint()}
				</p>
				<div
					class="flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-line-strong px-2 py-[5px] focus-within:outline-2 focus-within:outline-brand-blue"
				>
					{#each targets as t (t)}
						<span
							class="flex items-center gap-1.5 rounded-md bg-select px-[9px] py-1 text-[13px] text-brand-blue"
						>
							<span class="font-mono">{t}</span>
							<button
								type="button"
								aria-label={m.v050_form_target_remove({ target: t })}
								onclick={() => (targets = targets.filter((x) => x !== t))}
							>
								<X class="size-3" aria-hidden="true" />
							</button>
						</span>
					{/each}
					<label class="min-w-[220px] flex-1">
						<span class="sr-only">{m.v050_form_target_add()}</span>
						<input
							class="w-full border-0 bg-transparent px-1 text-[13px] outline-none"
							bind:value={targetDraft}
							onkeydown={targetKey}
							onblur={addTarget}
							placeholder={m.v050_form_target_placeholder()}
							autocomplete="off"
							{...IGNORE_MANAGERS}
						/>
					</label>
				</div>
			</section>

			{#if kind === 'registry' && !locked}
				<section class="card flex flex-col gap-3 p-5">
					<h2 class="font-display text-base font-bold">{m.v050_form_registry_use()}</h2>
					<label class="flex items-center gap-2 text-sm">
						<input
							type="checkbox"
							class="size-4 accent-brand-blue"
							bind:checked={usePulls}
						/>{m.v050_form_registry_pulls()}
					</label>
					<label class="flex items-center gap-2 text-sm">
						<input
							type="checkbox"
							class="size-4 accent-brand-blue"
							bind:checked={useScans}
						/>{m.v050_form_registry_scans()}
					</label>
					{#if !shellData.cloudOnly}
						<div class="flex flex-col gap-1.5">
							<label for="{id}-scope" class="vt-lbl">{m.v050_form_registry_scope()}</label>
							<input
								id="{id}-scope"
								class="input font-mono"
								bind:value={hostLabel}
								placeholder="env=prod"
								autocomplete="off"
								{...IGNORE_MANAGERS}
							/>
							<span class="vt-hint">{m.v050_form_registry_scope_hint()}</span>
						</div>
					{/if}
					<PemField
						bind:value={caCert}
						label={m.v050_form_registry_ca()}
						hint={e0?.hasCa
							? m.v050_form_registry_ca_keep({ name: e0.caName ?? 'ca.pem' })
							: m.v050_form_registry_ca_hint()}
					/>
					{#if e0?.hasCa}
						<label class="flex items-center gap-2 text-sm">
							<input
								type="checkbox"
								class="size-4 accent-brand-blue"
								bind:checked={clearCa}
							/>{m.v050_form_registry_ca_clear()}
						</label>
					{/if}
				</section>
			{/if}

			<section class="card flex flex-col gap-3.5 p-5" class:hidden={locked}>
				<h2 class="font-display text-base font-bold">{m.v050_form_ai()}</h2>
				<p class="vt-hint -mt-1.5">{m.v050_form_ai_hint()}</p>
				<div
					class="grid grid-cols-1 gap-2 md:grid-cols-3"
					role="radiogroup"
					aria-label={m.v050_form_ai()}
				>
					{#each aiLevels as [level, title, text] (level)}
						<button
							type="button"
							role="radio"
							aria-checked={aiAccess === level}
							class="vt-opt"
							onclick={() => (aiAccess = level as VaultAIAccess)}
						>
							<span class="vt-radio {aiAccess === level ? 'on' : ''}"></span>
							<span class="flex flex-col gap-1">
								<b class="text-[13px]">{title}</b>
								<span class="vt-hint">{text}</span>
							</span>
						</button>
					{/each}
				</div>
				{#if aiAccess === 'write'}
					<p class="vt-hint">{m.v050_form_ai_write_stacks()}</p>
				{/if}
				<div class="vt-opt items-center gap-3.5 !cursor-default">
					<Toggle
						checked={needsApproval}
						label={m.v050_form_approval()}
						disabled={aiAccess !== 'write'}
						onchange={(on) => (needsApproval = on)}
					/>
					<span class="flex grow flex-col gap-1">
						<b class="text-[13px]">{m.v050_form_approval()}</b>
						<span class="vt-hint">{m.v050_form_approval_text()}</span>
					</span>
					<span class="text-xs font-semibold {needsApproval ? 'text-[#0f766e]' : 'text-ink-muted'}">
						{needsApproval ? m.v050_on() : m.v050_off()}
					</span>
				</div>
				<dl class="vt-kv !text-[13px]">
					<dt>{m.v050_form_approvers()}</dt>
					<dd>
						{m.v050_form_approvers_text()} ·
						<a href="/approvals?view=rules" class="font-semibold text-brand-blue">
							{m.v050_form_four_eyes()}
						</a>
					</dd>
					<dt>{m.v050_form_allowed_for()}</dt>
					<dd class="flex flex-wrap gap-4">
						<label class="flex items-center gap-1.5">
							<input
								type="checkbox"
								class="size-4 accent-brand-blue"
								bind:checked={forBuiltin}
							/>{m.v050_form_builtin()}
						</label>
						<label class="flex items-center gap-1.5">
							<input
								type="checkbox"
								class="size-4 accent-brand-blue"
								bind:checked={forMcp}
							/>{m.v050_form_mcp()}
						</label>
					</dd>
				</dl>
			</section>

			<div class="flex justify-end gap-2">
				<a
					class="btn btn-neutral h-[38px] font-semibold"
					href={editing ? `/settings/tenant/tresor/${e0!.id}` : '/settings/tenant/tresor'}
				>
					{m.common_cancel()}
				</a>
				<button type="submit" class="btn btn-primary h-[38px]" disabled={busy || !name.trim()}>
					{m.v050_form_save()}
				</button>
			</div>
		</div>

		<aside class="flex flex-col gap-4">
			<section class="vt-dark flex flex-col gap-2.5 px-[18px] py-4">
				<b class="flex items-center gap-2 text-sm text-white">
					<EyeOff
						class="size-[17px] text-brand-cyan"
						aria-hidden="true"
					/>{m.v050_aside_never_title()}
				</b>
				<p>{meCloud() ? m.cloud_v050_aside_never_text1() : m.v050_aside_never_text1()}</p>
				<p>{m.v050_aside_never_text2()}</p>
			</section>
			<section class="card flex flex-col gap-2.5 px-[18px] py-4">
				<b class="text-[13px]">{m.v050_aside_sees()}</b>
				<pre
					class="vt-mono rounded-lg border border-line bg-[#f8fafc] px-3 py-2.5 text-xs leading-[1.75] whitespace-pre-wrap text-[#1f2937]">{preview}
<span class="text-[#b42318]">{m.v050_aside_sees_value()}</span></pre>
			</section>
			<section class="card flex flex-col gap-2.5 px-[18px] py-4">
				<b class="flex items-center gap-2 text-[13px]">
					<Info class="size-[15px] text-brand-blue" aria-hidden="true" />{kind === 'git'
						? m.v050_tip_git_title()
						: m.v050_tip_title()}
				</b>
				<p class="vt-hint">
					{kind === 'git'
						? m.v050_tip_git()
						: kind === 'registry'
							? m.v050_tip_registry()
							: ssh
								? meCloud()
									? m.cloud_v050_tip_ssh()
									: m.v050_tip_ssh()
								: m.v050_tip_generic()}
				</p>
				<a href="/handbook/tresor/ueberblick" class="text-[13px] font-semibold text-brand-blue">
					{m.v050_tip_handbook()}
				</a>
			</section>
		</aside>
	</div>
</form>
