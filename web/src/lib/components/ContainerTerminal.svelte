<script lang="ts">
	import { TerminalSquare } from '@lucide/svelte';
	import { onMount } from 'svelte';
	import { apiSocketUrl, containerPath, explainSocketFailure } from '#lib/ws.ts';
	import { createTerminal, type TerminalHandle } from '#lib/terminal.ts';
	import { m } from '#lib/i18n.ts';

	let {
		envId,
		containerId,
		name,
		defaultUser = '',
		socketPath
	}: {
		envId: string;
		containerId: string;
		name: string;
		/** User the container runs as (Config.User); empty means root. */
		defaultUser?: string;
		/** Another exec endpoint with the same protocol (e.g. a Kubernetes pod); no user choice. */
		socketPath?: string;
	} = $props();

	type Shell = 'auto' | 'sh' | 'bash' | 'custom';
	/** '' is the container's own user; 'other' asks for a name or UID. */
	type UserChoice = '' | 'root' | 'other';
	type Status = 'loading' | 'idle' | 'connecting' | 'connected' | 'closed' | 'failed';

	let shell = $state<Shell>('auto');
	let custom = $state('');
	let userChoice = $state<UserChoice>('');
	let otherUser = $state('');
	let status = $state<Status>('loading');
	/** Exit reason or error of the last session. */
	let detail = $state('');
	/** Whether the server records the current session (sent when it starts). */
	let recording = $state(false);

	let host: HTMLDivElement | undefined = $state();
	let connectButton: HTMLButtonElement | undefined = $state();
	let handle: TerminalHandle | undefined;
	let ws: WebSocket | undefined;
	let userClosed = false;

	const live = $derived(status === 'connecting' || status === 'connected');
	const command = $derived(shell === 'custom' ? custom.trim() : shell === 'auto' ? '' : shell);
	const user = $derived(
		userChoice === 'other' ? otherUser.trim() : userChoice === 'root' ? 'root' : ''
	);
	const canConnect = $derived(
		status !== 'loading' &&
			!live &&
			(shell !== 'custom' || !!command) &&
			(userChoice !== 'other' || !!user)
	);
	const defaultUserLabel = $derived(defaultUser.trim() || 'root');
	const uid = $props.id();

	function send(msg: object) {
		if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg));
	}

	function socketUrl(term: TerminalHandle['term']): string {
		return apiSocketUrl(socketPath ?? `${containerPath(envId, containerId)}/exec`, {
			cmd: command || undefined,
			user: user || undefined,
			cols: term.cols,
			rows: term.rows
		});
	}

	/** Errors before the upgrade arrive as HTTP JSON; a WebSocket cannot read them. */
	async function explainFailure(url: string): Promise<string> {
		return (await explainSocketFailure(url)).message ?? m.terminal_failed_generic();
	}

	function connect() {
		if (!handle || !canConnect) return;
		const term = handle.term;
		try {
			handle.fit.fit();
		} catch {
			// Keep the previous size.
		}
		term.reset();
		detail = '';
		recording = false;
		userClosed = false;
		status = 'connecting';
		const url = socketUrl(term);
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
			else if (typeof ev.data === 'string') {
				// Text frames carry session info; output is always binary.
				try {
					const msg = JSON.parse(ev.data) as { type?: string; recording?: boolean };
					if (msg.type === 'session') recording = !!msg.recording;
				} catch {
					// Not ours.
				}
			}
		};
		socket.onclose = async (ev) => {
			if (ws !== socket) return;
			ws = undefined;
			recording = false;
			if (!opened) {
				status = 'failed';
				detail = await explainFailure(url);
				term.write(`\r\n\x1b[31m${detail}\x1b[0m\r\n`);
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
		let disposed = false;
		let observer: ResizeObserver | undefined;
		const subs: { dispose(): void }[] = [];

		void createTerminal(host!, { label: m.terminal_input_label({ name }) }).then((h) => {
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
			case 'connecting':
				return m.terminal_status_connecting();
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
	class="on-dark flex h-[min(72vh,640px)] min-h-[560px] flex-col overflow-hidden rounded-(--radius-card) bg-term"
	aria-label={m.terminal_region({ name })}
>
	<form
		class="flex items-center gap-1.5 border-b border-term-line bg-term-bar px-3 py-2.5 text-[13px] text-term-ink"
		onsubmit={(e) => {
			e.preventDefault();
			if (live) disconnect();
			else connect();
		}}
	>
		<h2 class="mr-1 shrink-0 font-semibold text-[#f8fafc]">{m.ctr_term_title()}</h2>
		<select
			class="h-[30px] max-w-40 shrink-0 rounded-md border border-nav-line bg-nav-raised px-1.5 font-mono text-xs font-medium text-[#f8fafc] [field-sizing:content]"
			title={m.terminal_shell()}
			aria-label={m.terminal_shell()}
			bind:value={shell}
			disabled={live}
		>
			<option value="auto">{m.ctr_term_shell_auto()}</option>
			<option value="sh">/bin/sh</option>
			<option value="bash">/bin/bash</option>
			<option value="custom">{m.terminal_shell_custom()}</option>
		</select>
		{#if shell === 'custom'}
			<input
				class="h-[30px] w-36 min-w-0 shrink rounded-md border border-nav-line bg-nav-raised px-2 font-mono text-xs text-[#f8fafc] placeholder:text-nav-muted"
				aria-label={m.terminal_command()}
				placeholder={m.terminal_command_placeholder()}
				bind:value={custom}
				maxlength={512}
				disabled={live}
				autocomplete="off"
				spellcheck={false}
			/>
		{/if}
		{#if !socketPath}
			<select
				class="h-[30px] max-w-44 min-w-0 shrink rounded-md border border-nav-line bg-nav-raised px-1.5 text-xs font-medium text-[#f8fafc] [field-sizing:content]"
				aria-label={m.terminal_user()}
				bind:value={userChoice}
				disabled={live}
			>
				<option value="">{m.ctr_term_user({ user: defaultUserLabel })}</option>
				{#if defaultUserLabel !== 'root'}
					<option value="root">{m.ctr_term_user({ user: 'root' })}</option>
				{/if}
				<option value="other">{m.ctr_term_user_other()}</option>
			</select>
			{#if userChoice === 'other'}
				<input
					class="h-[30px] w-28 min-w-0 shrink rounded-md border border-nav-line bg-nav-raised px-2 font-mono text-xs text-[#f8fafc] placeholder:text-nav-muted"
					aria-label={m.terminal_user()}
					placeholder={m.terminal_user_placeholder()}
					bind:value={otherUser}
					disabled={live}
					autocomplete="off"
					spellcheck={false}
				/>
			{/if}
		{/if}
		<span class="min-w-0 flex-1"></span>
		{#if status === 'connected' && recording}
			<span
				class="inline-flex shrink-0 items-center gap-1.5 text-xs whitespace-nowrap text-[#fbbf24]"
			>
				<span class="size-[7px] rounded-full bg-[#ef4444]" aria-hidden="true"></span>
				{m.ctr_term_recording()}
			</span>
		{/if}
		<button
			bind:this={connectButton}
			type="submit"
			class="inline-flex h-[30px] shrink-0 items-center gap-1.5 rounded-md border px-2.5 text-xs font-semibold whitespace-nowrap
				{live
				? 'border-[#7f1d1d] text-[#fca5a5] hover:bg-[#7f1d1d]/30'
				: 'border-nav-accent-line bg-brand-blue text-white hover:bg-brand-blue-dark'} disabled:opacity-50"
			disabled={!live && !canConnect}
		>
			{#if live}
				{m.terminal_disconnect()}
			{:else}
				{m.terminal_connect()}
			{/if}
		</button>
	</form>

	<div class="relative min-h-0 flex-1 px-2 py-2">
		<div bind:this={host} class="h-full w-full" aria-describedby="{uid}-hint"></div>
		{#if status === 'idle' || status === 'loading'}
			<div class="absolute inset-0 grid place-items-center p-6 text-center">
				<div>
					<TerminalSquare class="mx-auto size-7 text-brand-cyan" aria-hidden="true" />
					<p class="mt-2 text-sm font-semibold text-[#f8fafc]">{m.ctr_term_idle_title()}</p>
					<p class="mt-1 max-w-72 text-xs text-nav-muted">{m.ctr_term_idle_hint()}</p>
				</div>
			</div>
		{/if}
	</div>

	<div
		class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-t border-term-line px-3.5 py-2.5 text-xs text-nav-muted"
	>
		{#if status === 'failed' || status === 'closed' || status === 'connecting'}
			<span role="status" class="flex items-center gap-2">
				<span
					class="size-[7px] rounded-full {status === 'failed'
						? 'bg-status-danger'
						: status === 'connecting'
							? 'bg-brand-cyan'
							: 'bg-dot-neutral'}"
					aria-hidden="true"
				></span>
				{statusText}
			</span>
		{:else}
			<span role="status" class="sr-only">{statusText}</span>
		{/if}
		<span id="{uid}-hint">
			{m.ctr_term_audit_before()}
			<span class="font-mono text-term-ink">container:exec</span>
			{m.ctr_term_audit_after()}
			<span class="sr-only">{m.terminal_leave_hint()}</span>
		</span>
	</div>
</section>
