<script lang="ts">
	import { untrack } from 'svelte';
	import Field from './Field.svelte';
	import Notice from './Notice.svelte';
	import { ApiFailure, api, call, errorMessage } from '#lib/api/client.ts';
	import {
		POLL_INTERVALS,
		isSshUrl,
		looksLikeRepoUrl,
		pollIntervalLabel,
		type GitCredential,
		type StackGit
	} from '#lib/git.ts';
	import { m } from '#lib/i18n.ts';

	let {
		stackId,
		formId,
		initial,
		canManageGlobal,
		busy = $bindable(false),
		onsaved
	}: {
		stackId: string;
		/** Id of the form element, so buttons outside (e.g. a modal footer) can submit it. */
		formId: string;
		/** Current configuration when editing; undefined to connect. */
		initial?: StackGit;
		/** Global `git:manage`: needed to attach a credential or move a stack that has one. */
		canManageGlobal: boolean;
		busy?: boolean;
		onsaved: (git: StackGit) => void;
	} = $props();

	const start = untrack(() => initial);
	let repoUrl = $state(start?.repoUrl ?? '');
	let ref = $state(start?.ref ?? '');
	let composePath = $state(start?.composePath ?? 'compose.yaml');
	let envPath = $state(start?.envPath ?? '');
	let credentialId = $state(start?.credentialId ?? '');
	let autoDeploy = $state(start?.autoDeploy ?? false);
	let pollIntervalSeconds = $state(start?.pollIntervalSeconds ?? 0);

	let credentials = $state<GitCredential[] | undefined>();
	let credentialsFailure = $state('');

	let touched = $state(false);
	let failure = $state('');
	let serverErrors = $state<{
		url?: string;
		ref?: string;
		compose?: string;
		env?: string;
		credential?: string;
		poll?: string;
	}>({});
	let privateHost = $state(false);

	$effect(() => {
		void loadCredentials();
	});

	async function loadCredentials() {
		try {
			credentials = await call(api.GET('/git-credentials'));
			credentialsFailure = '';
		} catch (err) {
			credentials = [];
			credentialsFailure =
				err instanceof ApiFailure && err.status === 403
					? m.git_form_credentials_forbidden()
					: errorMessage(err);
		}
	}

	const pollOptions = $derived(
		(POLL_INTERVALS as readonly number[]).includes(start?.pollIntervalSeconds ?? 0)
			? [...POLL_INTERVALS]
			: [...POLL_INTERVALS, start?.pollIntervalSeconds ?? 0].sort((a, b) => a - b)
	);

	// A stack that already uses a credential may only move to another URL with global rights.
	const credentialLocked = $derived(!canManageGlobal);
	const urlLocked = $derived(!canManageGlobal && !!start?.credentialId);

	const selected = $derived(credentials?.find((c) => c.id === credentialId));
	const urlError = $derived(
		serverErrors.url ??
			(touched && !repoUrl.trim()
				? m.git_form_url_required()
				: touched && !looksLikeRepoUrl(repoUrl)
					? m.git_form_url_invalid()
					: undefined)
	);
	const kindMismatch = $derived(
		!!selected && !!repoUrl.trim() && isSshUrl(repoUrl) !== (selected.kind === 'ssh')
	);

	function assignServerError(err: unknown) {
		serverErrors = {};
		privateHost = false;
		failure = '';
		if (!(err instanceof ApiFailure)) {
			failure = errorMessage(err);
			return;
		}
		if (err.code === 'private_host') {
			privateHost = true;
			serverErrors = { url: m.git_form_private_host_short() };
			return;
		}
		const msg = err.message;
		if (err.status === 400) {
			if (/Repository|URL/i.test(msg)) serverErrors = { url: msg };
			else if (/Branch|Tag/.test(msg)) serverErrors = { ref: msg };
			else if (/Compose/.test(msg)) serverErrors = { compose: msg };
			else if (/\.env/.test(msg)) serverErrors = { env: msg };
			else if (/Abfrageintervall|interval/i.test(msg)) serverErrors = { poll: msg };
			else if (/Zugangsdaten|credential/i.test(msg)) serverErrors = { credential: msg };
			else failure = msg;
			return;
		}
		failure = msg;
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		serverErrors = {};
		privateHost = false;
		if (urlError) return;
		busy = true;
		failure = '';
		try {
			const git = await call(
				api.PUT('/stacks/{stackId}/git', {
					params: { path: { stackId } },
					body: {
						repoUrl: repoUrl.trim(),
						ref: ref.trim(),
						composePath: composePath.trim() || 'compose.yaml',
						envPath: envPath.trim(),
						credentialId: credentialId || undefined,
						autoDeploy,
						pollIntervalSeconds
					}
				})
			);
			onsaved(git);
		} catch (err) {
			assignServerError(err);
		} finally {
			busy = false;
		}
	}

	const credentialSelectId = $props.id();
</script>

<form id={formId} class="flex flex-col gap-4" onsubmit={submit} novalidate>
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if privateHost}
		<Notice kind="error" title={m.git_form_private_host_title()}>
			{m.git_form_private_host()}
		</Notice>
	{/if}
	<fieldset class="flex flex-col gap-4" disabled={busy}>
		<legend class="sr-only">{m.git_form_legend()}</legend>
		<Field
			label={m.git_form_url()}
			hint={urlLocked ? m.git_form_url_locked() : m.git_form_url_hint()}
			error={urlError}
			bind:value={repoUrl}
			placeholder="https://git.example.com/team/app.git"
			autocomplete="off"
			autocapitalize="none"
			spellcheck={false}
			maxlength={2048}
			readonly={urlLocked}
			required
			oninput={() => (serverErrors = { ...serverErrors, url: undefined })}
		/>
		<div class="grid gap-4 sm:grid-cols-2">
			<Field
				label={m.git_form_ref()}
				hint={m.git_form_ref_hint()}
				error={serverErrors.ref}
				bind:value={ref}
				placeholder="main"
				autocomplete="off"
				autocapitalize="none"
				spellcheck={false}
				maxlength={255}
			/>
			<Field
				label={m.git_form_compose_path()}
				hint={m.git_form_compose_path_hint()}
				error={serverErrors.compose}
				bind:value={composePath}
				placeholder="compose.yaml"
				autocomplete="off"
				autocapitalize="none"
				spellcheck={false}
			/>
		</div>
		<Field
			label={m.git_form_env_path()}
			hint={m.git_form_env_path_hint()}
			error={serverErrors.env}
			bind:value={envPath}
			placeholder=".env"
			autocomplete="off"
			autocapitalize="none"
			spellcheck={false}
		/>
		<div class="flex flex-col gap-1.5">
			<label for={credentialSelectId} class="text-sm font-medium">{m.git_form_credential()}</label>
			<select
				id={credentialSelectId}
				class="input"
				bind:value={credentialId}
				disabled={credentialLocked}
				aria-invalid={serverErrors.credential ? 'true' : undefined}
				aria-describedby="{credentialSelectId}-hint"
			>
				<option value="">{m.git_form_credential_none()}</option>
				{#if credentialId && !credentials?.some((c) => c.id === credentialId)}
					<option value={credentialId}>{start?.credentialName ?? credentialId}</option>
				{/if}
				{#each credentials ?? [] as c (c.id)}
					<option value={c.id}>{c.name} ({c.kind === 'ssh' ? 'SSH' : 'HTTPS'})</option>
				{/each}
			</select>
			<p id="{credentialSelectId}-hint" class="text-xs text-ink-faint">
				{#if credentialLocked}
					{m.git_form_credential_locked()}
				{:else if credentialsFailure}
					{credentialsFailure}
				{:else}
					{m.git_form_credential_hint()}
					<a href="/settings/tenant/tresor?art=git" class="font-semibold text-brand-blue underline">
						{m.git_form_credential_manage()}
					</a>
				{/if}
			</p>
			{#if serverErrors.credential}
				<p class="text-xs font-medium text-danger-ink">{serverErrors.credential}</p>
			{/if}
			{#if /^http:\/\//i.test(repoUrl.trim())}
				<p class="text-xs font-medium text-warning-ink">{m.git_form_http_warning()}</p>
			{/if}
			{#if kindMismatch}
				<p class="text-xs font-medium text-warning-ink">{m.git_form_kind_mismatch()}</p>
			{/if}
		</div>
		<div class="flex flex-col gap-1.5">
			<label for="{credentialSelectId}-poll" class="text-sm font-medium">
				{m.git_form_poll()}
			</label>
			<select
				id="{credentialSelectId}-poll"
				class="input"
				bind:value={pollIntervalSeconds}
				aria-invalid={serverErrors.poll ? 'true' : undefined}
				aria-describedby="{credentialSelectId}-poll-hint"
			>
				{#each pollOptions as s (s)}
					<option value={s}>{pollIntervalLabel(s)}</option>
				{/each}
			</select>
			<p id="{credentialSelectId}-poll-hint" class="text-xs text-ink-faint">
				{m.git_form_poll_hint()}
			</p>
			{#if serverErrors.poll}
				<p class="text-xs font-medium text-danger-ink">{serverErrors.poll}</p>
			{/if}
		</div>
		<label class="flex items-start gap-3 text-sm">
			<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={autoDeploy} />
			<span>
				<span class="font-medium">{m.git_form_auto_deploy()}</span>
				<span class="block text-ink-muted">{m.git_form_auto_deploy_hint()}</span>
			</span>
		</label>
	</fieldset>
</form>
