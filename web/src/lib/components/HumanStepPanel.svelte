<script lang="ts">
	import { ExternalLink } from '@lucide/svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { BackupHostKeyScan as HostKeyScan } from '#lib/backups.ts';
	import type { ApprovalRequest, PlanStep } from '#lib/approvals.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import { recordView, type DomainDnsRecord } from '#lib/stack-domains.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	let {
		approvalId,
		step,
		number,
		onupdated
	}: {
		approvalId: string;
		step: PlanStep;
		/** Position of the step in this request (1-based). */
		number: number;
		onupdated?: (a: ApprovalRequest) => void;
	} = $props();

	const h = $derived(step.human);
	const waiting = $derived(step.status === 'waiting');
	const mine = $derived(waiting && !!h?.canComplete);

	let busy = $state(false);
	let error = $state('');
	let scan = $state<HostKeyScan | undefined>();
	let confirmed = $state(false);
	let secret = $state('');
	let reveal = $state(false);
	const formId = $props.id();

	const key = $derived(scan?.keys[0]);

	async function fetchKey() {
		if (!h?.host) return;
		busy = true;
		error = '';
		confirmed = false;
		try {
			scan = await call(
				api.POST('/backup-repositories/host-key', {
					body: { host: h.host, port: h.port ?? 22, environmentId: h.environmentId }
				})
			);
		} catch (err) {
			scan = undefined;
			error = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	function generate() {
		const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
		const bytes = crypto.getRandomValues(new Uint8Array(32));
		secret = Array.from(bytes, (b) => alphabet[b % alphabet.length]).join('');
		reveal = true;
	}

	async function complete() {
		busy = true;
		error = '';
		try {
			const body =
				h?.kind === 'host_key' ? { hostKey: key?.key } : h?.kind === 'secret' ? { secret } : {};
			const a = await call(
				api.POST('/approvals/{approvalId}/steps/{stepNumber}/complete', {
					params: { path: { approvalId, stepNumber: number } },
					body
				})
			);
			secret = '';
			toasts.success(m.tool_human_done_toast());
			onupdated?.(a);
		} catch (err) {
			error = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	// DNS records of a "set the records at the provider" step, grouped as people enter
	// them: one row per type and value with "@ und *".
	const dnsRows = $derived.by(() => {
		const recs = h?.dnsRecords ?? [];
		const names = new Set(recs.map((r) => r.name));
		const rel = (n: string) => {
			if (n.startsWith('*.')) return '*';
			return names.has(`*.${n}`) ? '@' : n;
		};
		const rank = { ok: 0, unknown: 1, missing: 2, mismatch: 3 } as const;
		const rows: {
			type: string;
			names: string[];
			value: string;
			status: DomainDnsRecord['status'];
		}[] = [];
		for (const r of recs) {
			const row = rows.find((x) => x.type === r.type && x.value === r.value);
			if (row) {
				row.names.push(rel(r.name));
				if (rank[r.status] > rank[row.status]) row.status = r.status;
			} else rows.push({ type: r.type, names: [rel(r.name)], value: r.value, status: r.status });
		}
		return rows;
	});

	const btn =
		'h-8 flex-none rounded-lg border border-line-strong bg-card px-3 text-[13px] font-semibold text-brand-blue hover:bg-page disabled:opacity-60';
	const primary = 'btn btn-primary btn-sm h-8 px-3.5';
</script>

{#if h}
	{#if h.detail && !h.dnsRecords?.length}
		<span class="text-xs text-ink-muted">{h.detail}</span>
	{/if}
	{#if step.status === 'succeeded' && (h.completedBy || h.fingerprint)}
		<span class="text-xs text-success-ink" data-testid="human-done">
			{h.completedBy === 'CON10ER'
				? m.tool_human_completed_auto()
				: m.tool_human_completed({ user: h.completedBy ?? '' })}
			{#if h.fingerprint}· <span class="font-mono">{h.fingerprint}</span>{/if}
		</span>
	{/if}
	{#if dnsRows.length}
		<div class="mt-1 overflow-hidden rounded-lg border border-line bg-card" data-testid="human-dns">
			<div class="overflow-x-auto">
				<table class="w-full text-xs">
					<caption class="sr-only">{m.dom_du_records()}</caption>
					<tbody>
						{#each dnsRows as r (r.type + r.value)}
							{@const rv = recordView(r.status)}
							<tr class="border-b border-line-soft">
								<th scope="row" class="w-14 px-2.5 py-2 text-left font-bold">{r.type}</th>
								<td class="px-2.5 py-2 font-mono">{r.names.join(m.dom_and())}</td>
								<td class="px-2.5 py-2 font-mono">{r.value}</td>
								<td class="px-2.5 py-2"><DotLabel tone={rv.tone} label={rv.label} /></td>
								<td class="w-20 px-2.5 py-1.5 text-right">
									<CopyButton
										text={r.value}
										label={m.dom_du_copy()}
										class="inline-flex h-7 items-center gap-1 rounded-md border border-line-strong bg-card px-2 text-xs font-semibold whitespace-nowrap text-brand-blue"
									/>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
			<p class="px-2.5 py-2 text-[11px] text-ink-muted">
				{h?.dnsProvider ? m.par3_du_hint_provider({ provider: h.dnsProvider }) : m.dom_du_hint()}
			</p>
		</div>
	{/if}
	{#if waiting}
		<div
			class="mt-1 flex flex-col gap-2.5 rounded-[10px] border border-[#cfe0f5] bg-[#f4f8fe] p-3"
			data-testid="human-action"
		>
			<span class="text-xs font-semibold text-brand-blue">
				{mine ? m.tool_human_waiting() : m.tool_human_waiting_other()}
			</span>
			{#if h.link}
				<a
					href={h.link}
					class="inline-flex items-center gap-1.5 self-start text-[13px] font-semibold text-brand-blue hover:underline"
				>
					<ExternalLink class="size-3.5" aria-hidden="true" />
					{h.linkLabel ?? m.tool_human_open()}
				</a>
			{/if}
			{#if h.autoCheck}
				<span class="text-xs text-ink-muted">{m.tool_human_auto_check()}</span>
			{/if}
			{#if mine && h.kind === 'host_key'}
				<div class="flex items-center justify-between gap-3">
					<span class="flex min-w-0 flex-col gap-0.5">
						<b class="text-[13px]">{m.bkp2_hostkey_title()}</b>
						<span class="text-xs text-ink-muted">
							{#if scan}
								{m.bkp2_hostkey_fetched({
									host: `${scan.host}:${scan.port}`,
									env: scan.environmentName,
									when: formatRelative(scan.fetchedAt)
								})}
							{:else}
								{m.bkp2_hostkey_not_fetched()}
							{/if}
						</span>
					</span>
					<button type="button" class={btn} disabled={busy} onclick={fetchKey}>
						{scan ? m.bkp2_hostkey_refetch() : m.bkp2_hostkey_fetch()}
					</button>
				</div>
				{#if key}
					<div class="grid grid-cols-[110px_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-xs">
						<span class="text-ink-muted">{m.bkp2_hostkey_type()}</span>
						<span class="font-mono">{key.type}</span>
						<span class="text-ink-muted">{m.bkp2_hostkey_fingerprint()}</span>
						<span class="font-mono font-medium break-all">{key.fingerprint}</span>
					</div>
					<label class="flex items-start gap-2.5 text-[13px] leading-normal">
						<input type="checkbox" class="mt-[3px] accent-brand-blue" bind:checked={confirmed} />
						<span>
							{m.bkp2_hostkey_confirm_before()}
							<code class="font-mono">known_hosts</code>
							{m.bkp2_hostkey_confirm_after()}
						</span>
					</label>
					<button
						type="button"
						class="{primary} self-start"
						disabled={busy || !confirmed}
						onclick={complete}
					>
						{m.tool_human_confirm_key()}
					</button>
				{/if}
			{:else if mine && h.kind === 'secret'}
				<label for="{formId}-secret" class="text-[13px] font-medium">{h.label ?? ''}</label>
				<div class="flex gap-2">
					<input
						id="{formId}-secret"
						class="input h-9 min-w-0 flex-1 font-mono"
						type={reveal ? 'text' : 'password'}
						autocomplete="new-password"
						bind:value={secret}
					/>
					<button type="button" class={btn} disabled={busy} onclick={generate}>
						{m.bkp2_generate()}
					</button>
				</div>
				<button
					type="button"
					class="{primary} self-start"
					disabled={busy || !secret.trim()}
					onclick={complete}
				>
					{m.tool_human_save_secret()}
				</button>
			{:else if mine}
				<button type="button" class="{primary} self-start" disabled={busy} onclick={complete}>
					{m.tool_human_mark_done()}
				</button>
			{/if}
			{#if error}<p class="text-xs font-medium text-danger-ink">{error}</p>{/if}
		</div>
	{/if}
{/if}
