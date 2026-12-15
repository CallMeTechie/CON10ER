<script lang="ts">
	import { ExternalLink } from '@lucide/svelte';
	import GatewayChecks from './GatewayChecks.svelte';
	import ModeChip from './ModeChip.svelte';
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { ago, gatewayStatus, modeDetail, type GatewayDetail } from '#lib/gatecontrol.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/** Details of the gateway of one host: state, connection test, change mode, remove. */
	let {
		open = $bindable(false),
		envId,
		gcHost,
		extended,
		onchange
	}: {
		open?: boolean;
		envId: string;
		gcHost: string;
		extended: boolean;
		onchange: () => void;
	} = $props();

	let detail = $state<GatewayDetail | undefined>();
	let error = $state('');
	let busy = $state(false);
	let confirmRemove = $state(false);
	const canManage = $derived(!!envId && session.canEnv('proxy:manage', envId));

	$effect(() => {
		if (!open || !envId) return;
		detail = undefined;
		error = '';
		confirmRemove = false;
		call(api.GET('/environments/{envId}/gateway', { params: { path: { envId } } }))
			.then((d) => (detail = d))
			.catch((err) => (error = errorMessage(err)));
	});

	async function test() {
		busy = true;
		try {
			detail = await call(
				api.POST('/environments/{envId}/gateway/check', { params: { path: { envId } } })
			);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function remove() {
		busy = true;
		try {
			await call(api.DELETE('/environments/{envId}/gateway', { params: { path: { envId } } }));
			toasts.success(m.gc_gw_removed({ host: detail?.gateway.environmentName ?? '' }));
			open = false;
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.gc_gw_details_title({ host: detail?.gateway.environmentName ?? '' })}
	size="form"
>
	{#if error}
		<p class="text-sm text-danger-ink" role="alert">{error}</p>
	{:else if !detail}
		<Spinner label={m.common_loading()} />
	{:else}
		{@const g = detail.gateway}
		{@const st = gatewayStatus(g)}
		<div class="flex flex-col gap-4">
			<dl class="grid grid-cols-[140px_minmax(0,1fr)] gap-x-3 gap-y-2 text-[13px]">
				<dt class="text-ink-muted">{m.gcb_col_mode()}</dt>
				<dd class="flex flex-wrap items-center gap-2"><ModeChip mode={g.mode} />{modeDetail(g)}</dd>
				<dt class="text-ink-muted">{m.gcb_col_state()}</dt>
				<dd>
					<DotLabel
						tone={st.tone}
						label={st.label}
						detail={g.state === 'error' ? g.message : undefined}
					/>
				</dd>
				<dt class="text-ink-muted">{m.gc_col_version()}</dt>
				<dd class="font-mono text-xs">
					{g.version ?? '–'}{g.updating && g.targetVersion ? ` → ${g.targetVersion}` : ''}
				</dd>
				<dt class="text-ink-muted">{m.gc_col_heartbeat()}</dt>
				<dd>{ago(g.lastSeen)}</dd>
				{#if g.mode === 'direct'}
					<dt class="text-ink-muted">{m.gc_endpoint()}</dt>
					<dd class="font-mono text-xs">{g.endpointHost}:{g.endpointPort}</dd>
				{/if}
				<dt class="text-ink-muted">{m.gcb_col_routes()}</dt>
				<dd>
					{g.routes}
					{#if g.requestsPerMinute !== undefined}
						· {m.gc_rpm({ n: Math.round(g.requestsPerMinute) })}
					{:else}
						· {m.gc_rpm_unknown()}
					{/if}
				</dd>
			</dl>
			<GatewayChecks {detail} gcUrl={gcHost} {extended} />
			{#if detail.firewall.length}
				<div class="flex flex-col gap-1.5">
					<b class="text-[13px]">{m.gc_fw_title({ port: g.endpointPort ?? 8443 })}</b>
					<pre
						class="overflow-x-auto rounded-lg bg-term-bar px-3 py-2 font-mono text-xs leading-relaxed text-term-ink">{detail.firewall.join(
							'\n'
						)}</pre>
				</div>
			{/if}
			{#if confirmRemove}
				<div
					class="flex flex-col gap-2 rounded-lg border border-[#f5b5b5] bg-chip-error px-3.5 py-3 text-[13px]"
				>
					<b class="text-danger-ink">{m.gc_gw_remove_title({ host: g.environmentName })}</b>
					<span>{m.gc_gw_remove_body()}</span>
					<span class="flex gap-2">
						<button type="button" class="btn btn-danger btn-sm" disabled={busy} onclick={remove}>
							{m.gc_gw_remove()}
						</button>
						<button
							type="button"
							class="btn btn-ghost btn-sm"
							onclick={() => (confirmRemove = false)}
						>
							{m.common_cancel()}
						</button>
					</span>
				</div>
			{/if}
		</div>
	{/if}
	{#snippet footer()}
		{#if detail}
			{#if canManage && !confirmRemove}
				<button
					type="button"
					class="btn btn-ghost mr-auto text-danger-ink"
					onclick={() => (confirmRemove = true)}
				>
					{m.gc_gw_remove()}
				</button>
			{/if}
			{#if detail.gatecontrolUiUrl}
				<a
					href={detail.gatecontrolUiUrl}
					target="_blank"
					rel="noopener noreferrer"
					class="btn btn-neutral"
				>
					{m.gc_open()}<ExternalLink class="size-[13px]" aria-hidden="true" />
				</a>
			{/if}
			{#if canManage}
				<a
					href="/domains/gatecontrol/gateway?env={encodeURIComponent(envId)}&step=2"
					class="btn btn-neutral"
				>
					{m.gc_gw_change_mode()}
				</a>
			{/if}
			<button type="button" class="btn btn-primary" disabled={busy} onclick={test}>
				{m.gc_retest()}
			</button>
		{/if}
	{/snippet}
</Modal>
