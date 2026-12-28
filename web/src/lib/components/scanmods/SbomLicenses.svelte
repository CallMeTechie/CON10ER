<script lang="ts">
	import FilterSelect from './FilterSelect.svelte';
	import { page } from '$app/state';
	import { ChevronLeft, ChevronRight, Download, Layers, TriangleAlert } from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type ModuleRun,
		type SbomPackagePage
	} from '#lib/api/client.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { downloadModuleExport } from '#lib/scanmods.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatNumber, formatRelative, m } from '#lib/i18n.ts';

	let { report = $bindable() }: { report?: ModuleRun | undefined } = $props();

	const PAGE = 10;
	let data = $state<SbomPackagePage | undefined>();
	let failure = $state('');
	let stack = $state(page.url.searchParams.get('stack') ?? '');
	let image = $state('');
	let q = $state('');
	let offset = $state(0);

	async function load() {
		try {
			data = await call(
				api.GET('/scan-modules/sbom/packages', {
					params: {
						query: {
							stackId: stack || undefined,
							image: image || undefined,
							q: q.trim() || undefined,
							limit: PAGE,
							offset
						}
					}
				})
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 60_000);
	$effect(() => {
		void [stack, image, offset];
		void refresh();
	});
	$effect(() => {
		const v = q;
		const t = setTimeout(() => {
			if (v === q) {
				offset = 0;
				void refresh();
			}
		}, 350);
		return () => clearTimeout(t);
	});

	// All stacks with an SBOM (from an unfiltered call).
	let stacks = $state<{ id: string; name: string }[]>([]);
	$effect(() => {
		if (!data || stacks.length || stack) return;
		const list = data.runs
			.filter((r) => r.targetKind === 'stack')
			.map((r) => ({ id: r.targetId, name: r.targetName }));
		// A new empty list would run this effect again, without end.
		if (list.length) stacks = list;
	});
	$effect(() => {
		if (!stack && stacks[0]) stack = stacks[0].id;
	});
	const run = $derived(data?.runs[0]);
	$effect(() => {
		report = run;
	});
	const maxFam = $derived(Math.max(1, ...(data?.families ?? []).map((f) => f.count)));
	const famColor: Record<string, string> = {
		MIT: '#1F4B99',
		'GPL-2.0 / 3.0': '#5B8DEF',
		'Apache-2.0': '#14B8A6',
		BSD: '#8DB4F2',
		LGPL: '#A5E3F8',
		'Sonstige frei': '#C9D4E8',
		'Ohne Lizenzangabe': '#98A2B3',
		Prüfen: '#F59E0B'
	};
	function famLabel(f: string): string {
		switch (f) {
			case 'Sonstige frei':
				return m.sm_fam_other();
			case 'Ohne Lizenzangabe':
				return m.sm_fam_none();
			case 'Prüfen':
				return m.sm_fam_review();
		}
		return f;
	}

	async function exp(format: 'spdx' | 'cyclonedx') {
		if (!run) return;
		try {
			await downloadModuleExport(run.id, format);
		} catch (err) {
			toasts.error(m.sm_export_failed(), errorMessage(err));
		}
	}
	const stackName = $derived(stacks.find((s) => s.id === stack)?.name ?? '');
</script>

<div class="flex flex-col gap-3">
	<div class="flex flex-wrap items-center gap-2">
		<FilterSelect
			label={m.sm_f_stack()}
			bind:value={stack}
			onchange={() => ((image = ''), (offset = 0))}
		>
			{#each stacks as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
		</FilterSelect>
		<FilterSelect label={m.sm_f_image()} bind:value={image} onchange={() => (offset = 0)}>
			<option value="">{m.sm_f_images_all({ n: data?.images.length ?? 0 })}</option>
			{#each data?.images ?? [] as i (i)}<option value={i}>{i}</option>{/each}
		</FilterSelect>
		<SearchField bind:value={q} label={m.sm_f_search()} placeholder={m.sm_f_pkg_search()} />
		<span class="grow"></span>
		{#if data?.generatedAt}
			<span class="text-xs text-ink-faint">
				{m.sm_sbom_meta({
					n: formatNumber(data.packageCount),
					when: formatRelative(data.generatedAt)
				})}
			</span>
		{/if}
		<button
			type="button"
			class="btn btn-secondary btn-sm"
			disabled={!run}
			onclick={() => exp('spdx')}
		>
			<Download class="size-3.5" aria-hidden="true" />SPDX 2.3
		</button>
		<button
			type="button"
			class="btn btn-secondary btn-sm"
			disabled={!run}
			onclick={() => exp('cyclonedx')}
		>
			<Download class="size-3.5" aria-hidden="true" />CycloneDX 1.6
		</button>
	</div>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if !data}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else if data.runs.length === 0}
		<div class="card px-6 py-10 text-center text-sm text-ink-muted">{m.sm_no_runs()}</div>
	{:else}
		<div class="flex min-h-0 items-stretch gap-4">
			<section class="card flex min-w-0 flex-1 flex-col overflow-hidden">
				<table class="data-table">
					<caption class="sr-only">{m.sm_mod_sbom()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.sm_col_package()}</th>
							<th scope="col">{m.sm_col_version()}</th>
							<th scope="col">{m.sm_col_type()}</th>
							<th scope="col">{m.sm_col_license()}</th>
							<th scope="col">{m.sm_col_image()}</th>
						</tr>
					</thead>
					<tbody>
						{#each data.items as p, i (i)}
							<tr>
								<td><b class="text-[13px]">{p.name}</b></td>
								<td class="font-mono text-xs">{p.version}</td>
								<td>
									<span
										class="rounded-md border border-line bg-[#f4f6fa] px-1.5 py-px text-[11.5px]"
									>
										{p.type || '–'}
									</span>
								</td>
								<td class="text-[13px]">
									{#if p.licenseClass === 'review'}
										<span class="flex items-center gap-1.5 font-semibold text-[#92400e]">
											<TriangleAlert
												class="size-3.5 text-warning-ink"
												strokeWidth={2.2}
												aria-hidden="true"
											/>{p.licenses.join(' / ')}
										</span>
									{:else if p.licenses.length}
										<span title={p.licenses.join(' / ')}>
											{p.licenses.slice(0, 2).join(' / ')}{p.licenses.length > 2
												? ` +${p.licenses.length - 2}`
												: ''}
										</span>
									{:else}
										<span class="text-ink-faint">{m.sm_fam_none()}</span>
									{/if}
								</td>
								<td class="max-w-56 truncate text-xs text-ink-muted" title={p.image}>{p.image}</td>
							</tr>
						{:else}
							<tr>
								<td colspan="5" class="py-10 text-center text-ink-muted">
									{m.sm_empty_packages()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
				<div
					class="mt-auto flex items-center gap-2 border-t border-line-soft bg-[#fafbfd] px-3.5 py-2.5 text-xs text-ink-muted"
				>
					<span>
						{m.scans_range({
							from: data.items.length ? offset + 1 : 0,
							to: offset + data.items.length,
							total: data.total
						})}
					</span>
					<span class="grow"></span>
					<button
						type="button"
						class="btn btn-secondary btn-sm"
						disabled={offset === 0}
						onclick={() => (offset = Math.max(0, offset - PAGE))}
					>
						<ChevronLeft class="size-3.5" aria-hidden="true" />{m.scans_prev()}
					</button>
					<button
						type="button"
						class="btn btn-secondary btn-sm"
						disabled={offset + data.items.length >= data.total}
						onclick={() => (offset += PAGE)}
					>
						{m.scans_next()}<ChevronRight class="size-3.5" aria-hidden="true" />
					</button>
				</div>
			</section>

			<aside class="flex w-[400px] shrink-0 flex-col gap-3">
				<section class="card flex flex-col gap-2.5 px-4 py-3.5">
					<div class="flex items-center justify-between">
						<h2 class="text-base font-bold">{m.sm_licenses()}</h2>
						<span class="text-xs text-ink-faint">
							{m.sm_lic_meta({ stack: stackName, n: data.images.length })}
						</span>
					</div>
					{#each data.families as f (f.family)}
						<div class="flex items-center gap-2.5 text-xs">
							<span class="w-[118px] whitespace-nowrap">{famLabel(f.family)}</span>
							<div class="h-2 flex-1 rounded bg-[#f1f3f7]">
								<div
									class="h-2 rounded"
									style="width:{Math.max((f.count / maxFam) * 100, 1.2)}%;background:{famColor[
										f.family
									] ?? '#C9D4E8'}"
								></div>
							</div>
							<b class="w-[30px] text-right">{f.count}</b>
						</div>
					{/each}
				</section>
				<section class="card flex flex-col gap-2.5 px-4 py-3.5">
					<b class="text-[13px]">
						{data.reviews.length === 0
							? m.sm_review_none()
							: m.sm_review_n({ n: data.reviews.length })}
					</b>
					{#each data.reviews as r (r.license)}
						<div
							class="flex flex-col gap-1 rounded-xl border border-[#f7d9a4] bg-chip-warn px-3 py-2.5 text-[12.5px]"
						>
							<b>
								{r.license} · {r.packages
									.map((p) => `${p.name} ${p.version}`)
									.slice(0, 3)
									.join(', ')}
							</b>
							<span>{r.hint}</span>
						</div>
					{/each}
					<span class="flex items-start gap-1.5 text-xs leading-[1.5] text-ink-muted">
						<Layers class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />{m.sm_lic_note()}
					</span>
				</section>
			</aside>
		</div>
	{/if}
</div>
