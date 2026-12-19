<script lang="ts">
	import { page } from '$app/state';
	import { EyeOff, Flag, Layers, Lock, Package, Sparkles, X } from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type ModuleFinding,
		type ModuleFindingPage,
		type ModuleRun
	} from '#lib/api/client.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { SEVERITIES, sevLabel } from '#lib/scanmods.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatRelative, m } from '#lib/i18n.ts';
	import LinesDiff from './LinesDiff.svelte';
	import ModuleExceptionDialog from './ModuleExceptionDialog.svelte';
	import FilterSelect from './FilterSelect.svelte';
	import SevBadge from './SevBadge.svelte';

	let { report = $bindable() }: { report?: ModuleRun | undefined } = $props();

	let data = $state<ModuleFindingPage | undefined>();
	let failure = $state('');
	let q = $state('');
	let severity = $state('');
	let source = $state<'' | 'image' | 'stack'>('');
	let status = $state<'open' | 'excepted' | 'all'>('open');
	let selected = $state<string>(
		page.url.searchParams.get('run') && page.url.searchParams.get('seq')
			? `${page.url.searchParams.get('run')}/${page.url.searchParams.get('seq')}`
			: ''
	);
	let fpOpen = $state(false);
	let busy = $state(false);

	async function load() {
		try {
			data = await call(
				api.GET('/scan-modules/{module}/findings', {
					params: {
						path: { module: 'secrets' },
						query: {
							status,
							severity: (severity || undefined) as 'high' | undefined,
							q: q.trim() || undefined,
							limit: 1000
						}
					}
				})
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 15_000);
	$effect(() => {
		void [status, severity];
		void refresh();
	});
	$effect(() => {
		const v = q;
		const t = setTimeout(() => {
			if (v === q) void refresh();
		}, 350);
		return () => clearTimeout(t);
	});

	const key = (f: ModuleFinding) => `${f.runId}/${f.seq}`;
	const isFile = (f: ModuleFinding) => f.location === 'compose.yaml' || f.location === '.env';
	const items = $derived(
		(data?.items ?? []).filter((f) => !source || (source === 'image' ? !isFile(f) : isFile(f)))
	);
	const current = $derived(
		items.find((f) => key(f) === selected) ?? (selected ? undefined : items[0])
	);
	$effect(() => {
		report = current ? data?.runs.find((r) => r.id === current.runId) : data?.runs[0];
	});
	const images = $derived((data?.runs ?? []).filter((r) => r.targetKind === 'image').length);
	const stacks = $derived((data?.runs ?? []).filter((r) => r.targetKind === 'stack').length);
	const imageCount = $derived(
		new Set((data?.items ?? []).filter((f) => !isFile(f)).map((f) => f.service)).size
	);
	const canMove = $derived(session.canAny(['stack:write']));

	async function moveToVault(f: ModuleFinding) {
		busy = true;
		try {
			const r = await call(
				api.POST('/scan-modules/secrets/findings/vault', { body: { runId: f.runId, seq: f.seq } })
			);
			toasts.success(m.sm_vault_done({ name: r.secretName }));
			await refresh();
		} catch (err) {
			toasts.error(m.sm_vault_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<div class="flex flex-col gap-3">
	<div class="flex flex-wrap items-center gap-2">
		<SearchField bind:value={q} label={m.sm_f_search()} placeholder={m.sm_f_search_secrets()} />
		<FilterSelect label={m.sm_f_severity()} bind:value={severity}>
			<option value="">{m.sm_f_all()}</option>
			{#each SEVERITIES as s (s)}<option value={s}>{sevLabel(s)}</option>{/each}
		</FilterSelect>
		<FilterSelect label={m.sm_f_source()} bind:value={source}>
			<option value="">{m.sm_f_source_all()}</option>
			<option value="image">{m.sm_f_source_images()}</option>
			<option value="stack">{m.sm_f_source_stacks()}</option>
		</FilterSelect>
		<FilterSelect label={m.sm_f_status()} bind:value={status}>
			<option value="open">{m.sm_f_open()}</option>
			<option value="excepted">{m.sm_f_false_alarms()}</option>
			<option value="all">{m.sm_f_all()}</option>
		</FilterSelect>
		<span class="grow"></span>
		{#if data?.lastScanAt}
			<span class="text-xs text-ink-faint">
				{m.sm_last_scan_secrets({
					when: formatRelative(data.lastScanAt),
					images: imageCount,
					stacks
				})}
			</span>
		{/if}
	</div>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if !data}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else if data.runs.length === 0}
		<div class="card px-6 py-10 text-center text-sm text-ink-muted">{m.sm_no_runs()}</div>
	{:else}
		<div class="flex min-h-0 items-stretch gap-4">
			<div class="flex min-w-0 grow flex-col gap-3">
				<section class="card flex min-h-[320px] flex-col overflow-hidden">
					<table class="data-table">
						<caption class="sr-only">{m.sm_mod_secrets()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.sm_col_severity()}</th>
								<th scope="col">{m.sm_col_finding()}</th>
								<th scope="col">{m.sm_col_location()}</th>
							</tr>
						</thead>
						<tbody>
							{#each items as f (key(f))}
								{@const sel = current && key(current) === key(f)}
								<tr
									class="cursor-pointer {sel
										? 'bg-[#f4f7fc] shadow-[inset_3px_0_0_var(--color-brand-blue)]'
										: ''} {f.excepted ? 'opacity-60' : ''}"
									onclick={() => (selected = key(f))}
								>
									<td><SevBadge sev={f.severity} /></td>
									<td>
										<button
											type="button"
											class="flex flex-col items-start gap-1 text-left"
											onclick={() => (selected = key(f))}
										>
											<b class="text-[13px]">{f.detail.kind ?? f.title}</b>
											{#if f.detail.masked}
												<span
													class="rounded-[5px] border border-line bg-[#f4f6fa] px-1.5 py-px font-mono text-xs tracking-[.04em] whitespace-nowrap"
												>
													{f.detail.masked}
												</span>
											{/if}
										</button>
									</td>
									<td>
										<div class="flex flex-col gap-0.5">
											<span class="flex items-center gap-1.5 text-[13px]">
												{#if isFile(f)}
													<Layers class="size-[13px] text-ink-muted" aria-hidden="true" /><b>
														{f.targetName}
													</b>
												{:else}
													<Package class="size-[13px] text-ink-muted" aria-hidden="true" /><b
														class="font-mono text-xs"
													>
														{f.service ?? f.targetName}
													</b>
												{/if}
											</span>
											<span class="font-mono text-[11.5px] text-ink-faint">
												{f.location}{f.line ? ' · ' + m.sm_line({ n: f.line }) : ''}
												{#if f.falsePositive}
													<span
														class="ml-1 rounded-full bg-chip-neutral px-1.5 font-sans text-[10px] font-bold uppercase"
													>
														{m.sm_false_alarm()}
													</span>
												{/if}
											</span>
										</div>
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="3" class="py-10 text-center text-ink-muted">
										{m.sm_empty_findings()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
					<div
						class="mt-auto flex flex-wrap gap-4 border-t border-line-soft bg-[#fafbfd] px-3.5 py-2.5 text-xs text-ink-muted"
					>
						<span><b class="text-ink">{data.total}</b> {m.sm_f_open()}</span>
						<span><b class="text-ink">{data.excepted}</b> {m.sm_false_alarm()}</span>
						<span class="grow"></span>
						<span>{m.sm_sec_checked()}</span>
					</div>
				</section>
				<div
					class="flex items-start gap-2.5 rounded-xl border border-chip-info-line bg-chip-info px-3.5 py-2.5 text-[12.5px] text-[#075985]"
				>
					<EyeOff class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
					<span>{m.sm_sec_masked_note()}</span>
				</div>
			</div>

			{#if current}
				{@const f = current}
				<aside
					class="card flex w-[444px] shrink-0 flex-col overflow-hidden"
					aria-label={m.sm_details()}
				>
					<div class="flex flex-col gap-2 border-b border-line-soft px-4 py-3.5">
						<div class="flex items-center justify-between">
							<SevBadge sev={f.severity} />
							<button
								type="button"
								class="btn-ghost grid size-7 place-items-center rounded-md"
								aria-label={m.common_close()}
								onclick={() => (selected = '-')}
							>
								<X class="size-3.5" />
							</button>
						</div>
						<h2 class="text-[17px] font-bold">{f.title}</h2>
						<dl class="grid grid-cols-[96px_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-[12.8px]">
							{#if isFile(f)}
								<dt class="text-ink-muted">{m.sm_p_stack()}</dt>
								<dd>
									<b>{f.targetName}</b>{f.service ? ' · ' + m.sm_p_service_n({ s: f.service }) : ''}
								</dd>
							{:else}
								<dt class="text-ink-muted">{m.sm_p_image()}</dt>
								<dd class="font-mono text-xs">{f.service ?? f.targetName}</dd>
								<dt class="text-ink-muted">{m.sm_p_file()}</dt>
								<dd class="font-mono text-xs break-all">{f.location}</dd>
								{#if f.detail.layer}
									<dt class="text-ink-muted">{m.sm_p_layer()}</dt>
									<dd class="font-mono text-xs break-all">{f.detail.layer}</dd>
								{/if}
							{/if}
							{#if f.detail.variable}
								<dt class="text-ink-muted">{m.sm_p_variable()}</dt>
								<dd class="font-mono text-xs">{f.detail.variable}</dd>
							{/if}
							{#if f.detail.masked}
								<dt class="text-ink-muted">{m.sm_p_value()}</dt>
								<dd>
									<span
										class="rounded-[5px] border border-line bg-[#f4f6fa] px-1.5 py-px font-mono text-xs"
									>
										{f.detail.masked}
									</span>
									{#if f.detail.length}<span class="text-xs text-ink-faint">
											· {m.sm_p_chars({ n: f.detail.length })}
										</span>{/if}
								</dd>
							{/if}
							<dt class="text-ink-muted">{m.sm_p_detected()}</dt>
							<dd>{m.sm_p_rule()} <span class="font-mono text-xs">{f.ruleId}</span></dd>
						</dl>
					</div>
					<div class="flex flex-col gap-3 px-4 py-3.5 text-[13px] leading-[1.5]">
						{#if f.detail.why}<p>{f.detail.why}</p>{/if}
						{#if isFile(f) && f.detail.variable}
							<div class="flex flex-col gap-1.5">
								<b>{m.sm_p_suggest_vault()}</b>
								<span class="text-xs text-ink-muted">
									{m.sm_p_vault_text({ name: f.detail.variable })}
								</span>
							</div>
							<LinesDiff
								file="{f.targetName} / {f.location}"
								note={m.sm_p_preview()}
								before={f.detail.before}
								after={f.detail.after}
								line={f.line}
							/>
							<Notice kind="warning">{m.sm_p_rotate()}</Notice>
						{:else if f.detail.fix}
							<div class="flex flex-col gap-1">
								<b>{m.sm_p_fix()}</b><span>{f.detail.fix}</span>
							</div>
						{/if}
					</div>
					<div
						class="mt-auto flex flex-wrap gap-2 border-t border-line-soft bg-[#fafbfd] px-4 py-3"
					>
						{#if isFile(f) && f.detail.variable && canMove && !f.excepted}
							<button
								type="button"
								class="btn btn-primary btn-sm"
								disabled={busy}
								onclick={() => moveToVault(f)}
							>
								<Lock class="size-3.5" aria-hidden="true" />{m.sm_btn_vault()}
							</button>
						{/if}
						<button
							type="button"
							class="btn btn-secondary btn-sm"
							onclick={() =>
								assistantDock.ask(
									m.sm_ask_secret({ title: f.title, target: f.targetName, where: f.location ?? '' })
								)}
						>
							<Sparkles class="size-3.5" aria-hidden="true" />{m.sm_btn_assistant()}
						</button>
						<span class="grow"></span>
						{#if !f.excepted}
							<button
								type="button"
								class="btn btn-ghost btn-sm text-brand-blue"
								onclick={() => (fpOpen = true)}
							>
								<Flag class="size-3.5" aria-hidden="true" />{m.sm_btn_fp()}
							</button>
						{/if}
					</div>
				</aside>
			{/if}
		</div>
	{/if}
</div>

<ModuleExceptionDialog
	bind:open={fpOpen}
	finding={current}
	falsePositive
	onsaved={() => void refresh()}
/>
