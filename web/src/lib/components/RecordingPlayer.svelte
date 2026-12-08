<script lang="ts">
	import { Pause, Play, RotateCcw } from '@lucide/svelte';
	import { onMount } from 'svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { formatClock, parseCast, type Cast } from '#lib/asciicast.ts';
	import { createTerminal, type TerminalHandle } from '#lib/terminal.ts';
	import { formatNumber, m } from '#lib/i18n.ts';

	let { sessionId, title }: { sessionId: string; title: string } = $props();

	/** Long pauses are shortened so the replay stays watchable. */
	const MAX_IDLE_S = 2;

	let host: HTMLDivElement | undefined = $state();
	let failure = $state('');
	let ready = $state(false);
	let playing = $state(false);
	let speed = $state(1);
	let position = $state(0);
	let duration = $state(0);

	let handle: TerminalHandle | undefined;
	let cast: Cast | undefined;
	/** Event times with idle gaps capped. */
	let times: number[] = [];
	let next = 0;
	let baseWall = 0;
	let basePos = 0;
	let timer: ReturnType<typeof setInterval> | undefined;

	function compress(c: Cast): number[] {
		const out: number[] = [];
		let prevRaw = 0;
		let acc = 0;
		for (const ev of c.events) {
			acc += Math.min(MAX_IDLE_S, Math.max(0, ev.t - prevRaw));
			prevRaw = ev.t;
			out.push(acc);
		}
		return out;
	}

	function applyUntil(pos: number) {
		if (!cast || !handle) return;
		const term = handle.term;
		let chunk = '';
		while (next < cast.events.length && (times[next] ?? Infinity) <= pos) {
			const ev = cast.events[next]!;
			if (ev.kind === 'o') chunk += ev.data;
			else {
				if (chunk) term.write(chunk);
				chunk = '';
				term.resize(Math.min(ev.cols, 500), Math.min(ev.rows, 200));
			}
			next++;
		}
		if (chunk) term.write(chunk);
	}

	function tick() {
		const pos = basePos + ((performance.now() - baseWall) / 1000) * speed;
		position = Math.min(pos, duration);
		applyUntil(pos);
		if (cast && next >= cast.events.length) pause();
	}

	function play() {
		if (!ready) return;
		if (cast && next >= cast.events.length) restart(false);
		baseWall = performance.now();
		basePos = position;
		playing = true;
		clearInterval(timer);
		timer = setInterval(tick, 50);
	}

	function pause() {
		playing = false;
		clearInterval(timer);
		timer = undefined;
	}

	function restart(autoplay = true) {
		pause();
		if (!handle || !cast) return;
		handle.term.reset();
		handle.term.resize(cast.header.width, cast.header.height);
		next = 0;
		position = 0;
		if (autoplay) play();
	}

	function setSpeed(value: number) {
		if (playing) {
			basePos = position;
			baseWall = performance.now();
		}
		speed = value;
	}

	onMount(() => {
		let disposed = false;
		void (async () => {
			try {
				const text = await call(
					api.GET('/terminal-sessions/{sessionId}/recording', {
						params: { path: { sessionId } },
						parseAs: 'text'
					})
				);
				const parsed = parseCast(text ?? '');
				const h = await createTerminal(host!, { readOnly: true, label: title });
				if (disposed) {
					h.dispose();
					return;
				}
				handle = h;
				cast = parsed;
				times = compress(parsed);
				duration = times.at(-1) ?? 0;
				h.term.resize(parsed.header.width, parsed.header.height);
				ready = true;
				play();
			} catch (err) {
				failure = err instanceof SyntaxError ? m.recording_invalid() : errorMessage(err);
			}
		})();
		return () => {
			disposed = true;
			clearInterval(timer);
			handle?.dispose();
		};
	});
</script>

<div class="flex flex-col gap-3">
	{#if failure}
		<Notice kind="error" title={m.recording_load_failed()}>{failure}</Notice>
	{:else if !ready}
		<Spinner label={m.common_loading()} />
	{/if}
	<div class="on-dark overflow-auto rounded-lg bg-term p-2 {ready ? '' : 'hidden'}">
		<div bind:this={host} class="inline-block"></div>
	</div>
	{#if ready}
		<div class="flex flex-wrap items-center gap-2 text-sm">
			{#if playing}
				<button type="button" class="btn btn-secondary btn-sm" onclick={pause}>
					<Pause class="size-3.5" aria-hidden="true" />{m.recording_pause()}
				</button>
			{:else}
				<button type="button" class="btn btn-primary btn-sm" onclick={play}>
					<Play class="size-3.5" aria-hidden="true" />{m.recording_play()}
				</button>
			{/if}
			<button type="button" class="btn btn-ghost btn-sm" onclick={() => restart()}>
				<RotateCcw class="size-3.5" aria-hidden="true" />{m.recording_restart()}
			</button>
			<label class="ml-2 flex items-center gap-2">
				<span class="text-ink-muted">{m.recording_speed()}</span>
				<select
					class="input h-8 w-auto py-0"
					value={speed}
					onchange={(e) => setSpeed(Number(e.currentTarget.value))}
				>
					<option value={0.5}>{formatNumber(0.5, 1)}×</option>
					<option value={1}>1×</option>
					<option value={2}>2×</option>
					<option value={4}>4×</option>
				</select>
			</label>
			<span class="ml-auto font-mono text-xs text-ink-muted tabular-nums">
				{formatClock(position)} / {formatClock(duration)}
			</span>
		</div>
		<p class="text-xs text-ink-faint">{m.recording_idle_note({ seconds: MAX_IDLE_S })}</p>
	{/if}
</div>
