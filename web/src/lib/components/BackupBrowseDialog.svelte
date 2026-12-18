<script lang="ts">
	import { File, Folder, FolderUp, Link2 } from '@lucide/svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { BackupRepository, BackupSnapshot, BackupSnapshotEntry } from '#lib/backups.ts';
	import { formatBytes, formatDateTime, m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		repository,
		snapshot,
		onrestore
	}: {
		open?: boolean;
		repository: BackupRepository | undefined;
		snapshot: BackupSnapshot | undefined;
		/** Restore the selection: source directory and paths relative to it. */
		onrestore?: (sourcePath: string, includes: string[]) => void;
	} = $props();

	let dir = $state('/');
	let entries = $state<BackupSnapshotEntry[] | undefined>();
	let failure = $state('');
	let selected = $state<string[]>([]);
	let seq = 0;

	async function load(path: string) {
		if (!repository || !snapshot) return;
		const my = ++seq;
		entries = undefined;
		failure = '';
		try {
			const res = await call(
				api.GET('/backup-repositories/{repositoryId}/snapshots/{snapshotId}/ls', {
					params: {
						path: { repositoryId: repository.id, snapshotId: snapshot.id },
						query: { path }
					}
				})
			);
			if (my !== seq) return;
			dir = res.path;
			entries = res.entries;
		} catch (err) {
			if (my !== seq) return;
			entries = [];
			failure = errorMessage(err);
		}
	}

	onOpen(
		() => open && !!snapshot,
		() => {
			if (!snapshot) return;
			selected = [];
			// Start in the only top-level path, e.g. /data/<volume>.
			void load(snapshot.paths.length === 1 ? snapshot.paths[0]! : '/');
		}
	);

	const crumbs = $derived.by(() => {
		const parts = dir.split('/').filter(Boolean);
		return [
			{ label: '/', path: '/' },
			...parts.map((p, i) => ({ label: p, path: '/' + parts.slice(0, i + 1).join('/') }))
		];
	});

	/** Top-level snapshot path that contains `path` (the restore source). */
	function sourceOf(path: string): string | undefined {
		return snapshot?.paths.find((p) => path === p || path.startsWith(p + '/'));
	}

	const source = $derived(sourceOf(selected[0] ?? dir));
	const selectable = (p: string) => {
		const s = sourceOf(p);
		return !!s && p !== s && (!source || !selected.length || s === source);
	};

	function toggle(p: string, on: boolean) {
		selected = on ? [...selected, p] : selected.filter((x) => x !== p);
	}

	const canRestore = $derived(
		!!snapshot &&
			(session.can('backup:restore') ||
				(!!snapshot.environmentId && session.canEnv('backup:restore', snapshot.environmentId)))
	);

	function restore() {
		const src = source ?? sourceOf(dir);
		if (!src) return;
		const inc = selected.map((p) => p.slice(src.length) || '/');
		onrestore?.(src, inc);
		open = false;
	}
</script>

<Modal bind:open size="xl" title={m.backup_browse_title({ id: snapshot?.shortId ?? '' })}>
	<div class="flex flex-col gap-3">
		{#if snapshot}
			<p class="text-sm text-ink-muted">
				{formatDateTime(snapshot.time)} · {snapshot.hostname} ·
				<span class="font-mono">{snapshot.paths.join(', ')}</span>
			</p>
		{/if}
		<nav
			aria-label={m.backup_browse_path()}
			class="flex flex-wrap items-center gap-1 font-mono text-[13px]"
		>
			{#each crumbs as c, i (c.path)}
				{#if i > 1}<span class="text-ink-faint">/</span>{/if}
				<button
					type="button"
					class="rounded px-1 hover:bg-line-soft {c.path === dir
						? 'font-semibold'
						: 'text-brand-blue'}"
					aria-current={c.path === dir ? 'location' : undefined}
					onclick={() => load(c.path)}
				>
					{c.label}
				</button>
			{/each}
		</nav>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div class="max-h-[50vh] overflow-auto rounded-lg border border-line">
			{#if !entries}
				<div class="p-4"><Spinner label={m.common_loading()} /></div>
			{:else}
				<table class="data-table">
					<caption class="sr-only">{m.backup_browse_caption({ path: dir })}</caption>
					<thead>
						<tr>
							<th scope="col"><span class="sr-only">{m.backup_browse_select()}</span></th>
							<th scope="col">{m.col_name()}</th>
							<th scope="col">{m.backup_browse_size()}</th>
							<th scope="col">{m.backup_browse_permissions()}</th>
							<th scope="col">{m.backup_browse_modified()}</th>
						</tr>
					</thead>
					<tbody>
						{#if dir !== '/'}
							<tr>
								<td></td>
								<td colspan="4">
									<button
										type="button"
										class="inline-flex items-center gap-2 text-brand-blue"
										onclick={() => load(dir.slice(0, dir.lastIndexOf('/')) || '/')}
									>
										<FolderUp class="size-4" aria-hidden="true" />..
									</button>
								</td>
							</tr>
						{/if}
						{#each entries as e (e.path)}
							<tr>
								<td class="w-8">
									{#if canRestore && selectable(e.path)}
										<input
											type="checkbox"
											class="size-4 accent-brand-blue"
											aria-label={m.backup_browse_select_entry({ name: e.name })}
											checked={selected.includes(e.path)}
											onchange={(ev) => toggle(e.path, ev.currentTarget.checked)}
										/>
									{/if}
								</td>
								<td class="font-mono text-[13px]">
									{#if e.type === 'dir'}
										<button
											type="button"
											class="inline-flex items-center gap-2 text-brand-blue hover:underline"
											onclick={() => load(e.path)}
										>
											<Folder class="size-4" aria-hidden="true" />{e.name}
										</button>
									{:else}
										<span class="inline-flex items-center gap-2">
											{#if e.type === 'symlink'}
												<Link2 class="size-4 text-ink-faint" aria-hidden="true" />
											{:else}
												<File class="size-4 text-ink-faint" aria-hidden="true" />
											{/if}
											{e.name}
										</span>
									{/if}
								</td>
								<td class="whitespace-nowrap">{e.type === 'file' ? formatBytes(e.size) : ''}</td>
								<td class="font-mono text-[12px] whitespace-nowrap">
									{e.permissions ?? ''}
									{#if e.uid != null}<span class="text-ink-faint">{e.uid}:{e.gid}</span>{/if}
								</td>
								<td class="whitespace-nowrap text-ink-muted">{formatDateTime(e.mtime)}</td>
							</tr>
						{:else}
							<tr>
								<td colspan="5" class="py-6 text-center text-ink-muted">
									{m.backup_browse_empty()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</div>
		{#if canRestore}
			<p class="text-xs text-ink-faint">{m.backup_browse_select_hint()}</p>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_close()}
		</button>
		{#if canRestore && onrestore}
			<button
				type="button"
				class="btn btn-primary"
				disabled={!source && !sourceOf(dir)}
				onclick={restore}
			>
				{selected.length
					? m.backup_browse_restore_selection({ count: selected.length })
					: m.backup_restore()}
			</button>
		{/if}
	{/snippet}
</Modal>
