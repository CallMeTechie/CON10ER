<script lang="ts">
	import { Plug, ShieldAlert, Unplug } from '@lucide/svelte';
	import { onMount } from 'svelte';
	import { session } from '#lib/session.svelte.ts';
	import { stepUp } from '#lib/stepup.svelte.ts';
	import { apiSocketUrl, explainSocketFailure, hostShellPath } from '#lib/ws.ts';
	import { createTerminal, type TerminalHandle } from '#lib/terminal.ts';
	import { m } from '#lib/i18n.ts';

	let { envId, name }: { envId: string; name: string } = $props();

	type Status =
		'loading' | 'idle' | 'confirming' | 'connecting' | 'connected' | 'closed' | 'failed';

	let status = $state<Status>('loading');
	/** Exit reason or error of the last session. */
	let detail = $state('');
	/** Error code of the last refused connection (e.g. mfa_not_configured). */
	let code = $state('');

	let host: HTMLDivElement | undefined = $state();
	let connectButton: HTMLButtonElement | undefined = $state();
	let handle: TerminalHandle | undefined;
	let ws: WebSocket | undefined;
	let userClosed = false;
	let disposed = false;

	const live = $derived(status === 'connecting' || status === 'connected');
	const busy = $derived(status === 'confirming' || live);
	const uid = $props.id();

	function send(msg: object) {
		if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg));
	}

	/**
	 * Asks for the second factor unless it was confirmed recently. Without any second
	 * factor there is nothing to confirm: the server then explains what is missing.
	 */
	async function ensureFresh(force = false): Promise<boolean> {
		if (!force && (session.mfaFresh() || session.me?.mfa?.enabled === false)) return true;
		status = 'confirming';
		const ok = await stepUp.request(m.host_terminal_stepup_reason({ name }));
		if (!ok) {
			status = 'idle';
			detail = '';
			connectButton?.focus();
		}
		return ok;
	}

	async function connect(retried = false) {
		if (!handle || busy) return;
		code = '';
		detail = '';
		if (!(await ensureFresh())) return;
		if (disposed || !handle) return;
		const term = handle.term;
		try {
			handle.fit.fit();
		} catch {
			// Keep the previous size.
		}
		term.reset();
		userClosed = false;
		status = 'connecting';
		const url = apiSocketUrl(hostShellPath(envId), { cols: term.cols, rows: term.rows });
		const socket = new WebSocket(url);
		socket.binaryType = 'arraybuffer';
		ws = socket;
		let opened = false;

		socket.onopen = () => {
			opened = true;
			status = 'connected';
			send({ type: 'resize', cols: term.cols, rows: term.rows });
			term.focus();
		};
		socket.onmessage = (ev) => {
			if (ev.data instanceof ArrayBuffer) term.write(new Uint8Array(ev.data));
			else if (typeof ev.data === 'string') term.write(ev.data);
		};
		socket.onclose = async (ev) => {
			if (ws !== socket) return;
			ws = undefined;
			if (!opened) {
				const why = await explainSocketFailure(url);
				if (disposed) return;
				// The confirmation expired in the meantime: confirm again and retry once.
				if (why.code === 'step_up_required' && !retried) {
					status = 'idle';
					if (await ensureFresh(true)) void connect(true);
					return;
				}
				status = 'failed';
				code = why.code ?? '';
				detail =
					why.status === 403 && !why.message
						? m.host_terminal_forbidden()
						: (why.message ?? m.terminal_failed_generic());
				term.write(`\r\n\x1b[31m${detail}\x1b[0m\r\n`);
				connectButton?.focus();
				return;
			}
			status = userClosed || ev.code === 1000 || ev.code === 1005 ? 'closed' : 'failed';
			detail = userClosed
				? m.terminal_closed_by_user()
				: ev.reason || (status === 'closed' ? m.terminal_reason_unknown() : `${ev.code}`);
			term.write(`\r\n\x1b[90m[${m.terminal_ended({ reason: detail })}]\x1b[0m\r\n`);
			connectButton?.focus();
		};
	}

	function disconnect() {
		userClosed = true;
		ws?.close(1000, 'closed by user');
	}

	onMount(() => {
		let observer: ResizeObserver | undefined;
		const subs: { dispose(): void }[] = [];

		void createTerminal(host!, { label: m.host_terminal_input_label({ name }) }).then((h) => {
			if (disposed) {
				h.dispose();
				return;
			}
			handle = h;
			status = 'idle';
			subs.push(h.term.onData((data) => send({ type: 'input', data })));
			subs.push(h.term.onResize(({ cols, rows }) => send({ type: 'resize', cols, rows })));
			// Shift+Escape leaves the terminal, since it captures Tab.
			h.term.attachCustomKeyEventHandler((e) => {
				if (e.type === 'keydown' && e.key === 'Escape' && e.shiftKey) {
					h.term.blur();
					connectButton?.focus();
					return false;
				}
				return true;
			});
			observer = new ResizeObserver(() => {
				try {
					h.fit.fit();
				} catch {
					// Not laid out.
				}
			});
			observer.observe(host!);
		});

		return () => {
			disposed = true;
			observer?.disconnect();
			for (const s of subs) s.dispose();
			const socket = ws;
			ws = undefined;
			socket?.close(1000, 'closed by user');
			handle?.dispose();
		};
	});

	const statusText = $derived.by(() => {
		switch (status) {
			case 'loading':
				return m.terminal_status_loading();
			case 'idle':
				return m.terminal_status_idle();
			case 'confirming':
				return m.host_terminal_confirming();
			case 'connecting':
				return m.host_terminal_connecting();
			case 'connected':
				return m.terminal_status_connected();
			case 'closed':
				return m.terminal_ended({ reason: detail });
			case 'failed':
				return m.terminal_status_failed({ reason: detail });
		}
	});
</script>

<section
	class="on-dark flex flex-col overflow-hidden rounded-(--radius-card) bg-term"
	aria-label={m.host_terminal_region({ name })}
>
	<div
		class="flex flex-wrap items-center justify-between gap-3 border-b border-term-line bg-term-bar px-3 py-2.5 text-[13px] text-term-ink"
	>
		<p
			id="{uid}-rec"
			class="flex items-center gap-2 rounded-md border border-status-danger/60 bg-status-danger/15 px-2.5 py-1 text-xs font-semibold text-brand-light"
		>
			<span class="size-2 animate-pulse rounded-full bg-status-danger" aria-hidden="true"></span>
			{m.host_terminal_recorded()}
		</p>
		<button
			bind:this={connectButton}
			type="button"
			class="inline-flex h-8 items-center gap-1.5 rounded-md border px-3 text-xs font-semibold whitespace-nowrap
				{live
				? 'border-nav-line text-term-ink hover:bg-nav-raised'
				: 'border-nav-accent-line bg-brand-blue text-white hover:bg-brand-blue-dark'} disabled:opacity-50"
			disabled={status === 'loading' || status === 'confirming'}
			onclick={() => (live ? disconnect() : connect())}
		>
			{#if live}
				<Unplug class="size-3.5" aria-hidden="true" />{m.terminal_disconnect()}
			{:else}
				<Plug class="size-3.5" aria-hidden="true" />{m.terminal_connect()}
			{/if}
		</button>
	</div>

	{#if code === 'mfa_not_configured'}
		<div class="flex items-start gap-2 border-b border-term-line bg-term-bar px-3.5 py-2.5 text-sm">
			<ShieldAlert class="mt-0.5 size-4 shrink-0 text-status-warning" aria-hidden="true" />
			<p>
				{m.host_terminal_needs_mfa()}
				<a href="/settings/security" class="font-semibold text-brand-cyan underline">
					{m.mfa_setup_required_link()}
				</a>
			</p>
		</div>
	{/if}

	<div class="h-[min(65vh,640px)] min-h-80 px-2 py-2">
		<div bind:this={host} class="h-full w-full" aria-describedby="{uid}-rec {uid}-hint"></div>
	</div>

	<div
		class="flex flex-wrap items-center justify-between gap-2 border-t border-term-line px-3.5 py-2 text-xs text-nav-muted"
	>
		<span role="status" class="flex items-center gap-2">
			<span
				class="size-2 rounded-full {status === 'connected'
					? 'bg-brand-mint'
					: status === 'failed'
						? 'bg-status-danger'
						: status === 'connecting' || status === 'confirming'
							? 'bg-brand-cyan'
							: 'bg-dot-neutral'}"
				aria-hidden="true"
			></span>
			{statusText}
		</span>
		<span id="{uid}-hint" class="flex flex-wrap gap-x-4">
			<span>{m.host_terminal_limits()}</span>
			<span>{m.terminal_leave_hint()}</span>
		</span>
	</div>
</section>
