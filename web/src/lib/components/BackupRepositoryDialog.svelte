<script lang="ts">
	import HelpButton from './HelpButton.svelte';
	import PageHelpButton from './PageHelpButton.svelte';
	import { untrack } from 'svelte';
	import { Check } from '@lucide/svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		kindLabel,
		repositoryKinds,
		secretFieldsByKind,
		type BackupHostKeyScan,
		type BackupRepository,
		type BackupRepositoryConfig,
		type BackupRepositoryKind,
		type BackupRepositoryTestResult
	} from '#lib/backups.ts';
	import { formatBytes, formatRelative, m } from '#lib/i18n.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	let {
		open = $bindable(false),
		repository,
		environments,
		onsaved
	}: {
		open?: boolean;
		/** Repository to edit; undefined to create one. */
		repository?: BackupRepository;
		environments: Environment[];
		/** Called after saving; initialized tells whether the new target was initialized. */
		onsaved: (r: BackupRepository, initialized: boolean) => void;
	} = $props();

	type TextField =
		| 'path'
		| 'endpoint'
		| 'bucket'
		| 'prefix'
		| 'region'
		| 'accessKeyId'
		| 'secretAccessKey'
		| 'accountId'
		| 'accountKey'
		| 'restUrl'
		| 'restPassword'
		| 'password'
		| 'host'
		| 'port'
		| 'user'
		| 'quota';
	type Text = Record<TextField, string>;
	const emptyConfig = (): Text => ({
		path: '',
		endpoint: '',
		bucket: '',
		prefix: '',
		region: '',
		accessKeyId: '',
		secretAccessKey: '',
		accountId: '',
		accountKey: '',
		restUrl: '',
		restPassword: '',
		password: '',
		host: '',
		port: '22',
		user: '',
		quota: ''
	});

	type KeyMode = 'keep' | 'generate' | 'paste';

	let name = $state('');
	let kind = $state<BackupRepositoryKind>('sftp');
	let environmentId = $state('');
	let cfg = $state<Text>(emptyConfig());
	let clear = $state<Record<string, boolean>>({});
	let showPassword = $state(false);
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);

	// SFTP: SSH key and host key.
	let keyMode = $state<KeyMode>('generate');
	let generated = $state<{ publicKey: string; sealedKey: string } | undefined>();
	let generating = $state(false);
	let pastedKey = $state('');
	let passphrase = $state('');
	let scan = $state<BackupHostKeyScan | undefined>();
	let scanning = $state(false);
	let scanError = $state('');
	let confirmed = $state(false);
	/** Only the newest host key request counts. */
	let scanSeq = 0;

	let testing = $state(false);
	let testResult = $state<BackupRepositoryTestResult | undefined>();

	const editing = $derived(!!repository);
	const formId = $props.id();

	$effect(() => {
		if (!open) return;
		const r = untrack(() => repository);
		name = r?.name ?? '';
		kind = r?.kind ?? 'sftp';
		const envs = untrack(() => environments);
		environmentId = r?.environmentId ?? (r ? '' : (envs[0]?.id ?? ''));
		const c = emptyConfig();
		for (const [k, v] of Object.entries(r?.config ?? {})) {
			if (typeof v === 'string' && k in c) c[k as TextField] = v;
		}
		if (r?.config.port) c.port = String(r.config.port);
		if (r?.config.quotaBytes) c.quota = String(Math.round(r.config.quotaBytes / 1024 ** 3));
		cfg = c;
		clear = {};
		showPassword = false;
		failure = '';
		touched = false;
		keyMode = r ? 'keep' : 'generate';
		generated = undefined;
		pastedKey = '';
		passphrase = '';
		scan = undefined;
		scanError = '';
		confirmed = false;
		testResult = undefined;
	});

	// A fresh key as soon as SFTP with "generate" is chosen.
	$effect(() => {
		if (open && kind === 'sftp' && keyMode === 'generate' && !generated && !generating)
			void generateKey();
	});

	async function generateKey() {
		generating = true;
		try {
			const base = untrack(() => name).trim() || 'backup';
			const comment = `con10er@${base.replace(/[^A-Za-z0-9._-]+/g, '-')}`;
			generated = await call(api.POST('/backup-repositories/ssh-key', { body: { comment } }));
		} catch (err) {
			failure = errorMessage(err);
			keyMode = editing ? 'keep' : 'paste';
		} finally {
			generating = false;
		}
	}

	const secretFields = $derived(secretFieldsByKind[kind]);
	const stored = (f: string) => !!repository?.secretFields?.[f];

	const scanKey = $derived(scan?.keys[0]);
	/** The pinned host key: a newly confirmed one, else the stored one. */
	const pinnedKey = $derived(
		scanKey && confirmed ? scanKey.key : (repository?.config.hostKey ?? '')
	);
	const keyChangedFromStored = $derived(
		!!scanKey && !!repository?.hostKey && scanKey.key !== repository.hostKey.key
	);

	function required(field: TextField): string | undefined {
		return touched && !cfg[field].trim() ? m.backup_field_required() : undefined;
	}
	function secretRequired(field: TextField): string | undefined {
		if (!touched || cfg[field] || (stored(field) && !clear[field])) return undefined;
		return m.backup_field_required();
	}

	type ErrKey = TextField | 'name' | 'env' | 'key' | 'hostKey';
	const errors = $derived.by(() => {
		const e: Partial<Record<ErrKey, string | undefined>> = {};
		if (touched && !name.trim()) e.name = m.backup_field_required();
		e.password = secretRequired('password');
		if (touched && cfg.quota && !(Number(cfg.quota) > 0)) e.quota = m.bkp2_quota_invalid();
		switch (kind) {
			case 'local':
				e.path = required('path');
				if (touched && cfg.path && !cfg.path.startsWith('/')) e.path = m.backup_path_absolute();
				if (touched && !environmentId) e.env = m.backup_local_needs_host();
				break;
			case 'sftp': {
				e.host = required('host');
				e.path = required('path');
				const port = Number(cfg.port);
				if (touched && (!Number.isInteger(port) || port < 1 || port > 65535))
					e.port = m.bkp2_port_invalid();
				if (touched && keyMode === 'paste' && !pastedKey.trim()) e.key = m.backup_field_required();
				if (touched && keyMode === 'generate' && !generated) e.key = m.bkp2_key_not_ready();
				if (touched && !pinnedKey) e.hostKey = m.bkp2_hostkey_required();
				break;
			}
			case 's3':
				e.endpoint = required('endpoint');
				e.bucket = required('bucket');
				e.accessKeyId = required('accessKeyId');
				e.secretAccessKey = secretRequired('secretAccessKey');
				break;
			case 'b2':
				e.bucket = required('bucket');
				e.accountId = required('accountId');
				e.accountKey = secretRequired('accountKey');
				break;
			case 'rest':
				e.restUrl = required('restUrl');
				break;
		}
		return e;
	});

	function buildConfig(): BackupRepositoryConfig {
		const fields: Record<BackupRepositoryKind, TextField[]> = {
			local: ['path'],
			sftp: ['host', 'user', 'path'],
			s3: ['endpoint', 'bucket', 'prefix', 'region', 'accessKeyId'],
			b2: ['bucket', 'prefix', 'accountId'],
			rest: ['restUrl']
		};
		const config: Record<string, string | number> = {};
		for (const f of fields[kind]) {
			const v = cfg[f].trim();
			if (v) config[f] = v;
		}
		for (const f of secretFields) {
			const v = cfg[f as TextField];
			if (v) config[f] = v;
		}
		if (kind === 'sftp') {
			config.port = Number(cfg.port) || 22;
			if (pinnedKey) config.hostKey = pinnedKey;
			if (keyMode === 'generate' && generated) config.sshKeySealed = generated.sealedKey;
			if (keyMode === 'paste' && pastedKey.trim()) {
				config.sshPrivateKey = pastedKey;
				if (passphrase) config.sshKeyPassphrase = passphrase;
			}
		}
		if (kind !== 'local' && Number(cfg.quota) > 0)
			config.quotaBytes = Math.round(Number(cfg.quota) * 1024 ** 3);
		return config as BackupRepositoryConfig;
	}

	function body() {
		const clearSecrets = secretFields.filter(
			(f) => f !== 'password' && clear[f] && !cfg[f as TextField]
		);
		return {
			name: name.trim(),
			kind,
			environmentId: kind === 'sftp' ? repository?.environmentId : environmentId || undefined,
			config: buildConfig(),
			clearSecrets: clearSecrets.length ? clearSecrets : undefined
		};
	}

	async function fetchHostKey() {
		if (!cfg.host.trim()) {
			touched = true;
			return;
		}
		const seq = ++scanSeq;
		scanning = true;
		scanError = '';
		confirmed = false;
		try {
			const res = await call(
				api.POST('/backup-repositories/host-key', {
					body: {
						host: cfg.host.trim(),
						port: Number(cfg.port) || 22,
						environmentId: repository?.environmentId
					}
				})
			);
			if (seq === scanSeq) scan = res;
		} catch (err) {
			if (seq !== scanSeq) return;
			scan = undefined;
			scanError = errorMessage(err);
		} finally {
			if (seq === scanSeq) scanning = false;
		}
	}

	async function test() {
		touched = true;
		if (Object.values(errors).some(Boolean)) return;
		testing = true;
		testResult = undefined;
		failure = '';
		try {
			const b = body();
			testResult = await call(
				api.POST('/backup-repositories/test-config', {
					body: {
						repositoryId: repository?.id,
						name: b.name,
						kind: b.kind,
						config: b.config,
						environmentId: b.environmentId
					}
				})
			);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			testing = false;
		}
	}

	async function submit(ev: SubmitEvent) {
		ev.preventDefault();
		touched = true;
		if (Object.values(errors).some(Boolean)) return;
		busy = true;
		failure = '';
		try {
			if (repository) {
				const saved = await call(
					api.PUT('/backup-repositories/{repositoryId}', {
						params: { path: { repositoryId: repository.id } },
						body: body()
					})
				);
				onsaved(saved, false);
				open = false;
				return;
			}
			const saved = await call(api.POST('/backup-repositories', { body: body() }));
			let initialized = false;
			try {
				const res = await call(
					api.POST('/backup-repositories/{repositoryId}/init', {
						params: { path: { repositoryId: saved.id } },
						body: { environmentId: saved.environmentId ?? testResult?.environmentId }
					})
				);
				initialized = res.ok;
				if (!res.ok)
					toasts.error(m.backup_repo_test_failed({ name: saved.name, error: res.error ?? '' }));
			} catch (err) {
				toasts.error(errorMessage(err));
			}
			onsaved(saved, initialized);
			open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	function generatePassword() {
		const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
		const bytes = crypto.getRandomValues(new Uint8Array(32));
		cfg.password = Array.from(bytes, (b) => alphabet[b % alphabet.length]).join('');
		showPassword = true;
	}

	const title = $derived(
		repository ? m.backup_repo_edit_title({ name: repository.name }) : m.bkp2_dialog_title()
	);

	const secretLabels: Record<string, () => string> = {
		secretAccessKey: m.backup_field_secret_access_key,
		accountKey: m.backup_field_account_key,
		restPassword: m.backup_field_rest_password
	};

	const testText = $derived.by(() => {
		const r = testResult;
		if (!r?.ok) return '';
		const parts = [m.bkp2_test_ok()];
		if (r.totalBytes != null && r.freeBytes != null)
			parts.push(
				m.bkp2_test_space({ total: formatBytes(r.totalBytes), free: formatBytes(r.freeBytes) })
			);
		if (r.initialized) parts.push(m.bkp2_test_repo_exists({ count: r.snapshotCount ?? 0 }));
		else if (r.pathExists === false) parts.push(m.bkp2_test_path_missing());
		else if (r.pathEntries === 0) parts.push(m.bkp2_test_path_empty());
		else if (r.pathEntries) parts.push(m.bkp2_test_path_entries({ count: r.pathEntries }));
		return parts.join(' · ');
	});

	const shownKey = $derived(scanKey ?? repository?.hostKey);
	const publicKey = $derived(
		keyMode === 'generate'
			? generated?.publicKey
			: keyMode === 'keep'
				? repository?.config.sshPublicKey
				: undefined
	);
	const keyOptions = $derived([
		{ mode: 'generate' as const, title: m.bkp2_key_generate(), hint: m.bkp2_key_generate_hint() },
		{ mode: 'paste' as const, title: m.bkp2_key_paste(), hint: m.bkp2_key_paste_hint() }
	]);

	const labelCls = 'text-xs font-semibold text-ink-muted';
	const inputCls = 'input h-10 font-mono text-[13px]';
</script>

{#snippet secretInput(field: TextField)}
	{@const err = errors[field]}
	<div class="flex flex-col gap-1.5">
		<label for="{formId}-{field}" class="text-sm font-medium">{secretLabels[field]?.()}</label>
		<input
			id="{formId}-{field}"
			class="input font-mono"
			type="password"
			autocomplete="new-password"
			spellcheck="false"
			placeholder={stored(field) && !clear[field] ? m.backup_secret_stored() : ''}
			aria-invalid={err ? 'true' : undefined}
			bind:value={cfg[field]}
		/>
		{#if err}<p class="text-xs font-medium text-danger-ink">{err}</p>{/if}
		{#if editing && stored(field)}
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={clear[field]} />
				{m.backup_secret_clear()}
			</label>
		{/if}
	</div>
{/snippet}

<Modal bind:open size="form" {title} description={m.bkp2_dialog_intro()}>
	<form id={formId} class="flex flex-col gap-[18px]" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<fieldset class="flex min-w-0 flex-col gap-[18px]" disabled={busy}>
			<legend class="sr-only">{title}</legend>
			{#if !editing}
				<div class="flex flex-col gap-2">
					<div class="flex items-center justify-between gap-3">
						<span class="flex items-center gap-1.5">
							<span id="{formId}-kind" class={labelCls}>{m.backup_field_kind()}</span>
							<HelpButton id="backups.target.type" label={m.backup_field_kind()} />
						</span>
						<PageHelpButton
							id={kind === 'sftp' ? 'backups.target.sftp' : 'backups.target'}
							compact
						/>
					</div>
					<div role="radiogroup" aria-labelledby="{formId}-kind" class="flex flex-wrap gap-1.5">
						{#each repositoryKinds as k (k)}
							<button
								type="button"
								role="radio"
								aria-checked={kind === k}
								class="h-[34px] rounded-lg px-3 text-[13px] {kind === k
									? 'border-2 border-brand-blue bg-select font-semibold text-brand-blue'
									: 'border border-line bg-card font-medium hover:bg-page'}"
								onclick={() => {
									kind = k;
									testResult = undefined;
								}}
							>
								{kindLabel(k)}
							</button>
						{/each}
					</div>
				</div>
			{/if}

			{#if kind === 'sftp'}
				<div class="grid gap-x-4 gap-y-3.5 sm:grid-cols-2">
					<div class="flex flex-col gap-1.5">
						<label for="{formId}-name" class={labelCls}>{m.backup_field_name()}</label>
						<input
							id="{formId}-name"
							class="input h-10"
							maxlength="100"
							autocomplete="off"
							aria-invalid={errors.name ? 'true' : undefined}
							bind:value={name}
						/>
						{#if errors.name}<p class="text-xs font-medium text-danger-ink">{errors.name}</p>{/if}
					</div>
					<div class="grid grid-cols-[minmax(0,1fr)_88px] gap-2.5">
						<div class="flex min-w-0 flex-col gap-1.5">
							<label for="{formId}-host" class={labelCls}>{m.backup_field_host()}</label>
							<input
								id="{formId}-host"
								class={inputCls}
								autocomplete="off"
								spellcheck="false"
								aria-invalid={errors.host ? 'true' : undefined}
								bind:value={cfg.host}
								onchange={() => {
									if (!scan && !repository?.hostKey && cfg.host.trim()) void fetchHostKey();
								}}
							/>
							{#if errors.host}<p class="text-xs font-medium text-danger-ink">{errors.host}</p>{/if}
						</div>
						<div class="flex min-w-0 flex-col gap-1.5">
							<label for="{formId}-port" class={labelCls}>{m.bkp2_field_port()}</label>
							<input
								id="{formId}-port"
								class={inputCls}
								inputmode="numeric"
								autocomplete="off"
								aria-invalid={errors.port ? 'true' : undefined}
								bind:value={cfg.port}
							/>
							{#if errors.port}<p class="text-xs font-medium text-danger-ink">{errors.port}</p>{/if}
						</div>
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="{formId}-user" class={labelCls}>{m.bkp2_field_user()}</label>
						<input
							id="{formId}-user"
							class={inputCls}
							autocomplete="off"
							spellcheck="false"
							bind:value={cfg.user}
						/>
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="{formId}-path" class={labelCls}>{m.bkp2_field_target_path()}</label>
						<input
							id="{formId}-path"
							class={inputCls}
							autocomplete="off"
							spellcheck="false"
							placeholder="/backups/con10er"
							aria-invalid={errors.path ? 'true' : undefined}
							aria-describedby="{formId}-path-hint"
							bind:value={cfg.path}
						/>
						<p id="{formId}-path-hint" class="text-xs text-ink-muted">{m.bkp2_path_created()}</p>
						{#if errors.path}<p class="text-xs font-medium text-danger-ink">{errors.path}</p>{/if}
					</div>
				</div>

				<fieldset class="flex min-w-0 flex-col gap-2.5">
					<legend class="mb-2 flex items-center gap-1.5 {labelCls}">
						{m.bkp2_ssh_key()}
						<HelpButton id="backups.target.key" label={m.bkp2_ssh_key()} />
					</legend>
					<div class="grid gap-2.5 sm:grid-cols-2">
						{#each keyOptions as opt (opt.mode)}
							<label
								class="flex cursor-pointer items-start gap-2.5 rounded-[10px] p-3 {keyMode ===
								opt.mode
									? 'border-2 border-brand-blue bg-[#f4f7fc]'
									: 'border border-line'}"
							>
								<input
									type="radio"
									name="{formId}-keymode"
									value={opt.mode}
									class="mt-0.5 accent-brand-blue"
									bind:group={keyMode}
								/>
								<span class="flex flex-col gap-0.5">
									<b class="text-[13px]">{opt.title}</b>
									<span class="text-xs text-ink-muted">{opt.hint}</span>
								</span>
							</label>
						{/each}
					</div>
					{#if keyMode === 'paste'}
						<div class="grid gap-2.5 sm:grid-cols-[minmax(0,1fr)_220px]">
							<div class="flex flex-col gap-1.5">
								<label for="{formId}-pkey" class={labelCls}>{m.bkp2_key_private()}</label>
								<textarea
									id="{formId}-pkey"
									class="input h-24 resize-y py-2 font-mono text-xs"
									spellcheck="false"
									autocomplete="off"
									placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
									aria-invalid={errors.key ? 'true' : undefined}
									bind:value={pastedKey}></textarea>
							</div>
							<div class="flex flex-col gap-1.5">
								<label for="{formId}-pass" class={labelCls}>{m.bkp2_key_passphrase()}</label>
								<input
									id="{formId}-pass"
									class="input h-10"
									type="password"
									autocomplete="off"
									bind:value={passphrase}
								/>
								<p class="text-xs text-ink-muted">{m.bkp2_key_passphrase_hint()}</p>
							</div>
						</div>
					{/if}
					{#if publicKey}
						<div class="flex flex-col gap-1.5">
							<span class="text-xs text-ink-muted">
								{m.bkp2_pubkey_hint_before()}
								<code class="font-mono text-ink">~/.ssh/authorized_keys</code>
								{m.bkp2_pubkey_hint_after()}
							</span>
							<div class="flex items-stretch gap-2">
								<div
									class="min-w-0 flex-1 truncate rounded-lg bg-brand-anthracite px-3 py-2.5 font-mono text-xs text-[#e2e8f0]"
									title={publicKey}
								>
									{publicKey}
								</div>
								<CopyButton
									text={publicKey}
									label={m.bkp2_copy()}
									class="inline-flex flex-none items-center gap-1.5 rounded-lg border border-line-strong bg-card px-3 text-[13px] font-semibold text-brand-blue hover:bg-select"
								/>
							</div>
						</div>
					{/if}
					{#if keyMode === 'keep' && editing}
						<p class="text-xs text-ink-muted">{m.bkp2_key_keep_hint()}</p>
					{/if}
					{#if errors.key}<p class="text-xs font-medium text-danger-ink">{errors.key}</p>{/if}
				</fieldset>

				<div class="flex flex-col gap-2.5 rounded-[10px] border border-line bg-brand-light p-3.5">
					<div class="flex items-center justify-between gap-3">
						<span class="flex min-w-0 flex-col gap-0.5">
							<b class="flex items-center gap-1.5 text-[13px]">
								{m.bkp2_hostkey_title()}
								<HelpButton id="backups.target.hostkey" label={m.bkp2_hostkey_title()} />
							</b>
							<span class="text-xs text-ink-muted">
								{#if scan}
									{m.bkp2_hostkey_fetched({
										host: `${scan.host}:${scan.port}`,
										env: scan.environmentName,
										when: formatRelative(scan.fetchedAt)
									})}
								{:else if repository?.hostKey}
									{m.bkp2_hostkey_pinned()}
								{:else}
									{m.bkp2_hostkey_not_fetched()}
								{/if}
							</span>
						</span>
						<button
							type="button"
							class="h-8 flex-none rounded-lg border border-line bg-card px-3 text-[13px] font-medium hover:bg-page"
							disabled={scanning}
							onclick={fetchHostKey}
						>
							{scan || repository?.hostKey ? m.bkp2_hostkey_refetch() : m.bkp2_hostkey_fetch()}
						</button>
					</div>
					{#if scanError}<p class="text-xs font-medium text-danger-ink">{scanError}</p>{/if}
					{#if repository?.hostKeyChanged && !scan}
						<Notice kind="warning">
							{m.bkp2_hostkey_changed_notice({
								old: repository.hostKey?.fingerprint ?? '',
								seen: repository.hostKeyChanged.seen?.fingerprint ?? '–'
							})}
						</Notice>
					{/if}
					{#if shownKey}
						<div class="grid grid-cols-[110px_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-xs">
							<span class="text-ink-muted">{m.bkp2_hostkey_type()}</span>
							<span class="font-mono">{shownKey.type}</span>
							<span class="text-ink-muted">{m.bkp2_hostkey_fingerprint()}</span>
							<span class="font-mono font-medium break-all">{shownKey.fingerprint}</span>
							{#if keyChangedFromStored && repository?.hostKey}
								<span class="text-ink-muted">{m.bkp2_hostkey_previous()}</span>
								<span class="font-mono break-all text-warning-ink">
									{repository.hostKey.fingerprint}
								</span>
							{/if}
						</div>
					{/if}
					{#if scanKey && (!repository?.hostKey || keyChangedFromStored)}
						<label class="flex items-start gap-2.5 text-[13px] leading-normal">
							<input type="checkbox" class="mt-[3px] accent-brand-blue" bind:checked={confirmed} />
							<span>
								{m.bkp2_hostkey_confirm_before()}
								<code class="font-mono">known_hosts</code>
								{m.bkp2_hostkey_confirm_after()}
							</span>
						</label>
					{/if}
					{#if errors.hostKey}
						<p class="text-xs font-medium text-danger-ink">{errors.hostKey}</p>
					{/if}
				</div>
			{:else}
				<div class="grid gap-x-4 gap-y-3.5 sm:grid-cols-2">
					<Field
						label={m.backup_field_name()}
						error={errors.name}
						bind:value={name}
						maxlength={100}
						autocomplete="off"
						required
					/>
					<div class="flex flex-col gap-1.5">
						<label for="{formId}-env" class="text-sm font-medium">{m.backup_field_host()}</label>
						<select
							id="{formId}-env"
							class="input"
							bind:value={environmentId}
							aria-describedby="{formId}-env-hint"
							aria-invalid={errors.env ? 'true' : undefined}
						>
							{#if kind !== 'local'}<option value="">{m.backup_host_any()}</option>{/if}
							{#each environments as e (e.id)}
								<option value={e.id}>{e.name}</option>
							{/each}
						</select>
						<p id="{formId}-env-hint" class="text-xs text-ink-faint">
							{kind === 'local' ? m.backup_host_local_hint() : m.backup_host_hint()}
						</p>
						{#if errors.env}<p class="text-xs font-medium text-danger-ink">{errors.env}</p>{/if}
					</div>
				</div>
				{#if kind === 'local'}
					<Field
						label={m.backup_field_path()}
						hint={m.backup_field_path_hint()}
						error={errors.path}
						bind:value={cfg.path}
						placeholder="/srv/backups/restic"
						autocomplete="off"
						spellcheck={false}
					/>
				{:else if kind === 's3'}
					<Field
						label={m.backup_field_endpoint()}
						hint={m.backup_field_endpoint_hint()}
						error={errors.endpoint}
						bind:value={cfg.endpoint}
						placeholder="https://s3.eu-central-1.amazonaws.com"
						autocomplete="off"
						spellcheck={false}
					/>
					<div class="grid gap-4 sm:grid-cols-2">
						<Field
							label={m.backup_field_bucket()}
							error={errors.bucket}
							bind:value={cfg.bucket}
							autocomplete="off"
							spellcheck={false}
						/>
						<Field
							label={m.backup_field_prefix()}
							bind:value={cfg.prefix}
							autocomplete="off"
							spellcheck={false}
						/>
						<Field
							label={m.backup_field_region()}
							bind:value={cfg.region}
							autocomplete="off"
							spellcheck={false}
						/>
						<Field
							label={m.backup_field_access_key_id()}
							error={errors.accessKeyId}
							bind:value={cfg.accessKeyId}
							autocomplete="off"
							spellcheck={false}
						/>
					</div>
					{@render secretInput('secretAccessKey')}
				{:else if kind === 'b2'}
					<div class="grid gap-4 sm:grid-cols-2">
						<Field
							label={m.backup_field_bucket()}
							error={errors.bucket}
							bind:value={cfg.bucket}
							autocomplete="off"
							spellcheck={false}
						/>
						<Field
							label={m.backup_field_prefix()}
							bind:value={cfg.prefix}
							autocomplete="off"
							spellcheck={false}
						/>
					</div>
					<Field
						label={m.backup_field_account_id()}
						error={errors.accountId}
						bind:value={cfg.accountId}
						autocomplete="off"
						spellcheck={false}
					/>
					{@render secretInput('accountKey')}
				{:else}
					<Field
						label={m.backup_field_rest_url()}
						hint={m.backup_field_rest_url_hint()}
						error={errors.restUrl}
						bind:value={cfg.restUrl}
						placeholder="https://backup.example.com:8000/repo"
						autocomplete="off"
						spellcheck={false}
					/>
					{@render secretInput('restPassword')}
				{/if}
				{#if kind !== 'local'}
					<Field
						label={m.bkp2_field_quota()}
						hint={m.bkp2_field_quota_hint()}
						error={errors.quota}
						bind:value={cfg.quota}
						inputmode="decimal"
						autocomplete="off"
					/>
				{/if}
			{/if}

			<div class="flex flex-col gap-1.5">
				<div class="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
					<div class="flex flex-col gap-1.5">
						<span class="flex items-center gap-1.5">
							<label for="{formId}-password" class={labelCls}>
								{m.bkp2_field_restic_password()}
							</label>
							<HelpButton id="backups.target.password" label={m.bkp2_field_restic_password()} />
						</span>
						<input
							id="{formId}-password"
							class="input h-10"
							type={showPassword ? 'text' : 'password'}
							autocomplete="new-password"
							spellcheck="false"
							placeholder={stored('password') ? m.backup_secret_stored() : ''}
							aria-invalid={errors.password ? 'true' : undefined}
							aria-describedby="{formId}-password-hint"
							bind:value={cfg.password}
						/>
					</div>
					{#if !editing}
						<button
							type="button"
							class="h-10 rounded-lg border border-line bg-card px-3.5 text-[13px] font-medium hover:bg-page"
							onclick={generatePassword}
						>
							{m.bkp2_generate()}
						</button>
					{/if}
				</div>
				<p id="{formId}-password-hint" class="text-xs text-ink-muted">
					{editing ? m.backup_password_change_warning() : m.bkp2_password_hint()}
				</p>
				{#if errors.password}
					<p class="text-xs font-medium text-danger-ink">{errors.password}</p>
				{/if}
			</div>

			{#if testResult}
				{#if testResult.ok}
					<div
						class="flex items-center gap-2.5 rounded-lg bg-chip-ok px-3 py-2.5 text-[13px] font-semibold text-success-ink"
						role="status"
					>
						<Check class="size-4 flex-none" aria-hidden="true" />{testText}
					</div>
				{:else}
					<Notice kind="error">
						{testResult.hostKeyMismatch ? m.bkp2_test_hostkey_mismatch() : (testResult.error ?? '')}
					</Notice>
				{/if}
			{/if}
		</fieldset>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="button"
			class="h-10 rounded-lg border border-line-strong bg-card px-4 text-sm font-semibold text-brand-blue hover:bg-select disabled:opacity-60"
			disabled={busy || testing}
			onclick={test}
		>
			{testing ? m.bkp2_testing() : m.bkp2_test()}
		</button>
		<button type="submit" form={formId} class="btn btn-primary h-10" disabled={busy}>
			{editing ? m.common_save() : m.bkp2_create_and_init()}
		</button>
	{/snippet}
</Modal>
