<script lang="ts">
	import type { Environment } from '#lib/api/client.ts';
	import { kindShort, repositoryLocation, usageView, type BackupRepository } from '#lib/backups.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	let {
		repositories,
		environments,
		onall,
		onfingerprint
	}: {
		repositories: BackupRepository[];
		environments: Environment[];
		onall: () => void;
		onfingerprint: (r: BackupRepository) => void;
	} = $props();

	type State = 'ready' | 'check' | 'offline' | 'uninitialized';

	function envOf(r: BackupRepository): Environment | undefined {
		return r.environmentId ? environments.find((e) => e.id === r.environmentId) : undefined;
	}

	function stateOf(r: BackupRepository): State {
		const env = envOf(r);
		if (env && env.status !== 'online') return 'offline';
		if (r.hostKeyChanged || r.lastCheckStatus === 'error') return 'check';
		if (!r.initializedAt) return 'uninitialized';
		return 'ready';
	}

	const stateLabel: Record<State, () => string> = {
		ready: m.bkp2_target_ready,
		check: m.bkp2_target_check,
		offline: m.bkp2_target_offline,
		uninitialized: m.backup_status_uninitialized
	};
	const stateClass: Record<State, string> = {
		ready: 'text-success-ink',
		check: 'text-[#92400e]',
		offline: 'text-ink-muted',
		uninitialized: 'text-warning-ink'
	};

	/** SHA256:Xk3v…9QeT */
	function shortFingerprint(fp: string): string {
		const body = fp.replace(/^SHA256:/, '');
		return body.length > 10 ? `SHA256:${body.slice(0, 4)}…${body.slice(-4)}` : fp;
	}

	function location(r: BackupRepository): string {
		const env = envOf(r);
		if (r.kind === 'local' && env) return `${env.name}:${r.config.path ?? ''}`;
		return repositoryLocation(r);
	}
</script>

<aside
	aria-labelledby="bkp2-targets-title"
	class="flex flex-col gap-3.5 rounded-(--radius-card) border border-line bg-card p-[18px]"
>
	<div class="flex items-center justify-between">
		<h2 id="bkp2-targets-title" class="font-display text-base font-bold">
			{m.bkp2_targets_title()}
		</h2>
		<button
			type="button"
			class="text-[13px] font-semibold text-brand-blue hover:underline"
			onclick={onall}
		>
			{m.bkp2_targets_all()}
		</button>
	</div>
	{#each repositories as r (r.id)}
		{@const st = stateOf(r)}
		{@const usage = usageView(r.usage, st === 'offline')}
		<div
			class="flex flex-col gap-2 rounded-[10px] border p-3.5 {st === 'check'
				? 'border-[#f6ddb0] bg-[#fffaf0]'
				: 'border-line'}"
		>
			<div class="flex items-center justify-between gap-2">
				<span class="flex min-w-0 items-center gap-2">
					<b class="truncate text-sm">{r.name}</b>
					<span
						class="rounded px-1.5 py-0.5 text-[11px] font-bold uppercase {r.kind === 'sftp'
							? 'bg-select text-brand-blue'
							: 'bg-[#f1f3f7] text-[#344054]'}"
					>
						{kindShort(r.kind)}
					</span>
				</span>
				<span class="text-[11px] font-bold tracking-[.04em] uppercase {stateClass[st]}">
					{stateLabel[st]()}
				</span>
			</div>
			<div class="text-xs leading-[1.6] text-ink-muted">
				<span class="font-mono break-all">{location(r)}</span>
				{#if st === 'offline' && r.usage?.refreshedAt}
					· {m.bkp2_target_as_of({ when: formatRelative(r.usage.refreshedAt) })}
				{/if}
				{#if r.kind === 'sftp'}
					<br />
					{#if r.hostKeyChanged}
						{m.bkp2_hostkey_changed()} ·
						<button
							type="button"
							class="font-semibold text-brand-blue hover:underline"
							onclick={() => onfingerprint(r)}
						>
							{m.bkp2_hostkey_compare()}
						</button>
					{:else if r.hostKey}
						{m.bkp2_target_key()}
						<span class="font-mono">{shortFingerprint(r.hostKey.fingerprint)}</span>
						· known_hosts <b class="text-success-ink">{m.bkp2_target_confirmed()}</b>
					{/if}
				{/if}
			</div>
			<div class="flex justify-between gap-2 text-xs">
				<span class="text-ink-muted">{m.bkp2_target_used()}</span>
				<span class="text-right font-semibold">{usage?.text ?? m.bkp2_target_not_measured()}</span>
			</div>
			<div class="h-1.5 overflow-hidden rounded-[3px] bg-line-soft">
				{#if usage?.percent != null}
					<div
						class="h-full rounded-[3px] {usage.tone === 'high'
							? 'bg-status-warning'
							: usage.tone === 'muted'
								? 'bg-dot-neutral'
								: 'bg-brand-blue'}"
						style="width:{Math.max(usage.percent, 2)}%"
					></div>
				{/if}
			</div>
		</div>
	{:else}
		<p class="text-sm text-ink-muted">{m.backup_repos_empty()}</p>
	{/each}
</aside>
