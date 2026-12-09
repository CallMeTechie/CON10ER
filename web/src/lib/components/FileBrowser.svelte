<script lang="ts">
	import { tick, untrack } from 'svelte';
	import {
		ArrowUp,
		ChevronDown,
		ChevronUp,
		Download,
		File as FileIcon,
		FilePen,
		FilePlus,
		FileQuestionMark,
		FileSymlink,
		FileText,
		Folder,
		FolderPlus,
		RefreshCw,
		TextCursorInput,
		Trash2,
		Upload
	} from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import FileEditorDialog from './FileEditorDialog.svelte';
	import FileNameDialog from './FileNameDialog.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { errorMessage, type FileEntry, type FileListing } from '#lib/api/client.ts';
	import {
		deleteFile,
		joinPath,
		listFiles,
		makeDirectory,
		normalizePath,
		parentPath,
		pathSegments,
		renameFile,
		startDownload,
		uploadFiles,
		writeFile,
		type FileTarget
	} from '#lib/files.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatDateTime, formatNumber, formatRelative, m } from '#lib/i18n.ts';

	let {
		target,
		initialPath = '/',
		onpathchange
	}: {
		target: FileTarget;
		initialPath?: string;
		/** Called after navigating, e.g. to keep the path in the URL. */
		onpathchange?: (path: string) => void;
	} = $props();

	const uid = $props.id();

	let path = $state(untrack(() => normalizePath(initialPath)));
	let pathInput = $state(untrack(() => normalizePath(initialPath)));
	let listing = $state<FileListing | undefined>();
	let failure = $state('');
	let loading = $state(false);
	let sortKey = $state<'name' | 'size' | 'modTime'>('name');
	let sortAsc = $state(true);
	let active = $state(0);
	let tbody: HTMLTableSectionElement | undefined = $state();

	let editorOpen = $state(false);
	let editorPath = $state('');
	let nameOpen = $state(false);
	let nameMode = $state<'mkdir' | 'file' | 'rename'>('mkdir');
	let nameEntry = $state<FileEntry | undefined>();
	let deleteOpen = $state(false);
	let deleteEntry = $state<FileEntry | undefined>();
	let overwriteOpen = $state(false);
	let pendingFiles = $state<File[]>([]);
	let dragging = $state(0);
	let upload = $state<{ names: string; loaded: number; total: number } | undefined>();
	let uploadAbort: AbortController | undefined;
	let fileInput: HTMLInputElement | undefined = $state();

	const isVolume = $derived(target.kind === 'volume');
	const permitted = $derived(session.canEnv('file:write', target.envId));
	const readOnly = $derived(listing?.readOnly ?? false);
	const canWrite = $derived(permitted && !readOnly);
	const canDeleteRename = $derived(canWrite && (listing?.deleteRenameSupported ?? isVolume));
	const writeHint = $derived(
		!permitted ? m.files_no_write_permission() : readOnly ? m.files_read_only_hint() : undefined
	);
	const deleteRenameHint = $derived(
		writeHint ?? (canDeleteRename ? undefined : m.files_container_no_delete_rename())
	);
	const maxUpload = $derived(listing?.limits.maxUploadBytes ?? 0);
	const maxEdit = $derived(listing?.limits.maxEditBytes ?? 1 << 20);

	const entries = $derived.by(() => {
		const list = [...(listing?.entries ?? [])];
		const rank = (e: FileEntry) => (e.type === 'dir' ? 0 : 1);
		list.sort((a, b) => {
			const d = rank(a) - rank(b);
			if (d !== 0) return d;
			let c = 0;
			if (sortKey === 'size') c = a.size - b.size;
			else if (sortKey === 'modTime') c = Date.parse(a.modTime) - Date.parse(b.modTime);
			if (c === 0) c = a.name.localeCompare(b.name);
			return sortAsc ? c : -c;
		});
		return list;
	});
	const names = $derived((listing?.entries ?? []).map((e) => e.name));
	const segments = $derived(pathSegments(path));
	const collisions = $derived(
		pendingFiles.filter((f) => names.includes(f.name)).map((f) => f.name)
	);

	async function load(p = path) {
		loading = true;
		try {
			const l = await listFiles(target, p);
			listing = l;
			path = l.path;
			pathInput = l.path;
			failure = '';
			active = Math.min(active, Math.max(0, l.entries.length - 1));
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			loading = false;
		}
	}

	// Load again only when the target really changes: parents may pass a new
	// object with the same values on every refresh.
	const targetKey = $derived(`${target.kind}\u0000${target.envId}\u0000${target.id}`);
	$effect(() => {
		void targetKey;
		untrack(() => load());
	});

	async function navigate(p: string) {
		const next = normalizePath(p);
		const before = path;
		active = 0;
		await load(next);
		if (failure) return;
		if (path !== before) onpathchange?.(path);
		await tick();
		focusRow(0, false);
	}

	function submitPath(e: SubmitEvent) {
		e.preventDefault();
		void navigate(pathInput);
	}

	function sortBy(key: typeof sortKey) {
		if (sortKey === key) sortAsc = !sortAsc;
		else {
			sortKey = key;
			sortAsc = key === 'name';
		}
	}

	function ariaSort(key: typeof sortKey): 'none' | 'ascending' | 'descending' {
		if (sortKey !== key) return 'none';
		return sortAsc ? 'ascending' : 'descending';
	}

	/** Absolute path a symlink points to (relative targets are resolved against its directory). */
	function linkPath(e: FileEntry): string | undefined {
		if (!e.linkTarget) return undefined;
		return normalizePath(
			e.linkTarget.startsWith('/') ? e.linkTarget : joinPath(parentPath(e.path), e.linkTarget)
		);
	}

	function canOpenText(e: FileEntry) {
		return e.type === 'file' && e.size <= maxEdit;
	}

	function activate(e: FileEntry) {
		if (e.type === 'dir') void navigate(e.path);
		else if (e.type === 'symlink') {
			const t = linkPath(e);
			if (t) void navigate(t);
		} else if (e.type === 'file') {
			if (canOpenText(e)) openEditor(e.path);
			else startDownload(target, e.path);
		}
	}

	function openEditor(p: string) {
		editorPath = p;
		editorOpen = true;
	}

	function focusRow(i: number, scroll = true) {
		if (!entries.length) return;
		active = Math.max(0, Math.min(i, entries.length - 1));
		const row = tbody?.querySelectorAll<HTMLElement>('tr[data-row]')[active];
		row?.focus({ preventScroll: !scroll });
	}

	// Rows use a roving tabindex: arrows move, Enter opens, Backspace goes up,
	// Delete deletes and F2 renames (volumes only).
	function onRowKey(e: KeyboardEvent, entry: FileEntry, i: number) {
		if (e.target !== e.currentTarget) return;
		switch (e.key) {
			case 'ArrowDown':
				focusRow(i + 1);
				break;
			case 'ArrowUp':
				focusRow(i - 1);
				break;
			case 'Home':
				focusRow(0);
				break;
			case 'End':
				focusRow(entries.length - 1);
				break;
			case 'Enter':
				activate(entry);
				break;
			case 'Backspace':
				if (path !== '/') void navigate(parentPath(path));
				break;
			case 'Delete':
				if (canDeleteRename) askDelete(entry);
				break;
			case 'F2':
				if (canDeleteRename) askName('rename', entry);
				break;
			default:
				return;
		}
		e.preventDefault();
	}

	function askName(mode: typeof nameMode, entry?: FileEntry) {
		nameMode = mode;
		nameEntry = entry;
		nameOpen = true;
	}

	function askDelete(entry: FileEntry) {
		deleteEntry = entry;
		deleteOpen = true;
	}

	async function submitName(name: string) {
		const p = joinPath(path, name);
		if (nameMode === 'mkdir') {
			await makeDirectory(target, p);
			toasts.success(m.files_folder_created({ name }));
		} else if (nameMode === 'file') {
			await writeFile(target, p, '');
			toasts.success(m.files_file_created({ name }));
			openEditor(p);
		} else if (nameEntry) {
			await renameFile(target, nameEntry.path, p);
			toasts.success(m.files_renamed({ from: nameEntry.name, to: name }));
		}
		await load();
	}

	async function confirmDelete() {
		const e = deleteEntry;
		if (!e) return;
		deleteOpen = false;
		try {
			await deleteFile(target, e.path);
			toasts.success(m.files_deleted({ name: e.name }));
		} catch (err) {
			toasts.error(m.files_delete_failed({ name: e.name }), errorMessage(err));
		}
		await load();
	}

	function chooseFiles(list: FileList | null | undefined) {
		const files = Array.from(list ?? []);
		if (!files.length || !canWrite) return;
		const total = files.reduce((n, f) => n + f.size, 0);
		if (maxUpload > 0 && total > maxUpload) {
			toasts.error(m.files_upload_too_large({ max: formatBytes(maxUpload) }));
			if (fileInput) fileInput.value = '';
			return;
		}
		pendingFiles = files;
		if (files.some((f) => names.includes(f.name))) overwriteOpen = true;
		else void startUpload();
	}

	async function startUpload() {
		overwriteOpen = false;
		const files = pendingFiles;
		pendingFiles = [];
		if (fileInput) fileInput.value = '';
		if (!files.length) return;
		const total = files.reduce((n, f) => n + f.size, 0);
		upload = {
			names:
				files.length === 1 ? (files[0]?.name ?? '') : m.files_upload_many({ count: files.length }),
			loaded: 0,
			total
		};
		const abort = new AbortController();
		uploadAbort = abort;
		try {
			const done = await uploadFiles(
				target,
				path,
				files,
				(loaded, t) => {
					if (upload) upload = { ...upload, loaded, total: t };
				},
				abort.signal
			);
			toasts.success(m.files_uploaded({ count: done.length }));
		} catch (err) {
			toasts.error(m.files_upload_failed(), errorMessage(err));
		} finally {
			upload = undefined;
			uploadAbort = undefined;
		}
		await load();
	}

	function hasFiles(e: DragEvent) {
		return e.dataTransfer?.types.includes('Files') ?? false;
	}

	function onDragEnter(e: DragEvent) {
		if (!hasFiles(e) || !canWrite) return;
		e.preventDefault();
		dragging++;
	}

	function onDragOver(e: DragEvent) {
		if (!hasFiles(e) || !canWrite) return;
		e.preventDefault();
		if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
	}

	function onDragLeave(e: DragEvent) {
		if (!hasFiles(e) || !canWrite) return;
		dragging = Math.max(0, dragging - 1);
	}

	function onDrop(e: DragEvent) {
		if (!hasFiles(e) || !canWrite) return;
		e.preventDefault();
		dragging = 0;
		chooseFiles(e.dataTransfer?.files);
	}

	function iconFor(e: FileEntry) {
		switch (e.type) {
			case 'dir':
				return Folder;
			case 'symlink':
				return FileSymlink;
			case 'other':
				return FileQuestionMark;
			default:
				return canOpenText(e) ? FileText : FileIcon;
		}
	}

	function typeLabel(e: FileEntry) {
		switch (e.type) {
			case 'dir':
				return m.files_type_dir();
			case 'symlink':
				return m.files_type_symlink();
			case 'other':
				return m.files_type_other();
			default:
				return m.files_type_file();
		}
	}

	const nameTitle = $derived(
		nameMode === 'mkdir'
			? m.files_new_folder()
			: nameMode === 'file'
				? m.files_new_file()
				: m.files_rename_title({ name: nameEntry?.name ?? '' })
	);
</script>

{#snippet sortHeader(key: 'name' | 'size' | 'modTime', label: string, right = false)}
	<button
		type="button"
		class="flex items-center gap-1 tracking-[inherit] uppercase {right ? 'ml-auto' : ''}"
		onclick={() => sortBy(key)}
	>
		{label}
		{#if sortKey === key}
			{@const Icon = sortAsc ? ChevronUp : ChevronDown}
			<Icon class="size-3.5" aria-hidden="true" />
		{/if}
	</button>
{/snippet}

<section
	class="flex flex-col gap-3"
	aria-label={m.files_region_label()}
	ondragenter={onDragEnter}
	ondragover={onDragOver}
	ondragleave={onDragLeave}
	ondrop={onDrop}
>
	<div class="flex flex-wrap items-center gap-2">
		<form class="flex min-w-64 flex-1 items-center gap-2" onsubmit={submitPath}>
			<button
				type="button"
				class="btn btn-secondary h-[38px] px-2.5"
				disabled={path === '/' || loading}
				aria-label={m.files_up()}
				title={m.files_up()}
				onclick={() => navigate(parentPath(path))}
			>
				<ArrowUp class="size-4" aria-hidden="true" />
			</button>
			<label for="{uid}-path" class="sr-only">{m.files_path_label()}</label>
			<input
				id="{uid}-path"
				class="input flex-1 font-mono text-[13px]"
				bind:value={pathInput}
				autocomplete="off"
				spellcheck="false"
			/>
			<button type="submit" class="btn btn-secondary h-[38px]">{m.files_go()}</button>
			<button
				type="button"
				class="btn btn-ghost h-[38px] px-2.5"
				aria-label={m.files_refresh()}
				title={m.files_refresh()}
				disabled={loading}
				onclick={() => load()}
			>
				<RefreshCw class="size-4 {loading ? 'animate-spin' : ''}" aria-hidden="true" />
			</button>
		</form>
		<div class="flex flex-wrap items-center gap-2">
			<button
				type="button"
				class="btn btn-secondary h-[38px]"
				disabled={!canWrite}
				title={writeHint}
				onclick={() => askName('mkdir')}
			>
				<FolderPlus class="size-4" aria-hidden="true" />{m.files_new_folder()}
			</button>
			<button
				type="button"
				class="btn btn-secondary h-[38px]"
				disabled={!canWrite}
				title={writeHint}
				onclick={() => askName('file')}
			>
				<FilePlus class="size-4" aria-hidden="true" />{m.files_new_file()}
			</button>
			<button
				type="button"
				class="btn btn-primary h-[38px]"
				disabled={!canWrite || !!upload}
				title={writeHint ?? m.files_upload_hint({ max: formatBytes(maxUpload) })}
				onclick={() => fileInput?.click()}
			>
				<Upload class="size-4" aria-hidden="true" />{m.files_upload()}
			</button>
			<input
				bind:this={fileInput}
				type="file"
				multiple
				class="hidden"
				tabindex="-1"
				aria-hidden="true"
				onchange={(e) => chooseFiles(e.currentTarget.files)}
			/>
		</div>
	</div>

	<nav aria-label={m.files_breadcrumb_label()} class="flex flex-wrap items-center gap-1 text-sm">
		{#each segments as s, i (s.path)}
			{#if i > 1}<span class="text-ink-faint" aria-hidden="true">/</span>{/if}
			{#if i === segments.length - 1}
				<span class="rounded px-1.5 py-0.5 font-mono font-semibold" aria-current="location">
					{s.name}
				</span>
			{:else}
				<button
					type="button"
					class="rounded px-1.5 py-0.5 font-mono text-brand-blue hover:bg-select"
					onclick={() => navigate(s.path)}
				>
					{s.name}
				</button>
			{/if}
		{/each}
		{#if canWrite && maxUpload > 0}
			<span class="ml-auto text-xs text-ink-faint">
				{m.files_upload_limit({ max: formatBytes(maxUpload) })}
			</span>
		{/if}
	</nav>

	{#if readOnly}
		<Notice kind="info">{m.files_read_only_hint()}</Notice>
	{:else if !isVolume}
		<p class="text-[13px] text-ink-muted">{m.files_container_hint()}</p>
	{/if}
	{#if failure}
		<Notice kind="error" title={m.files_load_failed()}>{failure}</Notice>
	{/if}
	{#if listing?.truncated}
		<Notice kind="warning" title={m.files_truncated_title()}>
			{m.files_truncated_hint({ count: formatNumber(listing.entries.length) })}
		</Notice>
	{/if}
	{#if upload}
		<div class="card flex flex-col gap-2 px-4 py-3" role="status">
			<div class="flex items-center justify-between gap-3 text-sm">
				<span class="truncate">{m.files_uploading({ name: upload.names })}</span>
				<button type="button" class="btn btn-ghost btn-sm" onclick={() => uploadAbort?.abort()}>
					{m.common_cancel()}
				</button>
			</div>
			<progress
				class="h-2 w-full accent-brand-blue"
				max={upload.total || 1}
				value={upload.loaded}
				aria-label={m.files_upload_progress()}
			></progress>
			<span class="text-xs text-ink-muted tabular-nums">
				{formatBytes(upload.loaded)} / {formatBytes(upload.total)}
			</span>
		</div>
	{/if}

	<div class="card relative overflow-x-auto">
		{#if !listing && loading}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else if listing}
			<table class="data-table min-w-[760px]">
				<caption class="sr-only">{m.files_table_caption({ path })}</caption>
				<thead>
					<tr>
						<th scope="col" aria-sort={ariaSort('name')}>
							{@render sortHeader('name', m.col_name())}
						</th>
						<th scope="col" class="text-right" aria-sort={ariaSort('size')}>
							{@render sortHeader('size', m.files_col_size(), true)}
						</th>
						<th scope="col">{m.files_col_mode()}</th>
						<th scope="col" aria-sort={ariaSort('modTime')}>
							{@render sortHeader('modTime', m.files_col_modified())}
						</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody bind:this={tbody}>
					{#each entries as e, i (e.path)}
						{@const Icon = iconFor(e)}
						<tr
							data-row
							tabindex={i === active ? 0 : -1}
							class="outline-offset-[-2px] hover:bg-line-soft focus:bg-select"
							aria-label="{e.name}, {typeLabel(e)}"
							onkeydown={(ev) => onRowKey(ev, e, i)}
							onfocus={() => (active = i)}
							ondblclick={() => activate(e)}
						>
							<td class="max-w-[28rem]">
								<div class="flex min-w-0 items-center gap-2">
									<Icon
										class="size-4 shrink-0 {e.type === 'dir'
											? 'text-brand-blue'
											: 'text-ink-faint'}"
										aria-hidden="true"
									/>
									{#if e.type === 'other'}
										<span class="truncate font-mono text-[13px]" title={e.name}>{e.name}</span>
									{:else}
										<button
											type="button"
											tabindex="-1"
											class="truncate text-left font-mono text-[13px] font-semibold text-brand-blue hover:underline"
											title={e.name}
											onclick={() => activate(e)}
										>
											{e.name}
										</button>
									{/if}
									{#if e.linkTarget}
										<span class="truncate font-mono text-xs text-ink-faint" title={e.linkTarget}>
											→ {e.linkTarget}
										</span>
									{/if}
								</div>
							</td>
							<td class="text-right whitespace-nowrap tabular-nums">
								{e.type === 'dir' ? '–' : formatBytes(e.size)}
							</td>
							<td class="font-mono text-xs whitespace-nowrap">{e.mode}</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={e.modTime} title={formatDateTime(e.modTime)}>
									{formatRelative(e.modTime)}
								</time>
							</td>
							<td class="w-40 text-right whitespace-nowrap">
								<div class="flex justify-end gap-0.5">
									{#if canOpenText(e)}
										<button
											type="button"
											tabindex="-1"
											class="btn-ghost grid size-8 place-items-center rounded-md"
											aria-label={m.files_open_label({ name: e.name })}
											title={m.files_open()}
											onclick={() => openEditor(e.path)}
										>
											<FilePen class="size-4" aria-hidden="true" />
										</button>
									{/if}
									{#if e.type === 'file' || e.type === 'dir'}
										<button
											type="button"
											tabindex="-1"
											class="btn-ghost grid size-8 place-items-center rounded-md"
											aria-label={m.files_download_label({ name: e.name })}
											title={e.type === 'dir' ? m.files_download_dir() : m.files_download()}
											onclick={() => startDownload(target, e.path)}
										>
											<Download class="size-4" aria-hidden="true" />
										</button>
									{/if}
									<button
										type="button"
										tabindex="-1"
										class="btn-ghost grid size-8 place-items-center rounded-md disabled:opacity-40"
										aria-label={m.files_rename_label({ name: e.name })}
										title={deleteRenameHint ?? m.files_rename()}
										disabled={!canDeleteRename}
										onclick={() => askName('rename', e)}
									>
										<TextCursorInput class="size-4" aria-hidden="true" />
									</button>
									<button
										type="button"
										tabindex="-1"
										class="btn-ghost grid size-8 place-items-center rounded-md text-danger-ink disabled:opacity-40"
										aria-label={m.files_delete_label({ name: e.name })}
										title={deleteRenameHint ?? m.common_delete()}
										disabled={!canDeleteRename}
										onclick={() => askDelete(e)}
									>
										<Trash2 class="size-4" aria-hidden="true" />
									</button>
								</div>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="5" class="py-10 text-center text-ink-muted">{m.files_empty()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
			<div
				class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.files_count({ count: listing.entries.length })}</span>
				<span>{m.files_keyboard_hint()}</span>
			</div>
		{/if}
		{#if dragging > 0}
			<div
				class="pointer-events-none absolute inset-0 grid place-items-center rounded-(--radius-card) border-2 border-dashed border-brand-blue bg-select/90 text-sm font-semibold text-brand-blue"
			>
				{m.files_drop_here({ path })}
			</div>
		{/if}
	</div>
</section>

<FileEditorDialog
	bind:open={editorOpen}
	{target}
	path={editorPath}
	{canWrite}
	{writeHint}
	onsaved={() => load()}
/>

<FileNameDialog
	bind:open={nameOpen}
	title={nameTitle}
	description={path}
	initial={nameMode === 'rename' ? (nameEntry?.name ?? '') : ''}
	confirmLabel={nameMode === 'rename' ? m.files_rename() : m.files_create()}
	taken={names}
	onsubmit={submitName}
/>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.files_delete_title({ name: deleteEntry?.name ?? '' })}
	description={deleteEntry?.type === 'dir'
		? m.files_delete_dir_description({ path: deleteEntry?.path ?? '' })
		: m.files_delete_description({ path: deleteEntry?.path ?? '' })}
	confirmLabel={m.common_delete()}
	danger
	onconfirm={confirmDelete}
/>

<ConfirmDialog
	bind:open={overwriteOpen}
	title={m.files_overwrite_title()}
	description={m.files_overwrite_description({ names: collisions.join(', ') })}
	confirmLabel={m.files_overwrite_confirm()}
	danger
	onconfirm={startUpload}
/>
