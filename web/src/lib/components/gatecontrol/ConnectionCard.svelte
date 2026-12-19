<script lang="ts">
	import { secretField } from '#lib/autofill.ts';
	import { ExternalLink } from '@lucide/svelte';
	import GcBadge from './GcBadge.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { ago, dateText, shortInstallation } from '#lib/gatecontrol.ts';
	import type { GateControlConnection } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * "Verbindung zu GateControl" of a connected installation: URL, token (replace), public
	 * addresses, version, last sync and this installation; test, open, disconnect.
	 */
	let { conn, onchange }: { conn: GateControlConnection; onchange: () => void } = $props();
	const uid = $props.id();
	const canManage = $derived(session.can('proxy:manage'));

	let replacing = $state(false);
	let token = $state('');
	let busy = $state(false);
	let testResult = $state<{ ok: boolean; text: string } | undefined>();
	let confirmOpen = $state(false);
	let cleanup = $state(true);

	const lastSync = $derived.by(() => {
		const s = conn.lastSync;
		if (!s?.at) return m.gc_sync_never();
		if (s.error) return m.gc_sync_failed({ ago: ago(s.at), error: s.error });
		const diff = s.conflicts + s.errors;
		return m.gc_sync_state({
			ago: ago(s.at),
			routes: s.routes,
			diff:
				diff === 1
					? m.gc_sync_diff_one()
					: diff
						? m.gc_sync_diff({ count: diff })
						: m.gc_sync_no_diff()
		});
	});

	async function saveToken() {
		if (!token.trim() || busy) return;
		busy = true;
		try {
			await call(
				api.POST('/gatecontrol/connect', { body: { url: conn.url ?? '', token: token.trim() } })
			);
			toasts.success(m.gc_token_replaced());
			replacing = false;
			token = '';
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function test() {
		busy = true;
		testResult = undefined;
		try {
			const r = await call(api.POST('/gatecontrol/test', { body: {} }));
			testResult = r.ok
				? { ok: true, text: m.gc_test_ok({ ms: r.latencyMs }) }
				: { ok: false, text: r.error ?? m.gc_test_failed() };
			onchange();
		} catch (err) {
			testResult = { ok: false, text: errorMessage(err) };
		} finally {
			busy = false;
		}
	}

	async function disconnect() {
		busy = true;
		try {
			await call(api.DELETE('/gatecontrol', { params: { query: { cleanup } } }));
			toasts.success(m.gc_disconnected());
			confirmOpen = false;
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-t">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<span class="flex items-center gap-2.5">
			<h2 id="{uid}-t" class="font-display text-base font-bold">{m.gcb_connection()}</h2>
			<GcBadge label={m.gc_optional()} />
		</span>
		{#if conn.status === 'error'}
			<span class="pill bg-chip-error text-danger-ink">
				<span class="size-1.5 rounded-full bg-status-danger" aria-hidden="true"></span>
				{m.gc_conn_error()}
			</span>
		{:else}
			<span class="pill bg-chip-ok text-success-ink">
				<span class="size-1.5 rounded-full bg-dot-ok" aria-hidden="true"></span>
				{m.gc_conn_connected()}
			</span>
		{/if}
	</div>
	<div class="grid gap-3 sm:grid-cols-2">
		<label class="flex min-w-0 flex-col gap-1.5">
			<span class="text-xs font-semibold text-ink-muted">{m.gc_server_url()}</span>
			<input class="input h-10 font-mono text-[13px]" value={conn.url ?? ''} readonly />
		</label>
		<div class="flex min-w-0 flex-col gap-1.5">
			<label for="{uid}-token" class="text-xs font-semibold text-ink-muted">
				{m.gc_token()}
			</label>
			<span class="flex gap-1.5">
				{#if replacing}
					<input
						id="{uid}-token"
						class="input h-10 min-w-0 flex-1 font-mono text-[13px]"
						placeholder="gc_…"
						bind:value={token}
						{...secretField('gatecontrol-token')}
					/>
					<button
						type="button"
						class="btn btn-primary h-10"
						disabled={busy || !token.trim()}
						onclick={saveToken}
					>
						{m.common_save()}
					</button>
				{:else}
					<input
						id="{uid}-token"
						class="input h-10 min-w-0 flex-1"
						value="gc_••••••••••••••••••"
						readonly
						{...secretField('gatecontrol-token-stored')}
					/>
					{#if canManage}
						<button type="button" class="btn btn-neutral h-10" onclick={() => (replacing = true)}>
							{m.gc_token_replace()}
						</button>
					{/if}
				{/if}
			</span>
			<span class="text-xs text-ink-muted">
				{#if conn.token?.createdAt}
					{m.gc_token_scope()}
					<span class="font-mono">{conn.token.scope}</span>
					· {m.gc_token_created({ date: dateText(conn.token.createdAt) })}
				{:else if conn.token}
					{m.gc_token_scope()} <span class="font-mono">{conn.token.scope}</span>
				{:else}
					{m.gc_token_unknown()}
				{/if}
			</span>
		</div>
	</div>
	<dl
		class="grid grid-cols-[130px_minmax(0,1fr)] gap-x-3 gap-y-2 rounded-[10px] border border-line-soft bg-brand-light px-3.5 py-3 text-[13px] @main-lg:grid-cols-[130px_minmax(0,1fr)_130px_minmax(0,1fr)]"
	>
		<dt class="text-ink-muted">{m.gc_public_ip()}</dt>
		<dd class="font-mono text-xs">
			{[conn.publicIpv4, conn.publicIpv6].filter(Boolean).join(' · ') || '–'}
		</dd>
		<dt class="text-ink-muted">{m.gc_version()}</dt>
		<dd>
			{conn.gatecontrolVersion
				? m.gc_version_value({ version: conn.gatecontrolVersion, level: conn.apiLevel ?? 0 })
				: '–'}
		</dd>
		<dt class="text-ink-muted">{m.gc_last_sync()}</dt>
		<dd>{lastSync}</dd>
		<dt class="text-ink-muted">{m.gc_installation()}</dt>
		<dd class="font-mono text-xs break-all">
			{conn.installationName ?? ''} · {shortInstallation(conn.installationId)}
		</dd>
	</dl>
	{#if conn.status === 'error' && conn.error}
		<p class="text-[13px] text-danger-ink" role="alert">{conn.error}</p>
	{/if}
	{#if testResult}
		<p class="text-[13px] {testResult.ok ? 'text-success-ink' : 'text-danger-ink'}" role="status">
			{testResult.text}
		</p>
	{/if}
	<div class="flex flex-wrap gap-2">
		{#if canManage}
			<button
				type="button"
				class="btn btn-secondary h-9 text-[13px]"
				disabled={busy}
				onclick={test}
			>
				{m.gc_test()}
			</button>
		{/if}
		{#if conn.uiUrl}
			<a
				href={conn.uiUrl}
				target="_blank"
				rel="noopener noreferrer"
				class="btn btn-neutral h-9 text-[13px]"
			>
				{m.gc_open()}
				<ExternalLink class="size-[13px]" strokeWidth={2.2} aria-hidden="true" />
			</a>
		{/if}
		<span class="flex-1"></span>
		{#if canManage}
			<button
				type="button"
				class="btn btn-outline-danger h-9 text-[13px]"
				onclick={() => (confirmOpen = true)}
			>
				{m.gc_disconnect()}
			</button>
		{/if}
	</div>
</section>

<Modal bind:open={confirmOpen} title={m.gc_disconnect_title()} size="sm">
	<div class="flex flex-col gap-3 text-sm">
		<p class="text-ink-muted">{m.gc_disconnect_body()}</p>
		<label class="flex items-start gap-2">
			<input type="checkbox" class="mt-0.5" bind:checked={cleanup} />
			<span>
				<b class="font-semibold">{m.gc_disconnect_cleanup()}</b><br />
				<span class="text-xs text-ink-muted">{m.gc_disconnect_cleanup_hint()}</span>
			</span>
		</label>
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (confirmOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="button" class="btn btn-danger" disabled={busy} onclick={disconnect}>
			{m.gc_disconnect()}
		</button>
	{/snippet}
</Modal>

<style>
	.pill {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 4px 10px;
		border-radius: 999px;
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.04em;
		white-space: nowrap;
		text-transform: uppercase;
	}
	.btn-outline-danger {
		background: #fff;
		color: var(--color-danger-ink);
		border: 1px solid #f5b5b5;
		font-weight: 600;
	}
	.btn-outline-danger:hover {
		background: var(--color-chip-error);
	}
</style>
