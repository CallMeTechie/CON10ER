<script lang="ts">
	import { untrack } from 'svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		kindLabel,
		repositoryKinds,
		secretFieldsByKind,
		type BackupRepository,
		type BackupRepositoryConfig,
		type BackupRepositoryKind
	} from '#lib/backups.ts';
	import { m } from '#lib/i18n.ts';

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
		onsaved: (r: BackupRepository) => void;
	} = $props();

	type Text = Record<keyof BackupRepositoryConfig, string>;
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
		password: ''
	});

	let name = $state('');
	let kind = $state<BackupRepositoryKind>('local');
	let environmentId = $state('');
	let cfg = $state<Text>(emptyConfig());
	let clear = $state<Record<string, boolean>>({});
	let showSecrets = $state(false);
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);

	const editing = $derived(!!repository);
	const formId = $props.id();

	$effect(() => {
		if (!open) return;
		const r = untrack(() => repository);
		name = r?.name ?? '';
		kind = r?.kind ?? 'local';
		environmentId = r?.environmentId ?? untrack(() => environments)[0]?.id ?? '';
		const c = emptyConfig();
		for (const [k, v] of Object.entries(r?.config ?? {})) {
			if (typeof v === 'string') c[k as keyof Text] = v;
		}
		cfg = c;
		clear = {};
		showSecrets = false;
		failure = '';
		touched = false;
	});

	const secretFields = $derived(secretFieldsByKind[kind]);
	/** Whether a secret is already stored (only when editing). */
	const stored = (f: string) => !!repository?.secretFields?.[f];

	function required(field: keyof Text): string | undefined {
		return touched && !cfg[field].trim() ? m.backup_field_required() : undefined;
	}
	/** Secrets are required unless one is stored already. */
	function secretRequired(field: keyof Text): string | undefined {
		if (!touched || cfg[field] || (stored(field) && !clear[field])) return undefined;
		return m.backup_field_required();
	}

	const errors = $derived.by(() => {
		const e: Partial<Record<keyof Text | 'name' | 'env', string | undefined>> = {};
		if (touched && !name.trim()) e.name = m.backup_field_required();
		e.password = secretRequired('password');
		switch (kind) {
			case 'local':
				e.path = required('path');
				if (touched && cfg.path && !cfg.path.startsWith('/')) e.path = m.backup_path_absolute();
				if (touched && !environmentId) e.env = m.backup_local_needs_host();
				break;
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

	async function submit(ev: SubmitEvent) {
		ev.preventDefault();
		touched = true;
		if (Object.values(errors).some(Boolean)) return;
		busy = true;
		failure = '';
		const fields: Record<BackupRepositoryKind, (keyof Text)[]> = {
			local: ['path'],
			s3: ['endpoint', 'bucket', 'prefix', 'region', 'accessKeyId'],
			b2: ['bucket', 'prefix', 'accountId'],
			rest: ['restUrl']
		};
		const config: BackupRepositoryConfig = {};
		for (const f of fields[kind]) if (cfg[f].trim()) config[f] = cfg[f].trim();
		// Secrets are only sent when entered; empty keeps the stored value.
		for (const f of secretFields) if (cfg[f]) config[f] = cfg[f];
		const clearSecrets = secretFields.filter((f) => f !== 'password' && clear[f] && !cfg[f]);
		const body = {
			name: name.trim(),
			kind,
			environmentId: environmentId || undefined,
			config,
			clearSecrets: clearSecrets.length ? clearSecrets : undefined
		};
		try {
			const saved = repository
				? await call(
						api.PUT('/backup-repositories/{repositoryId}', {
							params: { path: { repositoryId: repository.id } },
							body
						})
					)
				: await call(api.POST('/backup-repositories', { body }));
			for (const f of secretFields) cfg[f] = '';
			onsaved(saved);
			open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const title = $derived(
		repository ? m.backup_repo_edit_title({ name: repository.name }) : m.backup_repo_create_title()
	);

	const secretLabels: Record<string, () => string> = {
		password: m.backup_field_password,
		secretAccessKey: m.backup_field_secret_access_key,
		accountKey: m.backup_field_account_key,
		restPassword: m.backup_field_rest_password
	};
	const secretHints: Record<string, () => string> = {
		password: m.backup_field_password_hint
	};
</script>

{#snippet secretInput(field: keyof Text)}
	{@const err = errors[field]}
	<div class="flex flex-col gap-1.5">
		<label for="{formId}-{field}" class="text-sm font-medium">{secretLabels[field]?.()}</label>
		<input
			id="{formId}-{field}"
			class="input font-mono"
			type={showSecrets ? 'text' : 'password'}
			autocomplete="new-password"
			spellcheck="false"
			placeholder={stored(field) && !clear[field] ? m.backup_secret_stored() : ''}
			aria-invalid={err ? 'true' : undefined}
			aria-describedby="{formId}-{field}-hint{err ? ` ${formId}-{field}-err` : ''}"
			bind:value={cfg[field]}
		/>
		<p id="{formId}-{field}-hint" class="text-xs text-ink-faint">
			{secretHints[field]?.() ?? ''}
			{stored(field) ? m.backup_secret_keep_hint() : m.backup_secret_write_only()}
		</p>
		{#if err}<p id="{formId}-{field}-err" class="text-xs font-medium text-danger-ink">{err}</p>{/if}
		{#if editing && stored(field) && field !== 'password'}
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={clear[field]} />
				{m.backup_secret_clear()}
			</label>
		{/if}
	</div>
{/snippet}

<Modal bind:open size="lg" {title}>
	<form id={formId} class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<fieldset class="flex flex-col gap-4" disabled={busy}>
			<legend class="sr-only">{title}</legend>
			<Field
				label={m.backup_field_name()}
				error={errors.name}
				bind:value={name}
				maxlength={100}
				autocomplete="off"
				required
			/>
			{#if !editing}
				<div class="flex flex-col gap-1.5">
					<label for="{formId}-kind" class="text-sm font-medium">{m.backup_field_kind()}</label>
					<select id="{formId}-kind" class="input" bind:value={kind}>
						{#each repositoryKinds as k (k)}
							<option value={k}>{kindLabel(k)}</option>
						{/each}
					</select>
				</div>
			{:else}
				<p class="text-sm">
					<span class="font-medium">{m.backup_field_kind()}:</span>
					{kindLabel(kind)}
				</p>
			{/if}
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

			{@render secretInput('password')}
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={showSecrets} />
				{m.secret_show_input()}
			</label>
			{#if kind !== 'local'}
				<Notice kind="info">{m.backup_network_hint()}</Notice>
			{/if}
			{#if editing}
				<Notice kind="warning">{m.backup_password_change_warning()}</Notice>
			{/if}
		</fieldset>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form={formId} class="btn btn-primary" disabled={busy}>
			{editing ? m.common_save() : m.backup_repo_create()}
		</button>
	{/snippet}
</Modal>
