<script lang="ts">
	import { IGNORE_MANAGERS } from '#lib/autofill.ts';
	import { Plus, Trash2 } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import StatusChip from './StatusChip.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		CHANNEL_FIELDS,
		CHANNEL_KINDS,
		NOTIFY_SEVERITIES,
		channelKindLabel,
		notifySeverityLabel,
		type ChannelKind,
		type FieldDef,
		type NotificationChannel
	} from '#lib/notify.ts';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		channel,
		onsaved
	}: {
		open?: boolean;
		/** Channel to edit; undefined creates a new one. */
		channel?: NotificationChannel;
		onsaved: (c: NotificationChannel) => void;
	} = $props();

	const uid = $props.id();

	type SecretMode = 'keep' | 'replace' | 'clear';

	let name = $state('');
	let kind = $state<ChannelKind>('webhook');
	let enabled = $state(true);
	let values = $state<Record<string, string>>({});
	let headers = $state<{ key: string; value: string }[]>([]);
	let priorities = $state<Record<string, string>>({});
	let secretMode = $state<Record<string, SecretMode>>({});
	let busy = $state(false);
	let failure = $state('');
	// E-mail channels can send through the server's e-mail delivery (0.4.3):
	// then only the recipients are asked.
	let useSystem = $state(false);
	let mailAvailable = $state<boolean | undefined>();
	// Only platform administrators may let a channel use the server's SMTP
	// account; a channel that already does keeps it.
	const mayUseSystem = $derived(isPlatformAdmin());
	const usedBefore = $derived(
		channel?.kind === 'email' && (channel.config as Record<string, unknown>).useSystemMail === true
	);

	const fields = $derived(
		kind === 'email' && useSystem
			? CHANNEL_FIELDS.email.filter((f) => f.key === 'to')
			: CHANNEL_FIELDS[kind]
	);
	const isSet = (key: string) => !!channel?.secretFields[key];

	function reset(k: ChannelKind, c: NotificationChannel | undefined) {
		const cfg = (c?.config ?? {}) as Record<string, unknown>;
		const v: Record<string, string> = {};
		const modes: Record<string, SecretMode> = {};
		let hdrs: { key: string; value: string }[] = [];
		let prio: Record<string, string> = {};
		for (const f of CHANNEL_FIELDS[k]) {
			const raw = cfg[f.key];
			if (f.secret) {
				modes[f.key] = c?.secretFields[f.key] ? 'keep' : 'replace';
				v[f.key] = '';
			} else if (f.type === 'list') {
				v[f.key] = Array.isArray(raw) ? raw.map(String).join('\n') : '';
			} else if (f.type === 'headers') {
				hdrs =
					raw && typeof raw === 'object'
						? Object.entries(raw as Record<string, unknown>).map(([key, value]) => ({
								key,
								value: String(value)
							}))
						: [];
			} else if (f.type === 'priorities') {
				prio =
					raw && typeof raw === 'object'
						? Object.fromEntries(
								Object.entries(raw as Record<string, unknown>).map(([s, n]) => [s, String(n)])
							)
						: {};
			} else if (f.type === 'select') {
				v[f.key] = typeof raw === 'string' && raw ? raw : (f.options?.[0]?.value ?? '');
			} else {
				v[f.key] = raw == null ? '' : String(raw);
			}
		}
		useSystem =
			k === 'email' &&
			(c ? cfg.useSystemMail === true : mailAvailable === true && isPlatformAdmin());
		values = v;
		secretMode = modes;
		headers = hdrs;
		priorities = prio;
	}

	async function loadMailAvailable() {
		try {
			const p = await call(api.GET('/auth/me/profile'));
			mailAvailable = p.mailAvailable;
			if (!channel && kind === 'email' && mailAvailable && isPlatformAdmin()) useSystem = true;
		} catch {
			mailAvailable = false;
		}
	}

	$effect(() => {
		if (!open) return;
		untrack(() => {
			if (mailAvailable === undefined) void loadMailAvailable();
			failure = '';
			name = channel?.name ?? '';
			kind = channel?.kind ?? 'webhook';
			enabled = channel?.enabled ?? true;
			reset(kind, channel);
		});
	});

	function pickKind(k: ChannelKind) {
		kind = k;
		reset(k, undefined);
	}

	function fieldError(f: FieldDef): string | undefined {
		const v = (values[f.key] ?? '').trim();
		if (f.secret) {
			return f.required && secretMode[f.key] === 'replace' && !v ? m.notify_required() : undefined;
		}
		if (f.required && !v) return m.notify_required();
		if (v && f.type === 'url' && !/^https?:\/\/\S+$/i.test(v)) return m.notify_invalid_url();
		if (v && f.type === 'number') {
			const n = Number(v);
			if (!Number.isInteger(n) || n < 1 || n > 65535) return m.notify_invalid_port();
		}
		return undefined;
	}

	const errors = $derived(
		Object.fromEntries(fields.map((f) => [f.key, fieldError(f)])) as Record<
			string,
			string | undefined
		>
	);
	const prioError = $derived.by(() => {
		const f = fields.find((x) => x.type === 'priorities');
		if (!f) return undefined;
		for (const s of NOTIFY_SEVERITIES) {
			const v = (priorities[s] ?? '').trim();
			if (!v) continue;
			const n = Number(v);
			if (!Number.isInteger(n) || n < (f.min ?? 0) || n > (f.max ?? 10))
				return m.notify_priority_range({ min: f.min ?? 0, max: f.max ?? 10 });
		}
		return undefined;
	});
	const ready = $derived(
		!!name.trim() &&
			name.trim().length <= 100 &&
			Object.values(errors).every((e) => !e) &&
			!prioError &&
			!busy
	);

	function buildConfig(): { config: Record<string, unknown>; clear: string[] } {
		const config: Record<string, unknown> = {};
		const clear: string[] = [];
		if (kind === 'email' && useSystem) {
			config.useSystemMail = true;
			if (isSet('password')) clear.push('password');
		}
		for (const f of fields) {
			const v = (values[f.key] ?? '').trim();
			if (f.secret) {
				const mode = secretMode[f.key];
				if (mode === 'replace' && v) config[f.key] = v;
				if (mode === 'clear' && channel) clear.push(f.key);
				continue;
			}
			switch (f.type) {
				case 'list': {
					const list = v
						.split(/[\n,]/)
						.map((x) => x.trim())
						.filter(Boolean);
					if (list.length) config[f.key] = list;
					break;
				}
				case 'headers': {
					const h = Object.fromEntries(
						headers.filter((x) => x.key.trim()).map((x) => [x.key.trim(), x.value])
					);
					if (Object.keys(h).length) config[f.key] = h;
					break;
				}
				case 'priorities': {
					const p = Object.fromEntries(
						NOTIFY_SEVERITIES.filter((s) => (priorities[s] ?? '').trim()).map((s) => [
							s,
							Number(priorities[s])
						])
					);
					if (Object.keys(p).length) config[f.key] = p;
					break;
				}
				case 'number':
					if (v) config[f.key] = Number(v);
					break;
				default:
					if (v) config[f.key] = v;
			}
		}
		return { config, clear };
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!ready) return;
		busy = true;
		failure = '';
		const { config, clear } = buildConfig();
		try {
			const saved = channel
				? await call(
						api.PUT('/notification-channels/{channelId}', {
							params: { path: { channelId: channel.id } },
							body: {
								name: name.trim(),
								kind,
								config,
								enabled,
								clearSecrets: clear.length ? clear : undefined
							}
						})
					)
				: await call(
						api.POST('/notification-channels', {
							body: { name: name.trim(), kind, config, enabled }
						})
					);
			open = false;
			onsaved(saved);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={channel
		? m.notify_channel_edit_title({ name: channel.name })
		: m.notify_channel_new_title()}
	description={m.notify_channel_description()}
	size="lg"
>
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div class="grid gap-4 sm:grid-cols-2">
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-name" class="text-sm font-medium">{m.col_name()}</label>
				<input
					id="{uid}-name"
					class="input"
					bind:value={name}
					maxlength={100}
					autocomplete="off"
					{...IGNORE_MANAGERS}
					required
					disabled={busy}
				/>
			</div>
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-kind" class="text-sm font-medium">{m.notify_col_kind()}</label>
				<select
					id="{uid}-kind"
					class="input"
					value={kind}
					disabled={busy || !!channel}
					onchange={(e) => pickKind(e.currentTarget.value as ChannelKind)}
				>
					{#each CHANNEL_KINDS as k (k)}
						<option value={k}>{channelKindLabel(k)}</option>
					{/each}
				</select>
			</div>
		</div>

		{#if kind === 'email'}
			<label class="flex items-start gap-3 rounded-lg border border-line-soft p-3 text-sm">
				<input
					type="checkbox"
					class="mt-0.5 size-4 accent-brand-blue"
					bind:checked={useSystem}
					disabled={busy || (!useSystem && (!mailAvailable || !(mayUseSystem || usedBefore)))}
				/>
				<span>
					<span class="font-medium">{m.mail_channel_use_system()}</span>
					<span class="block text-ink-muted">
						{!useSystem && !mayUseSystem && !usedBefore
							? m.mail_channel_use_system_platform_only()
							: mailAvailable === false && !useSystem
								? m.mail_channel_use_system_off()
								: m.mail_channel_use_system_hint()}
					</span>
					{#if mailAvailable === false && useSystem}
						<span class="mt-1 block text-xs font-medium text-warning-ink">
							{m.mail_channel_use_system_missing()}
						</span>
					{/if}
				</span>
			</label>
		{/if}

		{#each fields as f (f.key)}
			{@const err = errors[f.key]}
			{@const id = `${uid}-f-${f.key}`}
			{#if f.type === 'headers'}
				<fieldset class="flex flex-col gap-2">
					<legend class="text-sm font-medium">{f.label()}</legend>
					{#if f.hint}<p class="text-xs text-ink-faint">{f.hint()}</p>{/if}
					{#each headers as _, i (i)}
						<div class="flex items-center gap-2">
							<input
								class="input font-mono text-[13px]"
								placeholder="X-Header"
								aria-label={m.notify_header_name({ index: i + 1 })}
								bind:value={headers[i]!.key}
								disabled={busy}
							/>
							<input
								class="input font-mono text-[13px]"
								aria-label={m.notify_header_value({ index: i + 1 })}
								bind:value={headers[i]!.value}
								disabled={busy}
							/>
							<button
								type="button"
								class="btn-ghost grid size-8 shrink-0 place-items-center rounded-md text-danger-ink"
								aria-label={m.notify_header_remove({ index: i + 1 })}
								onclick={() => (headers = headers.filter((__, j) => j !== i))}
							>
								<Trash2 class="size-4" aria-hidden="true" />
							</button>
						</div>
					{/each}
					<div>
						<button
							type="button"
							class="btn btn-secondary btn-sm"
							disabled={busy}
							onclick={() => (headers = [...headers, { key: '', value: '' }])}
						>
							<Plus class="size-3.5" aria-hidden="true" />{m.notify_header_add()}
						</button>
					</div>
				</fieldset>
			{:else if f.type === 'priorities'}
				<fieldset class="flex flex-col gap-2">
					<legend class="text-sm font-medium">{f.label()}</legend>
					<p class="text-xs text-ink-faint">
						{m.notify_f_priorities_hint({ min: f.min ?? 0, max: f.max ?? 10 })}
					</p>
					<div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
						{#each NOTIFY_SEVERITIES as s (s)}
							<label class="flex flex-col gap-1 text-xs">
								<span class="font-medium">{notifySeverityLabel(s)}</span>
								<input
									class="input"
									type="number"
									min={f.min}
									max={f.max}
									value={priorities[s] ?? ''}
									oninput={(e) => (priorities = { ...priorities, [s]: e.currentTarget.value })}
									disabled={busy}
								/>
							</label>
						{/each}
					</div>
					{#if prioError}<p class="text-xs font-medium text-danger-ink">{prioError}</p>{/if}
				</fieldset>
			{:else}
				<div class="flex flex-col gap-1.5">
					<label for={id} class="flex items-center gap-2 text-sm font-medium">
						{f.label()}{#if !f.required}<span class="font-normal text-ink-faint">
								({m.notify_optional()})
							</span>{/if}
						{#if f.secret && channel && isSet(f.key)}
							<StatusChip
								small
								tone={secretMode[f.key] === 'clear' ? 'warn' : 'ok'}
								label={secretMode[f.key] === 'clear'
									? m.notify_secret_cleared()
									: m.notify_secret_set()}
							/>
						{/if}
					</label>
					{#if f.secret && channel && isSet(f.key) && secretMode[f.key] !== 'replace'}
						<div class="flex flex-wrap items-center gap-2" {id}>
							<span class="text-sm text-ink-muted">
								{secretMode[f.key] === 'clear'
									? m.notify_secret_will_clear()
									: m.notify_secret_kept()}
							</span>
							<button
								type="button"
								class="btn btn-secondary btn-sm"
								disabled={busy}
								onclick={() => (secretMode = { ...secretMode, [f.key]: 'replace' })}
							>
								{m.notify_secret_replace()}<span class="sr-only">: {f.label()}</span>
							</button>
							{#if !f.required}
								{#if secretMode[f.key] === 'clear'}
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										onclick={() => (secretMode = { ...secretMode, [f.key]: 'keep' })}
									>
										{m.notify_secret_keep()}<span class="sr-only">: {f.label()}</span>
									</button>
								{:else}
									<button
										type="button"
										class="btn btn-ghost btn-sm text-danger-ink"
										disabled={busy}
										onclick={() => (secretMode = { ...secretMode, [f.key]: 'clear' })}
									>
										{m.notify_secret_clear()}<span class="sr-only">: {f.label()}</span>
									</button>
								{/if}
							{/if}
						</div>
					{:else if f.type === 'select'}
						<select {id} class="input" bind:value={values[f.key]} disabled={busy}>
							{#each f.options ?? [] as o (o.value)}
								<option value={o.value}>{o.label()}</option>
							{/each}
						</select>
					{:else if f.type === 'list'}
						<textarea
							{id}
							class="input min-h-20 font-mono text-[13px]"
							bind:value={values[f.key]}
							disabled={busy}
							aria-invalid={err ? 'true' : undefined}
							aria-describedby={f.hint ? `${id}-hint` : undefined}></textarea>
					{:else}
						<div class="flex items-center gap-2">
							<input
								{id}
								class="input {f.secret || f.type === 'url' ? 'font-mono text-[13px]' : ''}"
								type={f.secret ? 'password' : f.type === 'number' ? 'number' : 'text'}
								inputmode={f.type === 'url' ? 'url' : undefined}
								autocomplete={f.secret ? 'new-password' : 'off'}
								name="notify-{f.key}"
								{...IGNORE_MANAGERS}
								placeholder={f.placeholder}
								bind:value={values[f.key]}
								disabled={busy}
								aria-invalid={err ? 'true' : undefined}
								aria-describedby={[f.hint ? `${id}-hint` : '', err ? `${id}-err` : '']
									.join(' ')
									.trim() || undefined}
							/>
							{#if f.secret && channel && isSet(f.key)}
								<button
									type="button"
									class="btn btn-ghost btn-sm"
									onclick={() => {
										secretMode = { ...secretMode, [f.key]: 'keep' };
										values = { ...values, [f.key]: '' };
									}}
								>
									{m.common_cancel()}<span class="sr-only">: {f.label()}</span>
								</button>
							{/if}
						</div>
					{/if}
					{#if f.hint}<p id="{id}-hint" class="text-xs text-ink-faint">{f.hint()}</p>{/if}
					{#if err && (values[f.key] ?? '') !== ''}
						<p id="{id}-err" class="text-xs font-medium text-danger-ink">{err}</p>
					{/if}
				</div>
			{/if}
		{/each}

		<label class="flex items-start gap-3 text-sm">
			<input
				type="checkbox"
				class="mt-0.5 size-4 accent-brand-blue"
				bind:checked={enabled}
				disabled={busy}
			/>
			<span>
				<span class="font-medium">{m.notify_enabled()}</span>
				<span class="block text-ink-muted">{m.notify_enabled_hint()}</span>
			</span>
		</label>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={!ready}>
			{channel ? m.common_save() : m.notify_channel_create()}
		</button>
	{/snippet}
</Modal>
