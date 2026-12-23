<script lang="ts">
	import HelpButton from './HelpButton.svelte';
	import PageHelpButton from './PageHelpButton.svelte';
	import { CircleCheck, RefreshCw } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import CopyButton from './CopyButton.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage, type Enrollment, type Environment } from '#lib/api/client.ts';
	import { planLimit } from '#lib/cloud.svelte.ts';
	import { composeFromRun, highlightLine } from '#lib/agentcommand.ts';
	import { engineText } from '#lib/runtimes.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let {
		target,
		onchange,
		nameInput = $bindable(),
		runtime = 'docker',
		cloudHost = false,
		onconnected,
		onreset
	}: {
		/** A pending host to enroll; changing it issues a token for that host. */
		target?: Environment;
		/** Called whenever the host list may have changed. */
		onchange: () => void;
		/** The name field, so the page can focus it. */
		nameInput?: HTMLInputElement;
		/** Engine on the host; Podman gets a podman command with its socket. */
		runtime?: 'docker' | 'podman';
		/** Inside the dialog for a new cloud host: the command sets the whole server up. */
		cloudHost?: boolean;
		/** Called once the agent is connected. */
		onconnected?: (env: Environment) => void;
		/** Called instead of returning to the name step ("later" or "another host"). */
		onreset?: () => void;
	} = $props();

	type Step = 'name' | 'enroll' | 'done';

	let step = $state<Step>('name');
	let name = $state('');
	let env = $state<Environment | undefined>();
	let enrollment = $state<Enrollment | undefined>();
	let busy = $state(false);
	let failure = $state('');
	let now = $state(Date.now());
	let showCompose = $state(false);

	// Enroll a pending host chosen on its card.
	$effect(() => {
		const t = target;
		if (!t) return;
		untrack(() => {
			env = t;
			step = 'enroll';
			showCompose = false;
			void issueToken();
		});
	});

	const nameError = $derived(name.trim().length > 64 ? m.hosts_name_too_long() : undefined);

	async function create(e: SubmitEvent) {
		e.preventDefault();
		if (!name.trim() || nameError) return;
		busy = true;
		failure = '';
		try {
			env = await call(api.POST('/environments', { body: { name: name.trim() } }));
			onchange();
			step = 'enroll';
			showCompose = false;
			await issueToken();
		} catch (err) {
			if (!planLimit.handle(err)) failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function issueToken() {
		if (!env) return;
		const envId = env.id;
		busy = true;
		failure = '';
		try {
			enrollment = await call(
				api.POST('/environments/{envId}/enrollment', {
					params: { path: { envId }, query: { runtime } }
				})
			);
			now = Date.now();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	function reset() {
		step = 'name';
		name = '';
		env = undefined;
		enrollment = undefined;
		failure = '';
		showCompose = false;
		onreset?.();
	}

	const remaining = $derived(
		enrollment
			? Math.max(0, Math.floor((new Date(enrollment.expiresAt).getTime() - now) / 1000))
			: 0
	);
	const expired = $derived(!!enrollment && remaining <= 0);
	const countdown = $derived(
		`${Math.floor(remaining / 60)}:${String(remaining % 60).padStart(2, '0')}`
	);
	const command = $derived(
		(cloudHost ? enrollment?.cloudHostCommand : undefined) ?? enrollment?.command ?? ''
	);
	const compose = $derived(cloudHost ? undefined : composeFromRun(command));
	const shown = $derived(showCompose && compose ? compose.trimEnd() : command);

	// While waiting for the agent: tick the countdown and watch the host's status.
	const watchedId = $derived(env?.id);
	$effect(() => {
		const envId = watchedId;
		if (step !== 'enroll' || !envId) return;
		const tick = setInterval(() => (now = Date.now()), 1000);
		const poll = setInterval(async () => {
			if (document.visibilityState !== 'visible') return;
			try {
				const current = await call(
					api.GET('/environments/{envId}', { params: { path: { envId } } })
				);
				if (step !== 'enroll' || env?.id !== envId) return;
				env = current;
				if (current.status === 'online') {
					step = 'done';
					onchange();
					onconnected?.(current);
				}
			} catch {
				// Keep waiting; a transient error must not end the enrollment view.
			}
		}, 3000);
		return () => {
			clearInterval(tick);
			clearInterval(poll);
		};
	});
</script>

<section
	class="flex flex-col gap-3.5 {cloudHost ? '' : 'card p-5'}"
	aria-labelledby="host-enroll-title"
>
	<div class="flex flex-wrap items-center justify-between gap-2">
		<h2 id="host-enroll-title" class="font-display text-base font-bold">
			{step === 'name'
				? cloudHost
					? m.cloud_ch_new_name()
					: m.host_enroll_title()
				: step === 'enroll'
					? cloudHost
						? m.cloud_ch_new_run({ name: env?.name ?? '' })
						: m.hosts_enroll_title({ name: env?.name ?? '' })
					: m.hosts_enrolled_title({ name: env?.name ?? '' })}
		</h2>
		{#if !cloudHost}<PageHelpButton id="hosts.add" compact />{/if}
		{#if step === 'enroll' && enrollment}
			<span class="text-xs text-ink-muted" title={formatDateTime(enrollment.expiresAt)}>
				{#if expired}
					<span class="font-semibold text-danger-ink">{m.hosts_enroll_expired()}</span>
				{:else}
					{m.host_enroll_valid({ time: countdown })}
				{/if}
			</span>
		{/if}
	</div>

	{#if failure}
		<Notice kind="error" title={step === 'name' ? undefined : m.hosts_enroll_failed()}>
			{failure}
		</Notice>
	{/if}

	{#if step === 'done'}
		<div class="flex flex-wrap items-center gap-3 text-sm" role="status">
			<CircleCheck class="size-6 text-success-ink" aria-hidden="true" />
			<span class="font-semibold">{m.hosts_enrolled_text({ name: env?.name ?? '' })}</span>
			{#if env?.hostname || env?.dockerVersion}
				<span class="text-ink-muted">
					{[env.hostname, engineText(env)].filter(Boolean).join(' · ')}
				</span>
			{/if}
			<span class="flex-1"></span>
			<button type="button" class="btn btn-secondary btn-sm" onclick={reset}>
				{m.host_enroll_another()}
			</button>
		</div>
	{:else}
		<ol class="list-decimal pl-5 text-[13px] leading-[1.7]">
			<li class={step === 'name' ? 'font-semibold' : 'text-ink-muted'}>
				{cloudHost ? m.cloud_ch_new_step_name() : m.host_enroll_step_name()}
			</li>
			<li class={step === 'enroll' ? 'font-semibold' : ''}>
				{cloudHost ? m.cloud_ch_new_step_run() : m.host_enroll_step_run()}
			</li>
			<li>{cloudHost ? m.cloud_ch_new_step_add() : m.host_enroll_step_connect()}</li>
		</ol>

		{#if step === 'name'}
			<form class="flex flex-wrap items-end gap-2" onsubmit={create} novalidate>
				<label class="flex min-w-56 flex-1 flex-col gap-1.5">
					<span class="flex items-center gap-1.5 text-xs font-semibold text-ink-muted">
						{m.hosts_field_name()}
						<HelpButton id="hosts.add.name" label={m.hosts_field_name()} />
					</span>
					<input
						bind:this={nameInput}
						class="input"
						bind:value={name}
						maxlength={64}
						autocomplete="off"
						placeholder={cloudHost ? 'cloud-01' : m.host_enroll_name_placeholder()}
						aria-invalid={nameError ? 'true' : undefined}
						aria-describedby="host-enroll-hint"
					/>
				</label>
				<button
					type="submit"
					class="btn btn-primary"
					disabled={busy || !name.trim() || !!nameError}
				>
					{busy ? m.hosts_creating() : m.host_enroll_create()}
				</button>
			</form>
			<p id="host-enroll-hint" class="text-xs text-ink-muted">
				{nameError ?? m.hosts_field_name_hint()}
			</p>
		{:else if enrollment}
			<!-- Focusable so keyboard users can scroll long lines. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<pre
				class="on-dark overflow-x-auto rounded-[10px] bg-brand-anthracite px-4 py-3.5 font-mono text-[12.5px] leading-[1.7] text-[#e2e8f0] {expired
					? 'opacity-50'
					: ''}"
				aria-label={showCompose ? m.host_enroll_compose_label() : m.hosts_enroll_command()}
				tabindex="0"><span class="text-[#94a3b8]"
					>{showCompose
						? m.host_enroll_compose_comment()
						: cloudHost
							? m.cloud_ch_new_comment()
							: m.host_enroll_run_comment()}</span
				>{'\n'}{#each shown.split('\n') as line, i (i)}{#each highlightLine(line) as part, j (j)}{#if part.kind === 'url'}<span
								class="text-[#7dd3fc]">{part.text}</span
							>{:else if part.kind === 'secret'}<span class="text-[#5eead4]">{part.text}</span
							>{:else}{part.text}{/if}{/each}{'\n'}{/each}</pre>
			{#if cloudHost}
				<p class="text-xs text-ink-muted">{m.cloud_ch_new_hint()}</p>
			{/if}
			<p class="flex flex-wrap items-center gap-1.5 text-xs text-ink-muted">
				<HelpButton id="hosts.add.command" label={m.hosts_enroll_command()} />
				{m.host_enroll_fingerprint()}
				<code class="font-mono break-all">{enrollment.caFingerprint}</code>
			</p>
			<div class="flex flex-wrap items-center gap-2">
				<CopyButton
					text={showCompose && compose ? compose : command}
					label={m.host_enroll_copy()}
				/>
				{#if compose}
					<button
						type="button"
						class="btn btn-sm border border-line bg-white font-medium text-ink hover:bg-line-soft"
						aria-pressed={showCompose}
						onclick={() => (showCompose = !showCompose)}
					>
						{showCompose ? m.host_enroll_docker_run() : m.host_enroll_compose()}
					</button>
				{/if}
				<button
					type="button"
					class="btn btn-ghost btn-sm"
					disabled={busy}
					onclick={issueToken}
					title={m.hosts_enroll_new_token()}
				>
					<RefreshCw class="size-3.5" aria-hidden="true" />{m.host_enroll_new_token_short()}
				</button>
				<span class="flex-1"></span>
				{#if expired}
					<span class="text-[13px] text-danger-ink">{m.hosts_enroll_expired_hint()}</span>
				{:else}
					<span class="text-[13px] text-ink-muted">
						<Spinner label={m.host_enroll_waiting()} />
					</span>
				{/if}
			</div>
			<button
				type="button"
				class="self-start text-xs text-brand-blue hover:underline"
				onclick={reset}
			>
				{m.host_enroll_later()}
			</button>
		{:else if busy}
			<Spinner label={m.hosts_enroll_issuing()} />
		{/if}
	{/if}
</section>
