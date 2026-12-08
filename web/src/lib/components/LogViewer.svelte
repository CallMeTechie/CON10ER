<script lang="ts">
	import { ArrowDownToLine, Download, Eraser, Pause, Play, Search } from '@lucide/svelte';
	import { tick } from 'svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { stripAnsi } from '#lib/ansi.ts';
	import {
		ansiColorClass,
		formatLogTime,
		logStreamUrl,
		parseLogMessage,
		timestampKey,
		type LogLine
	} from '#lib/logs.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { envId, containerId, name }: { envId: string; containerId: string; name: string } = $props();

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
			ws = new WebSocket(logStreamUrl(env, id, lastTs));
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

	function togglePause() {
		paused = !paused;
		if (!paused && pending.length) {
			lines = [...lines, ...pending].slice(-MAX_LINES);
			pending = [];
		}
	}

	function clear() {
		lines = [];
		pending = [];
	}

	const needle = $derived(filter.trim().toLowerCase());
	const shown = $derived(needle ? lines.filter((l) => l.search.includes(needle)) : lines);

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

	function toggleFollow() {
		follow = !follow;
		if (follow && pane) pane.scrollTop = pane.scrollHeight;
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

	const barButton =
		'inline-flex h-8 items-center gap-1.5 rounded-md border px-2.5 text-xs font-semibold whitespace-nowrap';
</script>

<section
	class="on-dark flex h-[min(70vh,720px)] min-h-96 flex-col overflow-hidden rounded-(--radius-card) bg-term"
	aria-label={m.logs_region({ name })}
>
	<div
		class="flex flex-wrap items-center gap-2 border-b border-term-line bg-term-bar px-3 py-2.5 text-[13px] text-term-ink"
	>
		<label
			class="flex h-8 min-w-48 flex-1 items-center gap-2 rounded-md bg-nav-raised px-2.5 text-nav-muted focus-within:outline-2 focus-within:outline-brand-cyan"
		>
			<Search class="size-3.5 shrink-0" aria-hidden="true" />
			<span class="sr-only">{m.logs_filter_label()}</span>
			<input
				type="search"
				class="min-w-0 flex-1 bg-transparent text-[13px] text-brand-light outline-none placeholder:text-nav-muted"
				placeholder={m.logs_filter_placeholder()}
				bind:value={filter}
			/>
		</label>
		<button
			type="button"
			class="{barButton} {paused
				? 'border-status-warning/60 bg-status-warning/15 text-[#fde68a]'
				: 'border-nav-line text-term-ink hover:bg-nav-raised'}"
			aria-pressed={paused}
			onclick={togglePause}
		>
			{#if paused}
				<Play class="size-3.5" aria-hidden="true" />{m.logs_resume()}
				{#if pending.length}<span class="tabular-nums">({pending.length})</span>{/if}
			{:else}
				<Pause class="size-3.5" aria-hidden="true" />{m.logs_pause()}
			{/if}
		</button>
		<button
			type="button"
			class="{barButton} {follow
				? 'border-nav-accent-line bg-brand-blue text-white'
				: 'border-nav-line text-term-ink hover:bg-nav-raised'}"
			aria-pressed={follow}
			onclick={toggleFollow}
		>
			<ArrowDownToLine class="size-3.5" aria-hidden="true" />{m.logs_follow()}
		</button>
		<button
			type="button"
			class="{barButton} border-nav-line text-term-ink hover:bg-nav-raised"
			onclick={clear}
		>
			<Eraser class="size-3.5" aria-hidden="true" />{m.logs_clear()}
		</button>
		<button
			type="button"
			class="{barButton} border-nav-line text-term-ink hover:bg-nav-raised"
			disabled={downloading}
			onclick={download}
		>
			<Download class="size-3.5" aria-hidden="true" />{m.logs_download()}
		</button>
	</div>

	<!-- The scrollable log must be focusable so keyboard users can scroll it. -->
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div
		bind:this={pane}
		class="flex-1 overflow-auto px-3.5 py-3 font-mono text-[12.5px] leading-[1.7] text-term-ink"
		role="log"
		aria-label={m.logs_lines_label()}
		aria-live="off"
		tabindex="0"
		onscroll={onScroll}
	>
		{#each shown as line (line.id)}
			<div
				class="-mx-3.5 flex gap-3 px-3.5 whitespace-pre-wrap
					{line.stream === 'stderr' ? 'bg-status-danger/10 shadow-[inset_2px_0_0_#f87171]' : ''}"
			>
				{#if line.ts}
					<span class="shrink-0 text-term-muted select-none" title={line.ts}>
						{formatLogTime(line.ts)}
					</span>
				{/if}
				{#if line.stream === 'stderr'}
					<span class="shrink-0 text-[#fca5a5] select-none">{m.logs_stderr()}</span>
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
		class="flex flex-wrap items-center justify-between gap-2 border-t border-term-line px-3.5 py-2 text-xs text-nav-muted"
	>
		<span role="status" class="flex items-center gap-2">
			<span
				class="size-2 rounded-full {status === 'live'
					? 'bg-brand-mint'
					: status === 'waiting'
						? 'bg-status-warning'
						: 'bg-brand-cyan'}"
				aria-hidden="true"
			></span>
			{#if status === 'live'}
				{paused ? m.logs_status_paused() : m.logs_status_live()}
			{:else if status === 'waiting'}
				{m.logs_status_retry({ seconds: retryIn })}
			{:else}
				{m.logs_connecting()}
			{/if}
		</span>
		<span class="tabular-nums">
			{needle
				? m.logs_count_filtered({ shown: shown.length, total: lines.length })
				: m.logs_count({ total: lines.length })}
		</span>
	</div>
</section>
