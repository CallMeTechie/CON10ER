<script lang="ts">
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		formatStamp,
		formatWhen,
		schemaLabel,
		type BackupOverview,
		type BackupPolicy,
		type BackupRepository,
		type BackupSnapshot
	} from '#lib/backups.ts';
	import { formatBytes, m } from '#lib/i18n.ts';

	let {
		policy,
		repository,
		database,
		selected,
		canCheck,
		canEdit,
		canRestore,
		refresh = 0,
		oncheck,
		onedit,
		onrestore
	}: {
		policy: BackupPolicy;
		repository: BackupRepository | undefined;
		database: BackupOverview['database'] | undefined;
		/** Snapshot whose restore is shown. */
		selected?: string;
		canCheck: boolean;
		canEdit: boolean;
		canRestore: (s: BackupSnapshot) => boolean;
		/** Changes when the snapshots should be loaded again. */
		refresh?: number;
		oncheck: () => void;
		onedit: () => void;
		onrestore: (s: BackupSnapshot) => void;
	} = $props();

	let snapshots = $state<BackupSnapshot[] | undefined>();
	let failure = $state('');

	$effect(() => {
		void refresh;
		const repoId = policy.repositoryId;
		const policyId = policy.id;
		snapshots = undefined;
		failure = '';
		call(
			api.GET('/backup-repositories/{repositoryId}/snapshots', {
				params: { path: { repositoryId: repoId }, query: { policyId, limit: 200 } }
			})
		)
			.then((res) => {
				if (policyId !== policy.id) return;
				snapshots = [...res.items].sort((a, b) => b.time.localeCompare(a.time));
			})
			.catch((err) => {
				if (policyId !== policy.id) return;
				snapshots = [];
				failure = errorMessage(err);
			});
	});

	const builtin = $derived(!!policy.builtin);

	function reason(s: BackupSnapshot): string {
		switch (s.reason) {
			case 'schedule':
				return m.bkp2_reason_schedule();
			case 'update':
				return s.updateTo
					? m.bkp2_reason_update({ version: s.updateTo })
					: m.bkp2_reason_update_plain();
			case 'manual':
				return m.bkp2_reason_manual();
		}
		return s.hostname;
	}

	function content(s: BackupSnapshot): string {
		if (s.database) {
			const file = (s.paths[0] ?? '').split('/').pop() ?? '';
			return m.bkp2_snapshot_db_content({ file, schema: schemaLabel(s.schemaVersion) });
		}
		const parts = [
			...s.volumes.map((v) => m.bkp2_chip_volume({ name: v })),
			...(s.bindMounts ?? []).map((p) =>
				m.bkp2_chip_bind({ path: p.replace(/^\/bind\/[^/]+\//, './') })
			),
			...s.stacks.map(() => 'compose.yaml')
		];
		return parts.join(', ') || s.paths.join(', ');
	}
</script>

<section
	aria-labelledby="bkp2-snaps-title"
	class="overflow-hidden rounded-(--radius-card) border border-line bg-card"
>
	<div
		class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-4"
	>
		<div class="min-w-0">
			<h2 id="bkp2-snaps-title" class="font-display text-base font-bold">
				{m.bkp2_snapshots_of({ name: policy.name })}
			</h2>
			<p class="mt-1 text-xs text-ink-muted">
				{m.bkp2_snapshots_count({ count: snapshots?.length ?? 0, target: repository?.name ?? '' })}
				{#if repository?.lastCheckAt}
					· {m.bkp2_last_checked({ when: formatWhen(repository.lastCheckAt) })}
				{/if}
			</p>
		</div>
		<div class="flex gap-2">
			{#if canCheck && repository?.initializedAt}
				<button
					type="button"
					class="h-8 rounded-lg border border-line bg-card px-3 text-[13px] font-medium hover:bg-page"
					onclick={oncheck}
				>
					{m.bkp2_check()}
				</button>
			{/if}
			{#if canEdit}
				<button
					type="button"
					class="h-8 rounded-lg border border-line bg-card px-3 text-[13px] font-medium hover:bg-page"
					onclick={onedit}
				>
					{m.bkp2_edit_policy()}
				</button>
			{/if}
		</div>
	</div>
	{#if builtin && database}
		<div
			class="flex flex-wrap gap-x-6 gap-y-1.5 border-b border-line bg-brand-light px-[18px] py-3 text-xs text-ink-muted"
		>
			<span>
				{m.bkp2_db_label()}
				<b class="text-ink">
					{database.driver === 'postgres' ? 'PostgreSQL' : 'SQLite'}
					{database.version}
				</b>
			</span>
			{#if database.file}
				<span>{m.bkp2_db_file()} <code class="font-mono text-ink">{database.file}</code></span>
			{/if}
			{#if database.driver === 'sqlite'}
				<span>
					{m.bkp2_db_method()}
					<b class="text-ink">{m.bkp2_db_online()}</b>{m.bkp2_db_keeps_running()}
				</span>
				<span>
					{m.bkp2_db_with_pg()} <code class="font-mono text-ink">pg_dump --format=custom</code>
				</span>
			{:else}
				<span>
					{m.bkp2_db_method()}
					<code class="font-mono text-ink">pg_dump --format=custom</code>{m.bkp2_db_keeps_running()}
				</span>
			{/if}
		</div>
	{/if}
	{#if failure}<div class="p-4"><Notice kind="error">{failure}</Notice></div>{/if}
	{#if !snapshots}
		<div class="p-6"><Spinner label={m.common_loading()} /></div>
	{:else}
		<div class="relative overflow-x-auto">
			<table class="bkp2-table w-full min-w-[560px]">
				<caption class="sr-only">{m.bkp2_snapshots_of({ name: policy.name })}</caption>
				<thead>
					<tr>
						<th scope="col" class="w-[26%]">{m.bkp2_col_time()}</th>
						<th scope="col" class="w-[14%]">{m.backup_col_id()}</th>
						<th scope="col" class="w-[24%]">{m.bkp2_col_content()}</th>
						<th scope="col" class="w-[12%] text-right">{m.bkp2_col_size()}</th>
						<th scope="col" class="w-[24%] text-right">
							<span class="sr-only">{m.col_actions()}</span>
						</th>
					</tr>
				</thead>
				<tbody>
					{#each snapshots as s (s.id)}
						<tr>
							<td>
								<span class="flex flex-col gap-0.5">
									<time class="font-semibold" datetime={s.time}>{formatStamp(s.time)}</time>
									<span class="text-xs text-ink-muted">{reason(s)}</span>
								</span>
							</td>
							<td><code class="font-mono text-xs">{s.shortId}</code></td>
							<td><span class="text-xs text-ink-muted">{content(s)}</span></td>
							<td class="text-right tabular-nums">{s.size != null ? formatBytes(s.size) : '–'}</td>
							<td class="text-right">
								{#if canRestore(s)}
									<button
										type="button"
										class="h-[30px] rounded-md border px-2.5 text-xs whitespace-nowrap {selected ===
										s.id
											? 'border-line-strong bg-select font-semibold text-brand-blue'
											: 'border-line bg-card font-medium hover:bg-page'}"
										aria-pressed={selected === s.id}
										onclick={() => onrestore(s)}
									>
										{m.backup_restore()}<span class="sr-only">: {s.shortId}</span>
									</button>
								{/if}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="5" class="py-8 text-center text-ink-muted">
								{repository && !repository.initializedAt
									? m.backup_snapshots_uninitialized()
									: m.bkp2_snapshots_none()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</section>
