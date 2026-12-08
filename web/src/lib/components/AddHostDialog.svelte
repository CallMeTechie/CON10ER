<script lang="ts">
	import { CircleCheck, RefreshCw } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage, type Enrollment, type Environment } from '#lib/api/client.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		env: initial,
		onchange
	}: {
		open?: boolean;
		/** A pending host to enroll; undefined starts by creating a new host. */
		env?: Environment;
		/** Called whenever the host list may have changed. */
		onchange: () => void;
	} = $props();

	type Step = 'name' | 'enroll' | 'done';

	let step = $state<Step>('name');
	let name = $state('');
	let env = $state<Environment | undefined>();
	let enrollment = $state<Enrollment | undefined>();
	let busy = $state(false);
	let failure = $state('');
	let now = $state(Date.now());
	let changed = false;

	// Reset whenever the dialog opens.
	$effect(() => {
		if (!open) return;
		const target = initial;
		untrack(() => {
			name = '';
			failure = '';
			enrollment = undefined;
			changed = false;
			env = target;
			step = target ? 'enroll' : 'name';
			if (target) void issueToken();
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
			changed = true;
			step = 'enroll';
			await issueToken();
		} catch (err) {
			failure = errorMessage(err);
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
				api.POST('/environments/{envId}/enrollment', { params: { path: { envId } } })
			);
			now = Date.now();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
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

	// While waiting for the agent: tick the countdown and watch the host's status.
	const watchedId = $derived(env?.id);
	$effect(() => {
		const envId = watchedId;
		if (!open || step !== 'enroll' || !envId) return;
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
					changed = true;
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

	function onclose() {
		if (changed) onchange();
	}
</script>

<Modal
	bind:open
	title={step === 'name'
		? m.hosts_add_title()
		: step === 'enroll'
			? m.hosts_enroll_title({ name: env?.name ?? '' })
			: m.hosts_enrolled_title({ name: env?.name ?? '' })}
	size="lg"
	{onclose}
>
	{#if step === 'name'}
		<form id="add-host-form" class="flex flex-col gap-4" onsubmit={create} novalidate>
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<p class="text-sm text-ink-muted">{m.hosts_add_intro()}</p>
			<Field
				label={m.hosts_field_name()}
				hint={m.hosts_field_name_hint()}
				error={nameError}
				bind:value={name}
				maxlength={64}
				autocomplete="off"
				required
			/>
		</form>
	{:else if step === 'enroll'}
		<div class="flex flex-col gap-4">
			{#if failure}
				<Notice kind="error" title={m.hosts_enroll_failed()}>{failure}</Notice>
			{/if}
			<p class="text-sm text-ink-muted">{m.hosts_enroll_intro()}</p>
			{#if enrollment}
				<div class="flex flex-col gap-2">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<h3 class="text-sm font-semibold" id="enroll-cmd-label">{m.hosts_enroll_command()}</h3>
						<CopyButton text={enrollment.command} label={m.hosts_enroll_copy()} />
					</div>
					<!-- Focusable so keyboard users can scroll long lines. -->
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<pre
						class="on-dark overflow-x-auto rounded-lg bg-term p-4 font-mono text-[12.5px] leading-relaxed text-term-ink {expired
							? 'opacity-50'
							: ''}"
						aria-labelledby="enroll-cmd-label"
						tabindex="0">{enrollment.command}</pre>
				</div>
				<dl class="grid gap-3 text-sm sm:grid-cols-2">
					<div class="sm:col-span-2">
						<dt class="label-caps">{m.hosts_enroll_fingerprint()}</dt>
						<dd class="mt-1 flex items-start gap-2">
							<code class="min-w-0 flex-1 font-mono text-xs break-all">
								{enrollment.caFingerprint}
							</code>
							<CopyButton
								text={enrollment.caFingerprint}
								label={m.copy_label()}
								class="btn btn-ghost btn-sm shrink-0"
							/>
						</dd>
					</div>
					<div>
						<dt class="label-caps">{m.hosts_enroll_server()}</dt>
						<dd class="mt-1 font-mono text-xs break-all">{enrollment.serverUrl}</dd>
					</div>
					<div>
						<dt class="label-caps">{m.hosts_enroll_expires()}</dt>
						<dd class="mt-1">
							{#if expired}
								<span class="font-semibold text-danger-ink">{m.hosts_enroll_expired()}</span>
							{:else}
								<span class="font-mono tabular-nums" title={formatDateTime(enrollment.expiresAt)}>
									{m.hosts_enroll_expires_in({ time: countdown })}
								</span>
							{/if}
						</dd>
					</div>
				</dl>
				{#if expired}
					<Notice kind="warning">{m.hosts_enroll_expired_hint()}</Notice>
				{/if}
				<p class="text-xs text-ink-faint">{m.hosts_enroll_fingerprint_hint()}</p>
				<div
					class="flex items-center gap-2 rounded-lg border border-line bg-page px-4 py-3 text-sm"
				>
					<Spinner label={m.hosts_enroll_waiting()} />
				</div>
			{:else if busy}
				<Spinner label={m.hosts_enroll_issuing()} />
			{/if}
		</div>
	{:else}
		<div class="flex flex-col items-center gap-3 py-4 text-center" role="status">
			<CircleCheck class="size-10 text-success-ink" aria-hidden="true" />
			<p class="font-semibold">{m.hosts_enrolled_text({ name: env?.name ?? '' })}</p>
			{#if env?.hostname || env?.dockerVersion}
				<p class="text-sm text-ink-muted">
					{[env.hostname, env.dockerVersion ? `Docker ${env.dockerVersion}` : '']
						.filter(Boolean)
						.join(' · ')}
				</p>
			{/if}
		</div>
	{/if}

	{#snippet footer()}
		{#if step === 'name'}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			<button
				type="submit"
				form="add-host-form"
				class="btn btn-primary"
				disabled={busy || !name.trim() || !!nameError}
			>
				{busy ? m.hosts_creating() : m.hosts_add_submit()}
			</button>
		{:else if step === 'enroll'}
			<button type="button" class="btn btn-secondary" disabled={busy} onclick={issueToken}>
				<RefreshCw class="size-4" aria-hidden="true" />
				{m.hosts_enroll_new_token()}
			</button>
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.hosts_enroll_later()}
			</button>
		{:else}
			{#if env}
				<a href="/containers?env={encodeURIComponent(env.id)}" class="btn btn-secondary">
					{m.env_show_containers()}
				</a>
			{/if}
			<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
				{m.common_done()}
			</button>
		{/if}
	{/snippet}
</Modal>
