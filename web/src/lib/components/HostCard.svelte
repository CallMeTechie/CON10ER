<script lang="ts">
	import { envStatusReason } from '#lib/environments.ts';
	import { KeyRound, MoreHorizontal, Pencil, Server, SquareTerminal, Trash2 } from '@lucide/svelte';
	import HostStatsPanel from './HostStatsPanel.svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import StatusChip from './StatusChip.svelte';
	import type { Environment, HostStats } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { daysUntil, envKindLabel, envStatusLabel, envStatusTone } from '#lib/environments.ts';
	import { formatBytes, formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		env,
		stats,
		statsFailed,
		canManage,
		onenroll,
		onrename,
		ondelete,
		onhostshell
	}: {
		env: Environment;
		stats?: HostStats;
		statsFailed?: string;
		canManage: boolean;
		onenroll: () => void;
		onrename: () => void;
		ondelete: () => void;
		/** Switch the host terminal on or off (needs settings:manage). */
		onhostshell?: (on: boolean) => void;
	} = $props();

	const canSwitchShell = $derived(session.can('settings:manage'));
	const canOpenShell = $derived(session.canEnv('host:shell', env.id));
	const showShell = $derived(env.kind === 'agent' && (canSwitchShell || !!env.hostShellEnabled));

	const titleId = $props.id();
	const isAgent = $derived(env.kind === 'agent');
	const certDays = $derived(daysUntil(env.certificateExpiresAt));
	const counts = $derived(env.containers);

	const menu = $derived<MenuEntry[]>([
		...(isAgent && env.status === 'pending'
			? [{ label: m.hosts_enroll_action(), icon: KeyRound, onselect: onenroll }]
			: []),
		{ label: m.scans_host_edit(), icon: Pencil, onselect: onrename },
		'separator',
		{
			label: m.hosts_delete(),
			icon: Trash2,
			danger: true,
			disabled: !isAgent,
			hint: isAgent ? undefined : m.hosts_delete_local_hint_short(),
			onselect: ondelete
		}
	]);
</script>

<article class="card flex flex-col gap-5 p-6" aria-labelledby={titleId}>
	<div class="flex items-start justify-between gap-3">
		<div class="flex min-w-0 items-center gap-3">
			<span class="grid size-10 shrink-0 place-items-center rounded-lg bg-select text-brand-blue">
				<Server class="size-5" aria-hidden="true" />
			</span>
			<div class="min-w-0">
				<h2 id={titleId} class="truncate font-semibold">{env.name}</h2>
				<p class="text-xs text-ink-faint">
					{envKindLabel(env)}
					{#if env.os}· {env.os}{/if}{#if env.architecture}/{env.architecture}{/if}
				</p>
			</div>
		</div>
		<div class="flex shrink-0 items-center gap-1">
			<StatusChip tone={envStatusTone(env)} label={envStatusLabel(env)} />
			{#if canManage}
				<Menu label={m.hosts_actions_for({ name: env.name })} items={menu}>
					{#snippet trigger()}<MoreHorizontal class="size-4" aria-hidden="true" />{/snippet}
				</Menu>
			{/if}
		</div>
	</div>

	{#if env.status === 'pending'}
		<div
			class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-select-line bg-select px-4 py-3 text-sm"
		>
			<span>{m.hosts_pending_hint()}</span>
			{#if canManage}
				<button type="button" class="btn btn-primary btn-sm" onclick={onenroll}>
					<KeyRound class="size-3.5" aria-hidden="true" />
					{m.hosts_enroll_action()}
				</button>
			{/if}
		</div>
	{:else if env.status !== 'online' && env.statusMessage}
		<p class="text-sm text-danger-ink">{envStatusReason(env)}</p>
	{/if}

	<dl class="grid grid-cols-2 gap-x-4 gap-y-3 text-sm sm:grid-cols-3">
		<div class="min-w-0">
			<dt class="label-caps">{m.hosts_hostname()}</dt>
			<dd class="mt-1 truncate font-mono text-[13px]" title={env.hostname}>
				{env.hostname ?? '–'}
			</dd>
		</div>
		<div>
			<dt class="label-caps">{m.env_docker()}</dt>
			<dd class="mt-1 font-mono text-[13px]">{env.dockerVersion ?? '–'}</dd>
		</div>
		<div>
			<dt class="label-caps">{m.hosts_resources()}</dt>
			<dd class="mt-1">
				{env.cpus != null ? m.env_cpus({ count: env.cpus }) : '–'}
				{#if env.memoryBytes}· {formatBytes(env.memoryBytes)}{/if}
			</dd>
		</div>
		{#if isAgent}
			<div>
				<dt class="label-caps">{m.hosts_agent_version()}</dt>
				<dd class="mt-1 font-mono text-[13px]">{env.agentVersion ?? '–'}</dd>
			</div>
			<div>
				<dt class="label-caps">{m.hosts_last_seen()}</dt>
				<dd class="mt-1">
					{#if env.lastSeenAt}
						<time datetime={env.lastSeenAt} title={formatDateTime(env.lastSeenAt)}>
							{env.status === 'online' ? m.hosts_now_connected() : formatRelative(env.lastSeenAt)}
						</time>
					{:else}–{/if}
				</dd>
			</div>
			<div>
				<dt class="label-caps">{m.hosts_cert_expiry()}</dt>
				<dd
					class="mt-1 {certDays != null && certDays < 30
						? 'font-semibold text-warning-ink'
						: ''} {certDays != null && certDays < 0 ? 'text-danger-ink' : ''}"
				>
					{#if env.certificateExpiresAt && certDays != null}
						<time
							datetime={env.certificateExpiresAt}
							title={formatDateTime(env.certificateExpiresAt)}
						>
							{certDays < 0 ? m.hosts_cert_expired() : m.hosts_cert_days({ days: certDays })}
						</time>
					{:else}–{/if}
				</dd>
			</div>
		{/if}
	</dl>

	{#if env.status === 'online'}
		<section aria-label={m.hosts_stats_region({ name: env.name })}>
			<HostStatsPanel {stats} failed={statsFailed} />
		</section>
	{/if}

	{#if showShell}
		<section
			class="flex flex-col gap-3 rounded-lg border px-4 py-3
				{env.hostShellEnabled ? 'border-status-warning/50 bg-chip-warn' : 'border-line bg-page'}"
			aria-labelledby="{titleId}-shell"
		>
			<div class="flex flex-wrap items-center justify-between gap-3">
				<div class="flex min-w-0 items-center gap-2">
					<SquareTerminal class="size-4 shrink-0 text-ink-muted" aria-hidden="true" />
					<h3 id="{titleId}-shell" class="text-sm font-semibold">{m.host_shell_title()}</h3>
					<StatusChip
						small
						tone={env.hostShellEnabled ? 'warn' : 'neutral'}
						label={env.hostShellEnabled ? m.host_shell_on() : m.host_shell_off()}
					/>
				</div>
				<div class="flex flex-wrap items-center gap-2">
					{#if canSwitchShell && onhostshell}
						<button
							type="button"
							role="switch"
							aria-checked={!!env.hostShellEnabled}
							aria-describedby="{titleId}-shell-agent"
							class="btn btn-secondary btn-sm"
							onclick={() => onhostshell(!env.hostShellEnabled)}
						>
							<span
								class="relative inline-block h-4 w-7 rounded-full transition-colors {env.hostShellEnabled
									? 'bg-status-warning'
									: 'bg-dot-neutral'}"
								aria-hidden="true"
							>
								<span
									class="absolute top-0.5 size-3 rounded-full bg-white transition-all {env.hostShellEnabled
										? 'left-3.5'
										: 'left-0.5'}"
								></span>
							</span>
							{m.host_shell_allow()}
						</button>
					{/if}
					{#if env.hostShellEnabled && canOpenShell}
						<a href="/hosts/{encodeURIComponent(env.id)}/terminal" class="btn btn-primary btn-sm">
							<SquareTerminal class="size-3.5" aria-hidden="true" />{m.host_shell_open()}
						</a>
					{/if}
				</div>
			</div>
			<p id="{titleId}-shell-agent" class="text-xs text-ink-muted">
				{#if env.hostShellAvailable === true}
					{m.host_shell_agent_yes()}
				{:else if env.hostShellAvailable === false}
					{m.host_shell_agent_no()}
				{:else}
					{m.host_shell_agent_unknown()}
				{/if}
				{#if env.hostShellEnabled && !canOpenShell}
					{m.host_shell_binding_hint()}
				{/if}
			</p>
		</section>
	{/if}

	{#if counts}
		<div class="flex flex-wrap items-center justify-between gap-3 border-t border-line-soft pt-4">
			<ul class="flex flex-wrap gap-x-4 gap-y-1.5 text-xs font-semibold tracking-wide uppercase">
				<li class="flex items-center gap-1.5">
					<span class="size-2 rounded-full bg-dot-ok" aria-hidden="true"></span>
					{m.env_count_running({ count: counts.running })}
				</li>
				<li class="flex items-center gap-1.5">
					<span class="size-2 rounded-full bg-brand-cyan" aria-hidden="true"></span>
					{m.env_count_paused({ count: counts.paused })}
				</li>
				<li class="flex items-center gap-1.5">
					<span class="size-2 rounded-full bg-dot-neutral" aria-hidden="true"></span>
					{m.env_count_stopped({ count: counts.stopped })}
				</li>
			</ul>
			<a
				href="/containers?env={encodeURIComponent(env.id)}"
				class="text-sm font-semibold text-brand-blue hover:underline"
			>
				{m.env_show_containers()}
			</a>
		</div>
	{/if}
</article>
