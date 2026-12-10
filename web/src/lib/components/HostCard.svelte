<script lang="ts">
	import {
		KeyRound,
		MoreHorizontal,
		Pencil,
		ShieldCheck,
		SquareTerminal,
		Trash2,
		ToggleLeft,
		ToggleRight
	} from '@lucide/svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import StatusChip from './StatusChip.svelte';
	import UsageBar from './UsageBar.svelte';
	import type { Environment, HostStats } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import {
		daysUntil,
		envStatusLabel,
		envStatusReason,
		envStatusTone,
		percentOf
	} from '#lib/environments.ts';
	import { envRuntime, runtimeLabel, splitLabel } from '#lib/hostlabels.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		env,
		stats,
		statsFailed,
		stackCount,
		updateAvailable = false,
		canManage,
		selected = false,
		onenroll,
		onrename,
		onscansettings,
		ondelete,
		onhostshell
	}: {
		env: Environment;
		stats?: HostStats;
		statsFailed?: string;
		/** Stacks on this host; undefined while unknown. */
		stackCount?: number;
		/** The agent is older than the server. */
		updateAvailable?: boolean;
		canManage: boolean;
		/** The card is open in the edit panel. */
		selected?: boolean;
		onenroll: () => void;
		/** Opens the edit panel (name, location, labels). */
		onrename: () => void;
		/** Opens the scanner settings of the host. */
		onscansettings?: () => void;
		ondelete: () => void;
		/** Switch the host terminal on or off (needs settings:manage). */
		onhostshell?: (on: boolean) => void;
	} = $props();

	const titleId = $props.id();
	const isAgent = $derived(env.kind === 'agent');
	const online = $derived(env.status === 'online');
	const certDays = $derived(daysUntil(env.certificateExpiresAt));
	const canSwitchShell = $derived(session.can('settings:manage'));
	const canOpenShell = $derived(session.canEnv('host:shell', env.id));

	const cpu = $derived(stats ? Math.min(100, Math.max(0, stats.cpuPercent)) : undefined);
	const ram = $derived(
		stats ? percentOf(stats.memoryUsedBytes, stats.memoryTotalBytes) : undefined
	);
	const disk = $derived(stats ? percentOf(stats.diskUsedBytes, stats.diskTotalBytes) : undefined);

	const labels = $derived(env.labels ?? []);
	// Location and the value of the env label ("Falkenstein · prod"); without them the
	// technical description of the host.
	const envLabel = $derived(labels.map(splitLabel).find((l) => l.key === 'env')?.value);
	const placeText = $derived([env.location, envLabel].filter(Boolean).join(' · '));
	const subtitle = $derived(
		placeText ||
			(env.kind === 'local'
				? m.host_card_local()
				: [env.hostname, env.os].filter(Boolean).join(' · ') || m.host_card_agent())
	);
	const versions = $derived(
		[
			isAgent
				? env.agentVersion
					? m.host_card_agent_version({ version: env.agentVersion })
					: m.host_card_agent()
				: m.host_card_socket(),
			env.dockerVersion ? m.host_card_docker_version({ version: env.dockerVersion }) : ''
		]
			.filter(Boolean)
			.join(' · ')
	);

	const containersText = $derived(
		env.containers?.total === 1
			? m.host_card_container_one()
			: m.host_card_containers({ count: env.containers?.total ?? 0 })
	);

	const usageText = $derived(
		stackCount == null
			? containersText
			: `${containersText} · ${stackCount === 1 ? m.host_card_stack_one() : m.host_card_stacks({ count: stackCount })}`
	);

	const menu = $derived<MenuEntry[]>([
		...(isAgent && env.status === 'pending' && canManage
			? [{ label: m.hosts_enroll_action(), icon: KeyRound, onselect: onenroll }]
			: []),
		...(canManage ? [{ label: m.scans_host_edit(), icon: Pencil, onselect: onrename }] : []),
		...(canManage && onscansettings
			? [{ label: m.host2_menu_scan_settings(), icon: ShieldCheck, onselect: onscansettings }]
			: []),
		...(env.hostShellEnabled && canOpenShell
			? [
					{
						label: m.host_shell_open(),
						icon: SquareTerminal,
						href: `/hosts/${encodeURIComponent(env.id)}/terminal`
					}
				]
			: []),
		...(isAgent && canSwitchShell && onhostshell
			? [
					{
						label: env.hostShellEnabled
							? m.host_card_shell_turn_off()
							: m.host_card_shell_turn_on(),
						icon: env.hostShellEnabled ? ToggleRight : ToggleLeft,
						onselect: () => onhostshell(!env.hostShellEnabled)
					}
				]
			: []),
		...(canManage
			? [
					'separator' as const,
					{
						label: m.hosts_delete(),
						icon: Trash2,
						danger: true,
						disabled: !isAgent,
						hint: isAgent ? undefined : m.hosts_delete_local_hint_short(),
						onselect: ondelete
					}
				]
			: [])
	]);
</script>

<article
	class="card flex flex-col gap-3.5 {selected ? 'border-2 border-brand-blue p-[17px]' : 'p-[18px]'}"
	aria-labelledby={titleId}
	aria-current={selected ? 'true' : undefined}
>
	<div class="flex items-start justify-between gap-2">
		<div class="min-w-0">
			<div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
				<h2 id={titleId} class="font-display text-base font-bold break-all">{env.name}</h2>
				<span
					class="shrink-0 rounded bg-select px-1.5 py-0.5 text-[11px] font-bold text-brand-blue"
				>
					{runtimeLabel(envRuntime(env))}
				</span>
			</div>
			<p class="mt-1 truncate text-xs text-ink-muted" title={subtitle}>{subtitle}</p>
		</div>
		<div class="-mt-0.5 -mr-1.5 flex shrink-0 items-center gap-0.5">
			<span title={online ? undefined : envStatusReason(env)}>
				{#if online && updateAvailable}
					<StatusChip tone="warn" label={m.host_card_update()} />
				{:else}
					<StatusChip tone={envStatusTone(env)} label={envStatusLabel(env)} />
				{/if}
			</span>
			{#if menu.length}
				<Menu label={m.hosts_actions_for({ name: env.name })} items={menu}>
					{#snippet trigger()}<MoreHorizontal class="size-4" aria-hidden="true" />{/snippet}
				</Menu>
			{/if}
		</div>
	</div>

	{#if labels.length}
		<ul class="flex flex-wrap gap-1.5" aria-label={m.host2_field_labels()}>
			{#each labels as l (l)}
				<li
					class="rounded-md px-2 py-0.5 font-mono text-xs {l.startsWith('env=')
						? 'bg-select text-brand-blue'
						: 'bg-[#f1f3f7] text-[#344054]'}"
				>
					{l}
				</li>
			{/each}
		</ul>
	{/if}

	{#if env.status === 'pending'}
		<div
			class="flex flex-col gap-2 rounded-lg border border-select-line bg-select px-3 py-2.5 text-[13px]"
		>
			<span>{m.hosts_pending_hint()}</span>
			{#if canManage}
				<button type="button" class="btn btn-primary btn-sm self-start" onclick={onenroll}>
					<KeyRound class="size-3.5" aria-hidden="true" />{m.hosts_enroll_action()}
				</button>
			{/if}
		</div>
	{:else}
		<section
			class="flex flex-col gap-2.5 {online ? '' : 'opacity-60'}"
			aria-label={m.hosts_stats_region({ name: env.name })}
		>
			<UsageBar label={m.host_card_cpu()} percent={cpu} />
			<UsageBar label={m.host_card_ram()} percent={ram} />
			<UsageBar label={m.host_card_disk()} percent={disk} />
			{#if online && statsFailed}
				<p class="text-xs text-ink-faint">{m.host_stats_unavailable()}</p>
			{/if}
		</section>
	{/if}

	{#if env.hostShellEnabled || (certDays != null && certDays < 30)}
		<ul class="flex flex-col gap-1 text-xs">
			{#if env.hostShellEnabled}
				<li class="flex items-center gap-1.5 font-semibold text-warning-ink">
					<SquareTerminal class="size-3.5" aria-hidden="true" />{m.host_card_shell_on()}
				</li>
			{/if}
			{#if certDays != null && certDays < 30 && env.certificateExpiresAt}
				<li
					class="font-semibold {certDays < 0 ? 'text-danger-ink' : 'text-warning-ink'}"
					title={formatDateTime(env.certificateExpiresAt)}
				>
					{m.hosts_cert_expiry()}:
					{certDays < 0 ? m.hosts_cert_expired() : m.hosts_cert_days({ days: certDays })}
				</li>
			{/if}
		</ul>
	{/if}

	<div
		class="mt-auto flex flex-wrap justify-between gap-x-3 gap-y-1 border-t border-line-soft pt-3 text-xs text-ink-muted"
	>
		<span>{versions}</span>
		{#if online}
			<a
				href="/containers?env={encodeURIComponent(env.id)}"
				class="hover:text-brand-blue hover:underline"
			>
				{usageText}
			</a>
		{:else if env.lastSeenAt}
			<time datetime={env.lastSeenAt} title={formatDateTime(env.lastSeenAt)}>
				{m.host_card_last_seen({ when: formatRelative(env.lastSeenAt) })}
			</time>
		{:else}
			<span>{m.host_card_never_seen()}</span>
		{/if}
	</div>
</article>
