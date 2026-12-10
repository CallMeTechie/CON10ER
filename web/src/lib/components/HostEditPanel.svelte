<script lang="ts">
	import { X } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import Notice from './Notice.svelte';
	import PemField from './PemField.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type HostLabelSummary
	} from '#lib/api/client.ts';
	import { MAX_LABELS, envRuntime, runtimeLabel, validLabel } from '#lib/hostlabels.ts';
	import { formatDay, runtimeLine } from '#lib/runtimes.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		env,
		summary,
		onclose,
		onsaved
	}: {
		env: Environment;
		/** Locations and labels in use, for suggestions. */
		summary?: HostLabelSummary;
		onclose: () => void;
		onsaved: () => void;
	} = $props();

	const uid = $props.id();
	let name = $state('');
	let location = $state('');
	let labels = $state<string[]>([]);
	let draft = $state('');
	let busy = $state(false);
	let failure = $state('');
	let labelError = $state('');
	let locationOpen = $state(false);
	let locationActive = $state(0);
	// Direct connections (M20): address and certificates.
	let renewTls = $state(false);
	let tcpHost = $state('');
	let tcpPort = $state(2376);
	let tlsCa = $state('');
	let tlsCert = $state('');
	let tlsKey = $state('');
	let socketPath = $state('');

	// Start over when another host is opened.
	$effect(() => {
		const e = env;
		untrack(() => {
			name = e.name;
			location = e.location ?? '';
			labels = [...(e.labels ?? [])];
			draft = '';
			failure = '';
			labelError = '';
			locationOpen = false;
			renewTls = false;
			tlsCa = tlsCert = tlsKey = '';
			const ep = e.endpoint ?? '';
			const i = ep.lastIndexOf(':');
			tcpHost = e.kind === 'tcp' && i > 0 ? ep.slice(0, i).replace(/^\[|\]$/g, '') : '';
			tcpPort = e.kind === 'tcp' && i > 0 ? Number(ep.slice(i + 1)) || 2376 : 2376;
			socketPath = e.kind === 'socket' ? ep : '';
		});
	});

	const subtitle = $derived(
		env.kind === 'local'
			? m.host2_edit_subtitle_local({ name: env.name, runtime: runtimeLabel(envRuntime(env)) })
			: env.kind === 'agent'
				? m.host2_edit_subtitle_agent({
						name: env.name,
						runtime: runtimeLabel(envRuntime(env)),
						version: env.agentVersion ?? '–'
					})
				: `${env.name} · ${runtimeLine(env)}`
	);

	// All known locations while the field holds one of them, otherwise those that match.
	const locationOptions = $derived.by(() => {
		const q = location.trim().toLowerCase();
		const all = summary?.locations ?? [];
		const exact = all.some((l) => l.value.toLowerCase() === q);
		const hits = q && !exact ? all.filter((l) => l.value.toLowerCase().includes(q)) : all;
		return [...hits].sort((a, b) => a.value.localeCompare(b.value)).slice(0, 8);
	});

	function openLocations() {
		locationOpen = true;
		const i = locationOptions.findIndex(
			(l) => l.value.toLowerCase() === location.trim().toLowerCase()
		);
		locationActive = Math.max(0, i);
	}

	/** Known labels that continue what is being typed, e.g. "backup=" → "backup=täglich". */
	const suggestions = $derived.by(() => {
		const q = draft.trim().toLowerCase();
		if (!q) return [];
		return (summary?.labels ?? [])
			.map((l) => l.value)
			.filter((v) => v.toLowerCase().startsWith(q) && v.toLowerCase() !== q && !labels.includes(v))
			.slice(0, 6);
	});

	function addLabel(raw: string) {
		const v = raw.trim().replace(/,+$/, '');
		if (!v) return;
		if (!validLabel(v)) {
			labelError = m.host2_label_invalid({ label: v });
			return;
		}
		if (labels.some((l) => l.toLowerCase() === v.toLowerCase())) {
			draft = '';
			return;
		}
		if (labels.length >= MAX_LABELS) {
			labelError = m.host2_label_too_many({ max: MAX_LABELS });
			return;
		}
		labels = [...labels, v];
		draft = '';
		labelError = '';
	}

	function onLabelKey(e: KeyboardEvent) {
		if (e.key === 'Enter' || e.key === ',') {
			e.preventDefault();
			addLabel(draft);
		} else if (e.key === 'Backspace' && !draft && labels.length) {
			labels = labels.slice(0, -1);
		}
	}

	function onLocationKey(e: KeyboardEvent) {
		if (!locationOpen || !locationOptions.length) return;
		if (e.key === 'ArrowDown') {
			e.preventDefault();
			locationActive = (locationActive + 1) % locationOptions.length;
		} else if (e.key === 'ArrowUp') {
			e.preventDefault();
			locationActive = (locationActive - 1 + locationOptions.length) % locationOptions.length;
		} else if (e.key === 'Enter') {
			e.preventDefault();
			location = locationOptions[locationActive]?.value ?? location;
			locationOpen = false;
		} else if (e.key === 'Escape') {
			locationOpen = false;
		}
	}

	const nameError = $derived(
		!name.trim() ? m.host2_name_required() : name.trim().length > 64 ? m.hosts_name_too_long() : ''
	);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (draft.trim()) addLabel(draft);
		if (nameError || labelError) return;
		busy = true;
		failure = '';
		try {
			const body: {
				name?: string;
				location: string;
				labels: string[];
				host?: string;
				port?: number;
				tls?: { ca: string; cert: string; key: string };
				socket?: string;
			} = {
				location: location.trim(),
				labels
			};
			if (name.trim() !== env.name) body.name = name.trim();
			if (env.kind === 'tcp' && renewTls) {
				body.host = tcpHost.trim();
				body.port = Number(tcpPort) || 2376;
				if (tlsCa.trim() || tlsCert.trim() || tlsKey.trim())
					body.tls = { ca: tlsCa.trim(), cert: tlsCert.trim(), key: tlsKey.trim() };
			}
			if (env.kind === 'socket' && socketPath.trim() && socketPath.trim() !== env.endpoint)
				body.socket = socketPath.trim();
			await call(api.PATCH('/environments/{envId}', { params: { path: { envId: env.id } }, body }));
			toasts.success(m.host2_saved({ name: name.trim() }));
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const hostCount = (n: number) => (n === 1 ? m.host2_hosts_one() : m.host2_hosts({ count: n }));
</script>

<aside
	aria-labelledby="{uid}-title"
	class="flex flex-col overflow-hidden rounded-xl border border-line-strong bg-card shadow-[0_8px_24px_rgba(16,24,40,0.08)]"
>
	<div class="flex items-start justify-between gap-4 border-b border-line px-6 pt-[22px] pb-4">
		<div class="min-w-0">
			<h2 id="{uid}-title" class="font-display text-xl font-bold">{m.host2_edit_title()}</h2>
			<p class="mt-1.5 truncate text-[13px] text-ink-muted">{subtitle}</p>
		</div>
		<button
			type="button"
			class="grid size-[34px] shrink-0 place-items-center rounded-lg border border-line bg-card hover:bg-page"
			aria-label={m.common_close()}
			onclick={onclose}
		>
			<X class="size-4 text-ink-muted" aria-hidden="true" />
		</button>
	</div>
	<form class="flex flex-col" onsubmit={save} novalidate>
		<div class="flex flex-col gap-[18px] px-6 py-5">
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-name" class="text-xs font-semibold text-ink-muted">
					{m.host2_field_name()}
				</label>
				<input
					id="{uid}-name"
					class="input h-10"
					bind:value={name}
					maxlength={64}
					autocomplete="off"
					aria-invalid={!!nameError}
					aria-describedby="{uid}-name-hint"
				/>
				<span
					id="{uid}-name-hint"
					class="text-xs {nameError ? 'text-danger-ink' : 'text-ink-muted'}"
				>
					{nameError || m.host2_name_hint()}
				</span>
			</div>

			<div class="relative flex flex-col gap-1.5">
				<label for="{uid}-loc" class="text-xs font-semibold text-ink-muted">
					{m.host2_field_location()}
				</label>
				<input
					id="{uid}-loc"
					class="input h-10"
					bind:value={location}
					maxlength={100}
					autocomplete="off"
					role="combobox"
					aria-expanded={locationOpen && locationOptions.length > 0}
					aria-controls="{uid}-loc-list"
					aria-autocomplete="list"
					placeholder={m.host2_location_placeholder()}
					onfocus={openLocations}
					oninput={openLocations}
					onblur={() => setTimeout(() => (locationOpen = false), 150)}
					onkeydown={onLocationKey}
				/>
				{#if locationOpen && locationOptions.length}
					<div
						id="{uid}-loc-list"
						role="listbox"
						aria-label={m.host2_location_suggestions()}
						class="flex flex-col rounded-lg border border-line bg-card p-1 shadow-[0_8px_24px_rgba(16,24,40,0.12)]"
					>
						{#each locationOptions as opt, i (opt.value)}
							<div
								role="option"
								tabindex="-1"
								aria-selected={i === locationActive}
								class="flex cursor-pointer justify-between rounded-md px-2.5 py-2 text-[13px] {i ===
								locationActive
									? 'bg-select font-semibold'
									: 'hover:bg-page'}"
								onmousedown={(e) => {
									e.preventDefault();
									location = opt.value;
									locationOpen = false;
								}}
								onmouseenter={() => (locationActive = i)}
							>
								<span>{opt.value}</span>
								<span class="text-xs font-normal text-ink-muted">{hostCount(opt.count)}</span>
							</div>
						{/each}
					</div>
				{/if}
			</div>

			<div class="flex flex-col gap-2">
				<label for="{uid}-labels" class="text-xs font-semibold text-ink-muted">
					{m.host2_field_labels()}
				</label>
				<div
					class="flex min-h-[42px] flex-wrap items-center gap-1.5 rounded-lg border border-line-strong px-2 py-1.5 focus-within:border-brand-blue"
				>
					{#each labels as l (l)}
						<span
							class="inline-flex items-center gap-1.5 rounded-md px-2 py-1 font-mono text-xs {l.startsWith(
								'env='
							)
								? 'bg-select text-brand-blue'
								: 'bg-[#f1f3f7] text-[#344054]'}"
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
						class="min-w-20 flex-1 border-0 bg-transparent font-mono text-[13px] outline-none"
						bind:value={draft}
						autocomplete="off"
						aria-describedby="{uid}-labels-hint"
						onkeydown={onLabelKey}
						oninput={() => {
							labelError = '';
							if (draft.endsWith(',')) addLabel(draft);
						}}
					/>
				</div>
				{#if suggestions.length}
					<div
						class="flex flex-col gap-1.5 rounded-lg border border-line-soft bg-brand-light px-3 py-2.5"
					>
						<span class="text-xs text-ink-muted">
							{m.host2_suggestions_for()}
							<code class="font-mono text-ink">{draft.trim()}</code>
						</span>
						<div class="flex flex-wrap gap-1.5">
							{#each suggestions as s (s)}
								<button
									type="button"
									class="h-[26px] rounded-md border border-line-strong bg-card px-[9px] font-mono text-xs text-brand-blue hover:border-brand-blue"
									onclick={() => addLabel(s)}
								>
									{s}
								</button>
							{/each}
						</div>
					</div>
				{/if}
				<span
					id="{uid}-labels-hint"
					class="text-xs leading-normal {labelError ? 'text-danger-ink' : 'text-ink-muted'}"
				>
					{#if labelError}
						{labelError}
					{:else}
						<code class="font-mono">{m.host2_labels_hint_code()}</code>
						{m.host2_labels_hint_before()}
						<code class="font-mono">- _ .</code>{m.host2_labels_hint_after({ max: MAX_LABELS })}
					{/if}
				</span>
			</div>

			{#if env.kind === 'tcp'}
				<div class="flex flex-col gap-3 rounded-lg border border-line p-3">
					<div class="flex items-start justify-between gap-2 text-xs leading-[1.6] text-ink-muted">
						<span>
							<b class="text-[13px] text-ink">{m.rt_edit_connection()}</b><br />
							<code class="font-mono">{env.endpoint}</code>
							{#if env.certificateExpiresAt}
								· {m.rt_tcp_valid_until({ date: formatDay(env.certificateExpiresAt) })}
							{/if}
						</span>
						<button
							type="button"
							class="shrink-0 text-xs font-semibold text-brand-blue hover:underline"
							aria-expanded={renewTls}
							onclick={() => (renewTls = !renewTls)}
						>
							{renewTls ? m.common_cancel() : m.rt_edit_change()}
						</button>
					</div>
					{#if renewTls}
						<div class="grid grid-cols-[minmax(0,1fr)_96px] gap-2">
							<input
								class="input h-10 font-mono text-[13px]"
								bind:value={tcpHost}
								aria-label={m.rt_tcp_host()}
							/>
							<input
								class="input h-10 font-mono text-[13px]"
								type="number"
								min="1"
								max="65535"
								bind:value={tcpPort}
								aria-label={m.rt_tcp_port()}
							/>
						</div>
						<p class="text-xs text-ink-muted">{m.rt_edit_tls_hint()}</p>
						<PemField bind:value={tlsCa} label={m.rt_tcp_ca()} />
						<PemField bind:value={tlsCert} label={m.rt_tcp_cert()} />
						<PemField
							bind:value={tlsKey}
							label={m.rt_tcp_key()}
							placeholder="-----BEGIN PRIVATE KEY-----"
							secret
						/>
					{/if}
				</div>
			{:else if env.kind === 'socket'}
				<div class="flex flex-col gap-1.5">
					<label for="{uid}-sock" class="text-xs font-semibold text-ink-muted">
						{m.rt_socket_path()}
					</label>
					<input
						id="{uid}-sock"
						class="input h-10 font-mono text-[13px]"
						bind:value={socketPath}
						autocomplete="off"
						spellcheck="false"
					/>
				</div>
			{/if}

			<div
				class="flex flex-col gap-1.5 rounded-lg border border-line p-3 text-xs leading-[1.6] text-ink-muted"
			>
				<b class="text-[13px] text-ink">{m.host2_where_title()}</b>
				<span>{m.host2_where_text()}</span>
			</div>
		</div>
		<div class="flex justify-end gap-2 border-t border-line bg-brand-light px-6 py-4">
			<button type="button" class="btn btn-ghost h-10" onclick={onclose}>
				{m.common_cancel()}
			</button>
			<button type="submit" class="btn btn-primary h-10" disabled={busy}>{m.common_save()}</button>
		</div>
	</form>
</aside>
