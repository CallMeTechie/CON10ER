<script lang="ts">
	import { Activity, RefreshCw } from '@lucide/svelte';
	import HelpCard from './HelpCard.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '../../api/schema';
	import { ownHosts } from '#lib/cloudenv.ts';
	import { uptimeText } from '#lib/help-support.ts';
	import { session } from '#lib/session.svelte.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { formatBytes, formatDateTime, formatNumber, formatRelative, m } from '#lib/i18n.ts';

	// Status & Diagnose (0.6.0): real checks of the server; "Neu prüfen" asks again.
	let { details = false }: { details?: boolean } = $props();

	type Status = components['schemas']['SupportStatus'];
	type Tone = 'ok' | 'warn' | 'error' | 'unknown';
	interface Row {
		label: string;
		value: string;
		tone: Tone;
	}

	let status = $state<Status | undefined>();
	let failure = $state('');
	let busy = $state(false);

	async function load() {
		busy = true;
		try {
			status = await call(api.GET('/support/status'));
			failure = '';
			void shellData.refresh();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	$effect(() => {
		void load();
	});

	const hosts = $derived(
		shellData.cloudOnly ? undefined : shellData.environments && ownHosts(shellData.environments)
	);
	const rows = $derived.by((): Row[] => {
		const s = status;
		if (!s) return [];
		const out: Row[] = [
			{
				label: m.ia06_status_server(),
				value: m.ia06_status_server_value({ version: s.version, uptime: uptimeText(s.startedAt) }),
				tone: 'ok'
			},
			{
				label: m.ia06_status_db(),
				value: s.database.ok
					? s.database.sizeBytes != null
						? m.ia06_status_db_ok_size({ size: formatBytes(s.database.sizeBytes) })
						: m.ia06_status_ok()
					: m.ia06_status_db_error(),
				tone: s.database.ok ? 'ok' : 'error'
			}
		];
		if (hosts && session.can('environment:read')) {
			const online = hosts.filter((h) => h.status === 'online').length;
			out.push({
				label: m.ia06_status_hosts(),
				value: m.ia06_status_hosts_value({ online, total: hosts.length }),
				tone: online === hosts.length ? 'ok' : online === 0 ? 'error' : 'warn'
			});
		}
		const lic = s.license;
		out.push({
			label: m.ia06_status_license(),
			value:
				lic.reachable === 'ok'
					? m.ia06_status_last({ when: formatRelative(lic.lastCheckOk) })
					: lic.reachable === 'error'
						? m.ia06_status_unreachable()
						: m.ia06_status_license_none(),
			tone: lic.reachable === 'ok' ? 'ok' : lic.reachable === 'error' ? 'warn' : 'unknown'
		});
		const up = s.updates;
		out.push({
			label: m.ia06_status_updates(),
			value: !up.enabled
				? m.ia06_status_updates_off()
				: up.reachable === 'error'
					? m.ia06_status_unreachable()
					: up.reachable === 'unknown'
						? m.ia06_status_not_checked()
						: up.updateAvailable && up.latest
							? m.ia06_status_update_available({ version: up.latest })
							: m.ia06_status_current({ version: up.current }),
			tone:
				!up.enabled || up.reachable === 'unknown'
					? 'unknown'
					: up.reachable === 'error'
						? 'warn'
						: 'ok'
		});
		const rs = s.remoteSupport;
		if (rs?.configured)
			out.push({
				label: m.rs06_status_label({ host: rs.relayHost }),
				value:
					(rs.reachable === 'ok'
						? m.rs06_status_reachable()
						: rs.reachable === 'error'
							? m.ia06_status_unreachable()
							: m.ia06_status_not_checked()) +
					' · ' +
					(rs.connected ? m.rs06_status_connected() : m.rs06_status_not_connected()),
				tone: rs.reachable === 'ok' ? 'ok' : rs.reachable === 'error' ? 'warn' : 'unknown'
			});
		const vs = s.vendorSupport;
		if (vs?.configured)
			out.push({
				label: m.sr06_status_label({ host: vs.host }),
				value:
					(vs.reachable === 'ok'
						? m.rs06_status_reachable()
						: vs.reachable === 'error'
							? m.ia06_status_unreachable()
							: m.ia06_status_not_checked()) +
					(vs.openEscalations > 0
						? ' · ' + m.sr06_status_open_count({ count: vs.openEscalations })
						: ''),
				tone: vs.reachable === 'ok' ? 'ok' : vs.reachable === 'error' ? 'warn' : 'unknown'
			});
		if (s.disk) {
			const p = Math.round(s.disk.usedPercent);
			out.push({
				label: m.ia06_status_disk(),
				value: m.ia06_status_disk_value({
					percent: formatNumber(p),
					free: formatBytes(s.disk.freeBytes)
				}),
				tone: p >= 95 ? 'error' : p >= 85 ? 'warn' : 'ok'
			});
		}
		return out;
	});
	const dot: Record<Tone, string> = {
		ok: 'bg-[#16a34a]',
		warn: 'bg-status-warning',
		error: 'bg-danger-strong',
		unknown: 'bg-dot-neutral'
	};
</script>

<HelpCard
	icon={Activity}
	id="help-status"
	title={m.ia06_help_tab_status()}
	text={status
		? m.ia06_status_checked({ when: formatRelative(status.checkedAt) })
		: m.ia06_status_intro()}
>
	{#if failure}
		<Notice kind="error">{failure}</Notice>
	{:else if !status}
		<Spinner label={m.common_loading()} />
	{:else}
		<ul>
			{#each rows as r (r.label)}
				<li class="flex items-center gap-2.5 border-b border-line-soft py-[9px]">
					<span class="size-2 shrink-0 rounded-full {dot[r.tone]}" aria-hidden="true"></span>
					<span class="min-w-0 flex-1 text-[13px]">{r.label}</span>
					<span class="text-right text-[13px] text-ink-faint">{r.value}</span>
				</li>
			{/each}
		</ul>
		{#if details}
			<dl class="grid grid-cols-[140px_1fr] gap-x-3 gap-y-1.5 pt-2 text-[13px]">
				<dt class="text-ink-muted">{m.ia06_about_version()}</dt>
				<dd class="font-mono">{status.version}</dd>
				{#if status.commit}
					<dt class="text-ink-muted">{m.ia06_about_commit()}</dt>
					<dd class="font-mono">{status.commit}</dd>
				{/if}
				{#if status.buildDate}
					<dt class="text-ink-muted">{m.ia06_about_build()}</dt>
					<dd>{status.buildDate}</dd>
				{/if}
				<dt class="text-ink-muted">{m.ia06_status_started()}</dt>
				<dd>{formatDateTime(status.startedAt)}</dd>
				<dt class="text-ink-muted">{m.ia06_status_db_driver()}</dt>
				<dd>{status.database.driver === 'postgres' ? 'PostgreSQL' : 'SQLite'}</dd>
				{#if status.license.lastCheckAt}
					<dt class="text-ink-muted">{m.ia06_status_license_check()}</dt>
					<dd>{formatDateTime(status.license.lastCheckAt)}</dd>
				{/if}
				{#if status.updates.lastCheckAt}
					<dt class="text-ink-muted">{m.ia06_status_update_check()}</dt>
					<dd>{formatDateTime(status.updates.lastCheckAt)}</dd>
				{/if}
			</dl>
		{/if}
		<div class="flex flex-wrap items-center gap-2 pt-1">
			<button type="button" class="btn btn-secondary btn-sm" disabled={busy} onclick={load}>
				<RefreshCw class="size-3.5" aria-hidden="true" />{m.ia06_status_recheck()}
			</button>
			{#if !details}
				<a href="/help/status" class="btn btn-ghost btn-sm text-brand-blue">
					{m.ia06_status_details()}
				</a>
			{/if}
		</div>
	{/if}
</HelpCard>
