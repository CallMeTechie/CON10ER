<script lang="ts">
	import { untrack } from 'svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { GitCredential, GitCredentialKind } from '#lib/git.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		credential,
		onsaved
	}: {
		open?: boolean;
		/** Credential to edit; undefined to create one. */
		credential?: GitCredential;
		onsaved: (c: GitCredential) => void;
	} = $props();

	type KeySource = 'generate' | 'paste' | 'keep';

	let name = $state('');
	let kind = $state<GitCredentialKind>('https');
	let username = $state('');
	let token = $state('');
	let showToken = $state(false);
	let replaceToken = $state(false);
	let keySource = $state<KeySource>('generate');
	let privateKey = $state('');
	let knownHosts = $state('');
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);
	/** Set after saving an SSH credential with a new key: shows the public key. */
	let result = $state<GitCredential | undefined>();

	const editing = $derived(!!credential);
	const formId = $props.id();

	// Reset the form whenever the dialog opens.
	$effect(() => {
		if (!open) return;
		const c = untrack(() => credential);
		name = c?.name ?? '';
		kind = c?.kind ?? 'https';
		username = c?.username ?? '';
		token = '';
		showToken = false;
		replaceToken = !c;
		keySource = c ? 'keep' : 'generate';
		privateKey = '';
		knownHosts = c?.knownHosts ?? '';
		failure = '';
		touched = false;
		result = undefined;
	});

	const nameError = $derived(touched && !name.trim() ? m.git_cred_name_required() : undefined);
	const tokenError = $derived(
		touched && kind === 'https' && replaceToken && !token ? m.git_cred_token_required() : undefined
	);
	const keyError = $derived(
		touched && kind === 'ssh' && keySource === 'paste' && !privateKey.trim()
			? m.git_cred_key_required()
			: undefined
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		if (nameError || tokenError || keyError) return;
		busy = true;
		failure = '';
		const generate = kind === 'ssh' && keySource === 'generate';
		const secret =
			kind === 'https'
				? replaceToken
					? token
					: undefined
				: keySource === 'paste'
					? privateKey.trim() + '\n'
					: undefined;
		try {
			let saved: GitCredential;
			if (credential) {
				saved = await call(
					api.PATCH('/git-credentials/{gitCredentialId}', {
						params: { path: { gitCredentialId: credential.id } },
						body: {
							name: name.trim(),
							username: username.trim(),
							secret,
							generateKey: generate || undefined,
							knownHosts: kind === 'ssh' ? knownHosts.trim() : undefined
						}
					})
				);
			} else {
				saved = await call(
					api.POST('/git-credentials', {
						body: {
							name: name.trim(),
							kind,
							username: username.trim() || undefined,
							secret,
							generateKey: generate || undefined,
							knownHosts: kind === 'ssh' && knownHosts.trim() ? knownHosts.trim() : undefined
						}
					})
				);
			}
			token = '';
			privateKey = '';
			onsaved(saved);
			if (generate && saved.publicKey) result = saved;
			else open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const title = $derived(
		result
			? m.git_cred_key_created_title()
			: credential
				? m.git_cred_edit_title({ name: credential.name })
				: m.git_cred_create_title()
	);
</script>

<Modal bind:open size="lg" {title}>
	{#if result}
		<div class="flex flex-col gap-4">
			<Notice kind="success" title={m.git_cred_key_created()}>
				{m.git_cred_deploy_key_hint()}
			</Notice>
			<div class="flex flex-col gap-1.5">
				<span class="text-sm font-medium" id="{formId}-pub-label">{m.git_cred_public_key()}</span>
				<pre
					class="max-h-40 overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[12.5px] break-all whitespace-pre-wrap"
					aria-labelledby="{formId}-pub-label">{result.publicKey}</pre>
				<div><CopyButton text={result.publicKey ?? ''} label={m.git_cred_copy_public_key()} /></div>
				{#if result.fingerprint}
					<p class="text-xs text-ink-muted">
						{m.git_cred_fingerprint()}: <code class="font-mono">{result.fingerprint}</code>
					</p>
				{/if}
			</div>
			{#if !result.knownHosts}
				<Notice kind="warning" title={m.git_cred_known_hosts_missing_title()}>
					{m.git_cred_known_hosts_missing()}
				</Notice>
			{/if}
		</div>
	{:else}
		<form id={formId} class="flex flex-col gap-4" onsubmit={submit} novalidate>
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<fieldset class="flex flex-col gap-4" disabled={busy}>
				<legend class="sr-only">{title}</legend>
				<Field
					label={m.git_cred_name()}
					hint={m.git_cred_name_hint()}
					error={nameError}
					bind:value={name}
					maxlength={100}
					autocomplete="off"
					required
				/>
				{#if !editing}
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-1 text-sm font-medium">{m.git_cred_kind()}</legend>
						<label class="flex items-start gap-3 text-sm">
							<input
								type="radio"
								name="{formId}-kind"
								value="https"
								class="mt-0.5 size-4 accent-brand-blue"
								bind:group={kind}
							/>
							<span>
								<span class="font-medium">{m.git_cred_kind_https()}</span>
								<span class="block text-ink-muted">{m.git_cred_kind_https_hint()}</span>
							</span>
						</label>
						<label class="flex items-start gap-3 text-sm">
							<input
								type="radio"
								name="{formId}-kind"
								value="ssh"
								class="mt-0.5 size-4 accent-brand-blue"
								bind:group={kind}
							/>
							<span>
								<span class="font-medium">{m.git_cred_kind_ssh()}</span>
								<span class="block text-ink-muted">{m.git_cred_kind_ssh_hint()}</span>
							</span>
						</label>
					</fieldset>
				{:else}
					<p class="text-sm">
						<span class="font-medium">{m.git_cred_kind()}:</span>
						{kind === 'ssh' ? m.git_cred_kind_ssh() : m.git_cred_kind_https()}
					</p>
				{/if}

				<Field
					label={m.git_cred_username()}
					hint={kind === 'ssh' ? m.git_cred_username_ssh_hint() : m.git_cred_username_https_hint()}
					bind:value={username}
					placeholder="git"
					maxlength={255}
					autocomplete="off"
					autocapitalize="none"
					spellcheck={false}
				/>

				{#if kind === 'https'}
					{#if editing}
						<label class="flex items-center gap-2 text-sm">
							<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={replaceToken} />
							{m.git_cred_replace_token()}
						</label>
					{/if}
					{#if replaceToken}
						<div class="flex flex-col gap-1.5">
							<label for="{formId}-token" class="text-sm font-medium">{m.git_cred_token()}</label>
							<input
								id="{formId}-token"
								class="input font-mono"
								type={showToken ? 'text' : 'password'}
								autocomplete="new-password"
								spellcheck="false"
								aria-invalid={tokenError ? 'true' : undefined}
								aria-describedby="{formId}-token-hint{tokenError ? ` ${formId}-token-err` : ''}"
								bind:value={token}
							/>
							<p id="{formId}-token-hint" class="text-xs text-ink-faint">
								{m.git_cred_token_hint()}
							</p>
							{#if tokenError}
								<p id="{formId}-token-err" class="text-xs font-medium text-danger-ink">
									{tokenError}
								</p>
							{/if}
							<label class="flex items-center gap-2 text-sm">
								<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={showToken} />
								{m.secret_show_input()}
							</label>
						</div>
					{/if}
				{:else}
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-1 text-sm font-medium">{m.git_cred_key()}</legend>
						{#if editing}
							<label class="flex items-start gap-3 text-sm">
								<input
									type="radio"
									name="{formId}-key"
									value="keep"
									class="mt-0.5 size-4 accent-brand-blue"
									bind:group={keySource}
								/>
								<span class="font-medium">{m.git_cred_key_keep()}</span>
							</label>
						{/if}
						<label class="flex items-start gap-3 text-sm">
							<input
								type="radio"
								name="{formId}-key"
								value="generate"
								class="mt-0.5 size-4 accent-brand-blue"
								bind:group={keySource}
							/>
							<span>
								<span class="font-medium">
									{editing ? m.git_cred_key_regenerate() : m.git_cred_key_generate()}
								</span>
								<span class="block text-ink-muted">{m.git_cred_key_generate_hint()}</span>
							</span>
						</label>
						<label class="flex items-start gap-3 text-sm">
							<input
								type="radio"
								name="{formId}-key"
								value="paste"
								class="mt-0.5 size-4 accent-brand-blue"
								bind:group={keySource}
							/>
							<span>
								<span class="font-medium">{m.git_cred_key_paste()}</span>
								<span class="block text-ink-muted">{m.git_cred_key_paste_hint()}</span>
							</span>
						</label>
					</fieldset>
					{#if editing && keySource !== 'keep'}
						<Notice kind="warning">{m.git_cred_key_replace_warning()}</Notice>
					{/if}
					{#if keySource === 'paste'}
						<div class="flex flex-col gap-1.5">
							<label for="{formId}-key" class="text-sm font-medium">
								{m.git_cred_private_key()}
							</label>
							<textarea
								id="{formId}-key"
								class="input h-36 resize-y py-2 font-mono text-[12.5px]"
								autocomplete="off"
								spellcheck="false"
								placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
								aria-invalid={keyError ? 'true' : undefined}
								aria-describedby={keyError ? `${formId}-key-err` : undefined}
								bind:value={privateKey}></textarea>
							{#if keyError}
								<p id="{formId}-key-err" class="text-xs font-medium text-danger-ink">
									{keyError}
								</p>
							{/if}
						</div>
					{/if}
					<div class="flex flex-col gap-1.5">
						<label for="{formId}-hosts" class="text-sm font-medium">
							{m.git_cred_known_hosts()}
						</label>
						<textarea
							id="{formId}-hosts"
							class="input h-28 resize-y py-2 font-mono text-[12.5px]"
							autocomplete="off"
							spellcheck="false"
							placeholder="git.example.com ssh-ed25519 AAAA…"
							aria-describedby="{formId}-hosts-hint"
							bind:value={knownHosts}></textarea>
						<p id="{formId}-hosts-hint" class="text-xs text-ink-faint">
							{m.git_cred_known_hosts_hint()}
							<code class="font-mono">ssh-keyscan -t ed25519 git.example.com</code>
						</p>
					</div>
					{#if !knownHosts.trim()}
						<Notice kind="warning" title={m.git_cred_known_hosts_missing_title()}>
							{m.git_cred_known_hosts_missing()}
						</Notice>
					{/if}
				{/if}
			</fieldset>
		</form>
	{/if}
	{#snippet footer()}
		{#if result}
			<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
				{m.git_cred_done()}
			</button>
		{:else}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			<button type="submit" form={formId} class="btn btn-primary" disabled={busy}>
				{editing ? m.common_save() : m.git_cred_create()}
			</button>
		{/if}
	{/snippet}
</Modal>
