<script lang="ts">
	import { ArrowRight, RefreshCw, ShieldOff, Sparkles } from '@lucide/svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		headlineIcon,
		headlineLabel,
		headlineTone,
		type ScanAssessment
	} from '#lib/assessment.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import type { Tone } from '#lib/containers.ts';
	import { scanHref } from '#lib/jobs.ts';
	import { session } from '#lib/session.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { assistantState } from '#lib/shell.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDate, formatDateTime, getLocale, m } from '#lib/i18n.ts';

	/**
	 * What a scan result means ("Einordnung"): is there something to do, why, and what. The rules
	 * of the server answer at once; the assessment by the AI starts by itself when the server says
	 * so and replaces them when it is there.
	 */
	let {
		kind,
		id,
		question,
		rev = 0
	}: {
		/** An image scan or a run of the host or Kubernetes check. */
		kind: 'scan' | 'module';
		id: string;
		/** Prepared question for "Mit Assistent beheben". */
		question: string;
		/** Another number asks again, e.g. after a new exception. */
		rev?: number;
	} = $props();

	let data = $state<ScanAssessment | undefined>();
	let gone = $state(false);
	let busy = $state(false);
	let live = $state('');
	let shown = '';
	/** The current round of loading; answers of an older one are dropped. */
	let round = 0;
	let timer: ReturnType<typeof setTimeout> | undefined;
	const POLL_MS = 2000;

	const lang = () => (getLocale() === 'en' ? ('en' as const) : ('de' as const));

	const fetchIt = (of: string) =>
		kind === 'scan'
			? call(
					api.GET('/scans/{scanId}/assessment', {
						params: { path: { scanId: of }, query: { lang: lang() } }
					})
				)
			: call(
					api.GET('/scan-modules/runs/{runId}/assessment', {
						params: { path: { runId: of }, query: { lang: lang() } }
					})
				);
	const startIt = (of: string, refresh: boolean) =>
		kind === 'scan'
			? call(
					api.POST('/scans/{scanId}/assessment', {
						params: { path: { scanId: of } },
						body: { lang: lang(), refresh }
					})
				)
			: call(
					api.POST('/scan-modules/runs/{runId}/assessment', {
						params: { path: { runId: of } },
						body: { lang: lang(), refresh }
					})
				);

	/** Shows the state and keeps asking for it while the AI works. */
	function apply(at: number, of: string, a: ScanAssessment) {
		if (at !== round) return;
		if (data?.aiState === 'running' && a.aiState === 'ready') live = m.assess_ready_live();
		else if (data?.aiState === 'running' && a.aiState === 'failed') live = m.assess_failed();
		data = a;
		clearTimeout(timer);
		if (a.aiState === 'running') {
			timer = setTimeout(() => {
				fetchIt(of).then(
					(n) => apply(at, of, n),
					// One lost answer is no reason to stop.
					() => apply(at, of, a)
				);
			}, POLL_MS);
		}
	}

	async function load(at: number, of: string) {
		try {
			const a = await fetchIt(of);
			apply(at, of, a);
			// Without the AI the rules stay: no message for a start nobody asked for.
			if (a.autoStart && at === round) apply(at, of, await startIt(of, false));
		} catch {
			// The result itself is on the page; without an assessment the card is left out.
			if (at === round && !data) gone = true;
		}
	}

	$effect(() => {
		void rev;
		if (shown !== id) {
			shown = id;
			data = undefined;
			gone = false;
			live = '';
		}
		void load(++round, id);
		return () => {
			round++;
			clearTimeout(timer);
		};
	});

	async function again() {
		busy = true;
		live = '';
		try {
			apply(round, id, await startIt(id, data?.aiState !== 'missing'));
		} catch (err) {
			toasts.error(m.assess_start_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const Icon = $derived(data ? headlineIcon[data.headline] : undefined);
	const tone = $derived<Tone>(data ? headlineTone[data.headline] : 'neutral');
	const iconBox: Record<Tone, string> = {
		ok: 'bg-chip-ok text-success-ink',
		info: 'bg-chip-info text-brand-blue',
		warn: 'bg-chip-warn text-warning-ink',
		error: 'bg-chip-error text-danger-ink',
		neutral: 'bg-chip-neutral text-ink-muted'
	};
	const edge: Record<Tone, string> = {
		ok: 'border-l-dot-ok',
		info: 'border-l-brand-cyan',
		warn: 'border-l-status-warning',
		error: 'border-l-status-danger',
		neutral: 'border-l-dot-neutral'
	};
	const running = $derived(data?.aiState === 'running');
	const canFix = $derived(
		!!data &&
			data.verdict !== 'none' &&
			session.canAssistant &&
			!!assistantState.status?.enabled &&
			!!assistantState.status?.chatConfigured
	);
	const excepted = $derived.by(() => {
		const n = data?.facts.excepted ?? 0;
		const date = formatDate(data?.facts.exceptedUntil);
		return n === 0
			? ''
			: n === 1
				? m.assess_excepted_one({ date })
				: m.assess_excepted_many({ n, date });
	});
	const note = $derived.by(() => {
		if (data?.aiState === 'failed') return m.assess_failed();
		if (data?.aiState === 'outdated') return m.assess_outdated();
		if (data?.aiState === 'unavailable' && data.aiReason === 'paused') return m.assess_paused();
		return '';
	});
</script>

{#if !gone}
	<section
		class="card border-l-4 p-5 {edge[tone]}"
		aria-labelledby="assess-title"
		aria-busy={!data}
		data-testid="assessment"
	>
		{#if !data}
			<h2 id="assess-title" class="sr-only">{m.assess_title()}</h2>
			<div class="flex min-h-28 items-center"><Spinner label={m.assess_loading()} /></div>
		{:else}
			<div class="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
				<div class="flex min-w-0 items-center gap-3">
					<span class="grid size-11 shrink-0 place-items-center rounded-xl {iconBox[tone]}">
						<Icon class="size-6" aria-hidden="true" />
					</span>
					<h2 id="assess-title" class="min-w-0">
						<span class="label-caps block">{m.assess_title()}</span>
						<span class="sr-only">: </span>
						<span class="block font-display text-xl font-bold" data-testid="assessment-verdict">
							{headlineLabel(data.headline)}
						</span>
					</h2>
				</div>
				<div class="flex flex-wrap items-center gap-2">
					{#if data.headline === 'old' && data.newerScanId}
						<a href={scanHref(data.newerScanId)} class="btn btn-primary btn-sm">
							{m.assess_open_newer()}<ArrowRight class="size-3.5" aria-hidden="true" />
						</a>
					{/if}
					{#if canFix}
						<button
							type="button"
							class="btn btn-primary btn-sm"
							onclick={() => assistantDock.ask(question)}
						>
							<Sparkles class="size-3.5" aria-hidden="true" />{m.assess_fix_with()}
						</button>
					{/if}
				</div>
			</div>

			{#if excepted}
				<p class="mt-4 flex items-start gap-2 text-sm" data-testid="assessment-excepted">
					<ShieldOff class="mt-0.5 size-4 shrink-0 text-ink-muted" aria-hidden="true" />{excepted}
				</p>
			{/if}

			<div class="mt-4 grid gap-x-8 gap-y-4 text-sm leading-relaxed @main-lg:grid-cols-2">
				<div>
					<h3 class="font-semibold">{m.assess_why()}</h3>
					<div class="mt-1 flex flex-col gap-1 break-words">
						{#each data.why as s, i (i)}<p>{s}</p>{/each}
						{#if data.uncertainty}<p class="text-ink-muted">{data.uncertainty}</p>{/if}
					</div>
				</div>
				{#if data.steps.length}
					<div>
						<h3 class="font-semibold">{m.assess_steps()}</h3>
						<ol class="mt-1 list-decimal space-y-1 pl-5 break-words marker:text-ink-muted">
							{#each data.steps as s, i (i)}<li>{s}</li>{/each}
						</ol>
					</div>
				{/if}
			</div>

			<div
				class="mt-4 flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-line-soft pt-3 text-xs text-ink-muted"
			>
				{#if running}
					<RefreshCw
						class="size-3.5 shrink-0 text-brand-blue motion-safe:animate-spin"
						aria-hidden="true"
					/>
					<p class="min-w-0 flex-1" role="status">{m.assess_running()}</p>
				{:else}
					<p class="min-w-0 flex-1 basis-64">
						{#if note}
							{note}
						{:else if data.source === 'ai' && data.createdAt}
							{m.assess_by_ai({ when: formatDateTime(data.createdAt) })}
						{:else}
							{m.assess_by_rule()}
							{#if data.aiReason === 'not_configured' && data.canConfigure}
								{m.assess_setup()}
								<a href={SETTINGS.assistant} class="font-semibold text-brand-blue underline">
									{m.assess_setup_link()}
								</a>
							{/if}
						{/if}
					</p>
					{#if data.canStart}
						<button type="button" class="btn btn-ghost btn-sm" disabled={busy} onclick={again}>
							<RefreshCw class="size-3.5" aria-hidden="true" />
							{data.aiState === 'missing' ? m.assess_ask_ai() : m.assess_again()}
						</button>
					{/if}
				{/if}
			</div>
		{/if}
		<span class="sr-only" aria-live="polite">{live}</span>
	</section>
{/if}
