<script lang="ts">
	import { Download, Eraser, Search, Sparkles } from '@lucide/svelte';
	import { tick } from 'svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { stripAnsi } from '#lib/ansi.ts';
	import {
		ansiColorClass,
		formatLogTime,
		logStreamUrl,
		parseLogFilter,
		parseLogMessage,
		timestampKey,
		type LogLevel,
		type LogLine
	} from '#lib/logs.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		envId,
		containerId,
		name,
		assistant = false,
		streamUrl
	}: {
		envId: string;
		containerId: string;
		name: string;
		/** Offer "explain errors with the assistant" (assistant set up and allowed). */
		assistant?: boolean;
		/** Another log stream with the same messages (e.g. a Kubernetes pod); hides the download. */
		streamUrl?: (since?: string) => string;
	} = $props();

	const MAX_LINES = 5000;
	const MAX_BACKOFF_S = 30;

	let lines = $state.raw<LogLine[]>([]);
	let pending = $state.raw<LogLine[]>([]);
	let paused = $state(false);
	let follow = $state(true);
	let filter = $state('');
	let status = $state<'connecting' | 'live' | 'waiting'>('connecting');
	let retryIn = $state(0);
	let downloading = $state(false);
	let pane: HTMLDivElement | undefined = $state();

	// Connection: one WebSocket per container, reconnecting with exponential backoff.
	$effect(() => {
		const env = envId;
		const id = containerId;
		let ws: WebSocket | undefined;
		let stopped = false;
		let attempt = 0;
		let retryTimer: ReturnType<typeof setTimeout> | undefined;
		let countdown: ReturnType<typeof setInterval> | undefined;
		let lastKey: string | undefined;
		let lastTs: string | undefined;
		let buffer: LogLine[] = [];
		let frame = 0;

		const flush = () => {
			frame = 0;
			if (!buffer.length) return;
			const batch = buffer;
			buffer = [];
			if (paused) pending = [...pending, ...batch].slice(-MAX_LINES);
			else lines = [...lines, ...batch].slice(-MAX_LINES);
		};

		const connect = () => {
			status = 'connecting';
			ws = new WebSocket(streamUrl ? streamUrl(lastTs) : logStreamUrl(env, id, lastTs));
			ws.onmessage = (ev) => {
				if (typeof ev.data !== 'string') return;
				const line = parseLogMessage(ev.data);
				if (!line) return;
				attempt = 0;
				status = 'live';
				if (line.ts) {
					// After a reconnect the server may repeat lines we already have.
					const key = timestampKey(line.ts);
					if (lastKey && key <= lastKey) return;
					lastKey = key;
					lastTs = line.ts;
				}
				buffer.push(line);
				frame ||= requestAnimationFrame(flush);
			};
			ws.onopen = () => (status = 'live');
			ws.onclose = () => {
				ws = undefined;
				if (stopped) return;
				const delay = Math.min(MAX_BACKOFF_S, 2 ** attempt);
				attempt++;
				status = 'waiting';
				retryIn = delay;
				clearInterval(countdown);
				countdown = setInterval(() => (retryIn = Math.max(0, retryIn - 1)), 1000);
				retryTimer = setTimeout(() => {
					clearInterval(countdown);
					connect();
				}, delay * 1000);
			};
		};

		lines = [];
		pending = [];
		connect();

		return () => {
			stopped = true;
			clearTimeout(retryTimer);
			clearInterval(countdown);
			cancelAnimationFrame(frame);
			ws?.close();
		};
	});

	function clear() {
		lines = [];
		pending = [];
	}

	const parsed = $derived(parseLogFilter(filter));
	const filtering = $derived(!!parsed.text || parsed.levels.length > 0);
	const shown = $derived(
		filtering
			? lines.filter(
					(l) =>
						(!parsed.levels.length || (l.level && parsed.levels.includes(l.level))) &&
						(!parsed.text || l.search.includes(parsed.text))
				)
			: lines
	);

	// Keep the newest line in view while following.
	$effect(() => {
		void shown.length;
		if (!follow || !pane) return;
		void tick().then(() => pane && (pane.scrollTop = pane.scrollHeight));
	});

	function onScroll() {
		if (!pane) return;
		const atBottom = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 24;
		if (!atBottom && follow) follow = false;
	}

	/**
	 * "Live folgen": on keeps the newest line in view and shows lines as they
	 * arrive; off holds new lines back so that the view stays still.
	 */
	function toggleFollow() {
		follow = !follow;
		paused = !follow;
		if (follow) {
			if (pending.length) {
				lines = [...lines, ...pending].slice(-MAX_LINES);
				pending = [];
			}
			if (pane) pane.scrollTop = pane.scrollHeight;
		}
	}

	async function download() {
		downloading = true;
		try {
			const text = await call(
				api.GET('/environments/{envId}/containers/{containerId}/logs', {
					params: {
						path: { envId, containerId },
						query: { tail: 'all', timestamps: true }
					},
					parseAs: 'text'
				})
			);
			const blob = new Blob([stripAnsi(text ?? '')], { type: 'text/plain;charset=utf-8' });
			const url = URL.createObjectURL(blob);
			const a = document.createElement('a');
			a.href = url;
			a.download = `${name.replace(/[^\w.-]+/g, '_')}-${new Date().toISOString().replace(/[:.]/g, '-')}.log`;
			document.body.append(a);
			a.click();
			a.remove();
			setTimeout(() => URL.revokeObjectURL(url), 1000);
		} catch (err) {
			toasts.error(m.logs_download_failed(), errorMessage(err));
		} finally {
			downloading = false;
		}
	}

	const levelClass: Record<LogLevel, string> = {
		debug: 'text-term-muted',
		info: 'text-[#2dd4bf]',
		warn: 'text-[#fbbf24]',
		error: 'text-[#f87171]'
	};
	const levelLabel: Record<LogLevel, string> = {
		debug: 'DEBUG',
		info: 'INFO',
		warn: 'WARN',
		error: 'ERROR'
	};
	const hasLevels = $derived(lines.some((l) => l.level));

	/** Prompt with the newest error lines, or the newest lines when none are errors. */
	const explainHref = $derived.by(() => {
		const errors = lines.filter((l) => l.level === 'error');
		const pick = (errors.length ? errors : lines).slice(-12);
		const text = pick
			.map((l) => {
				const body = l.segments.map((seg) => seg.text).join('');
				return `${l.ts ? formatLogTime(l.ts) + ' ' : ''}${l.level ? levelLabel[l.level] + ' ' : ''}${body}`.slice(
					0,
					240
				);
			})
			.join('\n');
		return `/assistant?prompt=${encodeURIComponent(m.ctr_logs_explain_prompt({ name, lines: text }))}`;
	});

	const iconButton =
		'grid size-[30px] shrink-0 place-items-center rounded-md border border-nav-line text-term-ink hover:bg-nav-raised disabled:opacity-50';
</script>

<section
	class="on-dark flex h-[min(72vh,640px)] min-h-[560px] flex-col overflow-hidden rounded-(--radius-card) bg-term"
	aria-label={m.logs_region({ name })}
>
	<div
		class="flex items-center gap-2.5 border-b border-term-line bg-term-bar px-3 py-2.5 text-[13px] text-term-ink"
	>
		<h2 class="font-semibold text-[#f8fafc]">{m.ctr_logs_title()}</h2>
		<label
			class="flex h-[30px] min-w-0 flex-1 items-center gap-1.5 rounded-md bg-nav-raised px-2.5 text-nav-muted focus-within:outline-2 focus-within:outline-brand-cyan"
		>
			<Search class="size-3.5 shrink-0" aria-hidden="true" />
			<span class="sr-only">{m.logs_filter_label()}</span>
			<input
				type="search"
				class="min-w-0 flex-1 bg-transparent text-[13px] text-[#f8fafc] outline-none placeholder:text-nav-muted"
				placeholder={hasLevels ? m.ctr_logs_filter_placeholder() : m.logs_filter_placeholder()}
				bind:value={filter}
			/>
		</label>
		<button
			type="button"
			class="inline-flex h-[30px] shrink-0 items-center gap-1.5 rounded-md border px-2.5 text-xs font-semibold whitespace-nowrap
				{follow
				? 'border-nav-accent-line bg-brand-blue text-white'
				: 'border-nav-line text-term-ink hover:bg-nav-raised'}"
			aria-pressed={follow}
			onclick={toggleFollow}
		>
			{m.ctr_logs_follow()}
			{#if pending.length}<span class="tabular-nums">(+{pending.length})</span>{/if}
		</button>
		<button
			type="button"
			class={iconButton}
			title={m.logs_clear()}
			aria-label={m.logs_clear()}
			onclick={clear}
		>
			<Eraser class="size-3.5" aria-hidden="true" />
		</button>
		{#if !streamUrl}
			<button
				type="button"
				class={iconButton}
				title={m.ctr_logs_download()}
				aria-label={m.ctr_logs_download()}
				disabled={downloading}
				onclick={download}
			>
				<Download class="size-3.5" aria-hidden="true" />
			</button>
		{/if}
	</div>

	<!-- The scrollable log must be focusable so keyboard users can scroll it. -->
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div
		bind:this={pane}
		class="flex-1 overflow-auto px-3.5 py-3 font-mono text-[12.5px] leading-[1.75] text-term-ink"
		role="log"
		aria-label={m.logs_lines_label()}
		aria-live="off"
		tabindex="0"
		onscroll={onScroll}
	>
		{#each shown as line (line.id)}
			<div
				class="-mx-3.5 flex gap-2 px-3.5 whitespace-pre-wrap
					{line.level === 'error'
					? 'bg-[rgba(239,68,68,0.12)]'
					: line.stream === 'stderr' && !line.level
						? 'shadow-[inset_2px_0_0_#f87171]'
						: ''}"
			>
				{#if line.ts}
					<span class="shrink-0 text-[#64748b] select-none" title={line.ts}>
						{formatLogTime(line.ts)}
					</span>
				{/if}
				{#if hasLevels}
					<span class="w-[5ch] shrink-0 select-none {line.level ? levelClass[line.level] : ''}">
						{line.level ? levelLabel[line.level] : ''}
					</span>
				{/if}
				<span class="min-w-0 break-all">
					{#each line.segments as seg, i (i)}<span
							class="{seg.fg != null ? ansiColorClass[seg.fg] : ''} {seg.bold ? 'font-bold' : ''}"
						>
							{seg.text}
						</span>{/each}
				</span>
			</div>
		{:else}
			<p class="text-term-muted">
				{lines.length
					? m.logs_no_match()
					: status === 'live'
						? m.logs_empty()
						: m.logs_connecting()}
			</p>
		{/each}
	</div>

	<div
		class="flex flex-wrap items-center justify-between gap-2 border-t border-term-line px-3.5 py-2.5 text-xs text-nav-muted"
	>
		<span role="status" class="flex items-center gap-2">
			<span
				class="size-[7px] rounded-full {status === 'live'
					? paused
						? 'bg-status-warning'
						: 'bg-brand-mint'
					: status === 'waiting'
						? 'bg-status-warning'
						: 'bg-brand-cyan'}"
				aria-hidden="true"
			></span>
			{#if status === 'waiting'}
				{m.logs_status_retry({ seconds: retryIn })}
			{:else if status === 'connecting'}
				{m.logs_connecting()}
			{:else}
				<span class="tabular-nums">
					{filtering
						? m.ctr_logs_footer_filtered({ shown: shown.length, total: lines.length })
						: m.ctr_logs_footer({ total: lines.length })}
				</span>
			{/if}
		</span>
		{#if assistant && lines.length}
			<a
				href={explainHref}
				class="inline-flex items-center gap-1.5 font-semibold text-[#7dd8f6] hover:text-white"
			>
				<Sparkles class="size-3.5" aria-hidden="true" />{m.ctr_logs_explain()}
			</a>
		{/if}
	</div>
</section>
