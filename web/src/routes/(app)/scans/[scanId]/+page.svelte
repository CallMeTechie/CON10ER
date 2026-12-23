<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		Bot,
		Check,
		ChevronDown,
		ChevronLeft,
		ChevronRight,
		Download,
		ExternalLink,
		FileCode,
		FileJson,
		FileSpreadsheet,
		FileText,
		Trash2
	} from '@lucide/svelte';
	import AssessmentCard from '#lib/components/AssessmentCard.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { ApiFailure, api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		SEVERITIES,
		jobHref,
		runDuration,
		safeUrl,
		scannerLabel,
		scanStatusLabel,
		scanStatusTone,
		severityLabel,
		severityTone,
		type ScanDetail,
		type Severity
	} from '#lib/jobs.ts';
	import {
		copyScanMarkdown,
		downloadScanExport,
		type ScanExportFilter,
		type ScanExportFormat
	} from '#lib/scanexport.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	const scanId = $derived(page.params.scanId ?? '');
	const PAGE_SIZE = 100;

	let detail = $state<ScanDetail | undefined>();
	let environment = $state<Environment | undefined>();
	let failure = $state('');
	let notFound = $state(false);
	let loading = $state(false);
	let minSeverity = $state<Severity | ''>('');
	let fixableOnly = $state(false);
	let query = $state('');
	let appliedQuery = $state('');
	let offset = $state(0);
	let deleteOpen = $state(false);
	let deleting = $state(false);

	const run = $derived(detail?.run);

	useBreadcrumbs(() => [
		{ label: m.scans_title(), href: '/scans' },
		{ label: run?.image ?? scanId.slice(0, 8) }
	]);

	// Debounce the search box.
	$effect(() => {
		const q = query.trim();
		const t = setTimeout(() => {
			if (q !== appliedQuery) {
				appliedQuery = q;
				offset = 0;
			}
		}, 300);
		return () => clearTimeout(t);
	});

	$effect(() => {
		const params = {
			scanId,
			severity: minSeverity || undefined,
			fixable: fixableOnly || undefined,
			q: appliedQuery || undefined,
			offset
		};
		let stale = false;
		let timer: ReturnType<typeof setTimeout> | undefined;
		const load = async () => {
			loading = true;
			try {
				const d = await call(
					api.GET('/scans/{scanId}', {
						params: {
							path: { scanId: params.scanId },
							query: {
								severity: params.severity,
								fixable: params.fixable,
								q: params.q,
								limit: PAGE_SIZE,
								offset: params.offset
							}
						}
					})
				);
				if (stale) return;
				detail = d;
				failure = '';
				if (!environment || environment.id !== d.run.environmentId) {
					environment = (await call(api.GET('/environments')).catch(() => [])).find(
						(e) => e.id === d.run.environmentId
					);
				}
				// A running scan gets its findings when it finishes.
				if (d.run.status === 'running' && !stale) timer = setTimeout(load, 3000);
			} catch (err) {
				if (stale) return;
				notFound = err instanceof ApiFailure && err.status === 404;
				failure = errorMessage(err);
			} finally {
				if (!stale) loading = false;
			}
		};
		void load();
		return () => {
			stale = true;
			clearTimeout(timer);
		};
	});

	const canDelete = $derived(!!run && session.canEnv('scan:run', run.environmentId));

	async function remove() {
		if (!run) return;
		deleting = true;
		try {
			await call(api.DELETE('/scans/{scanId}', { params: { path: { scanId: run.id } } }));
			toasts.success(m.scans_deleted({ image: run.image }));
			await goto('/scans');
		} catch (err) {
			toasts.error(m.scans_delete_failed(), errorMessage(err));
		} finally {
			deleting = false;
		}
	}

	// Export (0.7.2): every finding, or only those the filters above select.
	const filterActive = $derived(!!minSeverity || fixableOnly || !!appliedQuery);
	let exportFiltered = $state(true);
	let exporting = $state(false);
	let copied = $state(false);
	let copyTimer: ReturnType<typeof setTimeout> | undefined;
	$effect(() => () => clearTimeout(copyTimer));

	function exportFilter(): ScanExportFilter {
		if (!filterActive || !exportFiltered) return {};
		return {
			severity: minSeverity || undefined,
			fixable: fixableOnly || undefined,
			q: appliedQuery || undefined
		};
	}

	async function exportAs(format: ScanExportFormat) {
		if (!run) return;
		exporting = true;
		try {
			const name = await downloadScanExport(run.id, format, exportFilter());
			toasts.success(m.scanx_downloaded({ name }));
		} catch (err) {
			toasts.error(m.scanx_failed(), errorMessage(err));
		} finally {
			exporting = false;
		}
	}

	async function copyForAI() {
		if (!run) return;
		exporting = true;
		try {
			await copyScanMarkdown(run.id, exportFilter());
			copied = true;
			clearTimeout(copyTimer);
			copyTimer = setTimeout(() => (copied = false), 2500);
			toasts.success(m.scanx_copied());
		} catch (err) {
			toasts.error(m.scanx_copy_failed(), errorMessage(err));
		} finally {
			exporting = false;
		}
	}

	const exportItems = $derived<MenuEntry[]>([
		{ label: m.scanx_fmt_md(), icon: FileText, onselect: () => void exportAs('md') },
		{ label: m.scanx_fmt_json(), icon: FileJson, onselect: () => void exportAs('json') },
		{ label: m.scanx_fmt_csv(), icon: FileSpreadsheet, onselect: () => void exportAs('csv') },
		{ label: m.scanx_fmt_sarif(), icon: FileCode, onselect: () => void exportAs('sarif') }
	]);

	const total = $derived(detail?.findingsTotal ?? 0);
	const shown = $derived(detail?.findings.length ?? 0);
</script>

<svelte:head><title>{run?.image ?? m.scans_title()} · CON10ER</title></svelte:head>

{#if !detail || !run}
	{#if failure}
		<Notice kind="error" title={notFound ? m.scans_not_found() : m.scans_load_failed()}>
			{failure}
			<a href="/scans" class="ml-1 font-semibold text-brand-blue underline">{m.scans_back()}</a>
		</Notice>
	{:else}
		<Spinner label={m.common_loading()} />
	{/if}
{:else}
	<div class="flex flex-col gap-5">
		<div class="flex flex-wrap items-start justify-between gap-4">
			<div class="flex min-w-0 flex-col gap-2">
				<div class="flex flex-wrap items-center gap-3">
					<h1 class="font-mono text-[22px] leading-tight font-bold break-all">{run.image}</h1>
					<StatusChip tone={scanStatusTone(run.status)} label={scanStatusLabel(run.status)} />
				</div>
				<p class="text-sm text-ink-muted">
					{m.scans_on_host({ host: environment?.name ?? run.environmentId })} ·
					{scannerLabel(run.scanner)}{run.scannerVersion ? ` ${run.scannerVersion}` : ''} ·
					{formatDateTime(run.startedAt)}
				</p>
			</div>
			<div class="flex flex-wrap items-center gap-2">
				{#if run.status === 'succeeded'}
					<button
						type="button"
						class="btn btn-secondary"
						disabled={exporting}
						title={m.scanx_copy_hint()}
						onclick={copyForAI}
					>
						{#if copied}
							<Check class="size-4" aria-hidden="true" />{m.scanx_copied_short()}
						{:else}
							<Bot class="size-4" aria-hidden="true" />{m.scanx_copy()}
						{/if}
					</button>
					<Menu label={m.scanx_menu_label()} items={exportItems} triggerClass="btn btn-secondary">
						{#snippet header()}
							<p class="px-3 pt-2 pb-1 text-xs text-ink-muted">
								{filterActive && exportFiltered ? m.scanx_scope_filtered() : m.scanx_scope_all()}
							</p>
						{/snippet}
						{#snippet trigger()}
							<Download class="size-4" aria-hidden="true" />{m.scanx_export()}
							<ChevronDown class="size-3.5" aria-hidden="true" />
						{/snippet}
					</Menu>
				{/if}
				{#if canDelete && run.status !== 'running'}
					<button
						type="button"
						class="btn btn-ghost text-danger-ink"
						onclick={() => (deleteOpen = true)}
					>
						<Trash2 class="size-4" aria-hidden="true" />{m.common_delete()}
					</button>
				{/if}
			</div>
		</div>
		<span class="sr-only" aria-live="polite">{copied ? m.scanx_copied() : ''}</span>

		{#if failure}
			<Notice kind="warning" title={m.detail_refresh_failed()}>{failure}</Notice>
		{/if}
		{#if run.status === 'failed'}
			<Notice kind="error" title={m.scans_failed_title()}>
				<span class="break-words whitespace-pre-wrap">{run.error ?? ''}</span>
			</Notice>
		{:else if run.status === 'running'}
			<Notice kind="info">{m.scans_running()}</Notice>
		{/if}

		{#if run.status === 'succeeded'}
			<section aria-labelledby="scan-summary" class="flex flex-col gap-3">
				<h2 id="scan-summary" class="sr-only">{m.scans_summary()}</h2>
				<ul class="grid grid-cols-2 gap-3 sm:grid-cols-3 @main-xl:grid-cols-6">
					{#each SEVERITIES as s (s)}
						<li
							class="card flex flex-col gap-1 px-3 py-4 [&>span:first-child]:tracking-normal [&>span:first-child]:normal-case"
						>
							<StatusChip small tone={severityTone(s)} label={severityLabel(s)} />
							<span class="font-display text-2xl font-bold tabular-nums">
								{run.summary.bySeverity[s]}
							</span>
							<span class="text-xs text-ink-muted">
								{m.scans_fixable_count({ count: run.summary.fixableBySeverity[s] })}
							</span>
						</li>
					{/each}
				</ul>
				<p class="text-sm text-ink-muted">
					{m.scans_total_line({ total: run.summary.total, fixable: run.summary.fixable })}
				</p>
			</section>
			<AssessmentCard
				kind="scan"
				id={run.id}
				question={m.assess_question_image({ image: run.image, id: run.id })}
			/>
		{/if}

		<section class="card p-5" aria-labelledby="scan-facts">
			<h2 id="scan-facts" class="sr-only">{m.jobs_facts()}</h2>
			<dl class="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-2 @main-lg:grid-cols-4">
				<div>
					<dt class="label-caps">{m.scans_field_scanner()}</dt>
					<dd class="mt-1">
						{scannerLabel(run.scanner)}{run.scannerVersion ? ` ${run.scannerVersion}` : ''}
					</dd>
				</div>
				<div>
					<dt class="label-caps">{m.scans_db_version()}</dt>
					<dd class="mt-1 break-all">{run.dbVersion ?? '–'}</dd>
				</div>
				<div>
					<dt class="label-caps">{m.jobs_col_duration()}</dt>
					<dd class="mt-1">{runDuration(run)}</dd>
				</div>
				<div>
					<dt class="label-caps">{m.jobs_col_actor()}</dt>
					<dd class="mt-1">
						{run.createdBy ?? '–'}
						{#if run.jobId}
							<a href={jobHref(run.jobId)} class="ml-1 text-brand-blue hover:underline">
								{m.scans_view_job()}
							</a>
						{/if}
					</dd>
				</div>
				<div class="sm:col-span-2">
					<dt class="label-caps">{m.scans_image_id()}</dt>
					<dd class="mt-1 font-mono text-xs break-all text-ink-muted">{run.imageId ?? '–'}</dd>
				</div>
				<div class="sm:col-span-2">
					<dt class="label-caps">{m.scans_digest()}</dt>
					<dd class="mt-1 font-mono text-xs break-all text-ink-muted">{run.imageDigest ?? '–'}</dd>
				</div>
				{#if run.scannerImage}
					<div class="sm:col-span-2">
						<dt class="label-caps">{m.scans_scanner_image()}</dt>
						<dd class="mt-1 font-mono text-xs break-all text-ink-muted">{run.scannerImage}</dd>
					</div>
				{/if}
			</dl>
		</section>

		{#if run.status === 'succeeded'}
			<section class="flex flex-col gap-3" aria-labelledby="scan-findings">
				<h2 id="scan-findings" class="font-display text-lg font-semibold">{m.scans_findings()}</h2>
				<div class="flex flex-wrap items-center gap-3">
					<label class="flex items-center gap-2 text-sm">
						<span class="font-medium">{m.scans_min_severity()}</span>
						<select class="input h-9 w-auto" bind:value={minSeverity} onchange={() => (offset = 0)}>
							<option value="">{m.scans_all_severities()}</option>
							{#each SEVERITIES.filter((s) => s !== 'unknown') as s (s)}
								<option value={s}>{m.scans_at_least({ severity: severityLabel(s) })}</option>
							{/each}
						</select>
					</label>
					<label class="flex items-center gap-2 text-sm">
						<input
							type="checkbox"
							class="size-4 accent-brand-blue"
							bind:checked={fixableOnly}
							onchange={() => (offset = 0)}
						/>
						{m.scans_fixable_only()}
					</label>
					<SearchField
						bind:value={query}
						label={m.scans_search_label()}
						placeholder={m.scans_search_placeholder()}
					/>
					{#if loading}<Spinner label={m.common_loading()} />{/if}
					{#if filterActive}
						<label class="ml-auto flex items-center gap-2 text-sm">
							<input
								type="checkbox"
								class="size-4 accent-brand-blue"
								bind:checked={exportFiltered}
							/>
							{m.scanx_only_filtered()}
						</label>
					{/if}
				</div>
				<div class="card relative overflow-x-auto">
					<table class="data-table min-w-[1000px]">
						<caption class="sr-only">{m.scans_findings()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.scans_col_severity()}</th>
								<th scope="col">{m.scans_col_vuln()}</th>
								<th scope="col">{m.scans_col_package()}</th>
								<th scope="col">{m.scans_col_installed()}</th>
								<th scope="col">{m.scans_col_fixed()}</th>
								<th scope="col">{m.scans_col_title()}</th>
							</tr>
						</thead>
						<tbody>
							{#each detail.findings as f, i (`${f.vulnId}|${f.pkgName}|${f.installedVersion}|${i}`)}
								{@const url = safeUrl(f.url)}
								<tr>
									<td>
										<StatusChip
											small
											tone={severityTone(f.severity)}
											label={severityLabel(f.severity)}
										/>
									</td>
									<td class="font-mono text-[13px] whitespace-nowrap">
										{#if url}
											<a
												href={url}
												target="_blank"
												rel="noopener noreferrer"
												class="inline-flex items-center gap-1 text-brand-blue hover:underline"
											>
												{f.vulnId}<ExternalLink class="size-3" aria-hidden="true" />
												<span class="sr-only">{m.scans_opens_new_tab()}</span>
											</a>
										{:else}
											{f.vulnId}
										{/if}
									</td>
									<td>
										<div class="font-mono text-[13px] font-semibold break-all">{f.pkgName}</div>
										<div class="text-xs text-ink-faint">{f.pkgType}</div>
										{#if f.location}
											<div
												class="font-mono text-[11px] break-words text-ink-faint"
												title={m.scanx_location()}
											>
												{#each m
													.scanx_in({ location: f.location })
													.split('/') as part, i (i)}{#if i > 0}/<wbr />{/if}{part}{/each}
											</div>
										{/if}
									</td>
									<td class="font-mono text-xs break-all">{f.installedVersion}</td>
									<td class="font-mono text-xs break-all">
										{#if f.fixedVersion}
											<span class="text-success-ink">{f.fixedVersion}</span>
										{:else}
											<span class="text-ink-faint">{m.scans_no_fix()}</span>
										{/if}
									</td>
									<td class="max-w-96 text-[13px] text-ink-muted">
										<span class="line-clamp-2" title={f.title}>{f.title ?? '–'}</span>
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="6" class="py-10 text-center text-ink-muted">
										{run.summary.total === 0 ? m.scans_no_findings() : m.scans_findings_no_match()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
					<div
						class="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
					>
						<span>
							{m.scans_range({ from: shown ? offset + 1 : 0, to: offset + shown, total })}
						</span>
						<div class="flex gap-2">
							<button
								type="button"
								class="btn btn-secondary btn-sm"
								disabled={offset === 0 || loading}
								onclick={() => (offset = Math.max(0, offset - PAGE_SIZE))}
							>
								<ChevronLeft class="size-3.5" aria-hidden="true" />{m.scans_prev()}
							</button>
							<button
								type="button"
								class="btn btn-secondary btn-sm"
								disabled={offset + shown >= total || loading}
								onclick={() => (offset += PAGE_SIZE)}
							>
								{m.scans_next()}<ChevronRight class="size-3.5" aria-hidden="true" />
							</button>
						</div>
					</div>
				</div>
			</section>
		{/if}
	</div>

	<ConfirmDialog
		bind:open={deleteOpen}
		title={m.scans_delete_title({ image: run.image })}
		description={m.scans_delete_description()}
		confirmLabel={m.common_delete()}
		danger
		busy={deleting}
		onconfirm={remove}
	/>
{/if}
