<script lang="ts">
	import { Plug, Unplug } from '@lucide/svelte';
	import { onMount } from 'svelte';
	import { apiSocketUrl, containerPath } from '#lib/ws.ts';
	import { createTerminal, type TerminalHandle } from '#lib/terminal.ts';
	import { m } from '#lib/i18n.ts';

	let { envId, containerId, name }: { envId: string; containerId: string; name: string } = $props();

	type Shell = 'auto' | 'sh' | 'bash' | 'custom';
	type Status = 'loading' | 'idle' | 'connecting' | 'connected' | 'closed' | 'failed';

	let shell = $state<Shell>('auto');
	let custom = $state('');
	let user = $state('');
	let status = $state<Status>('loading');
	/** Exit reason or error of the last session. */
	let detail = $state('');

	let host: HTMLDivElement | undefined = $state();
	let connectButton: HTMLButtonElement | undefined = $state();
	let handle: TerminalHandle | undefined;
	let ws: WebSocket | undefined;
	let userClosed = false;

	const live = $derived(status === 'connecting' || status === 'connected');
	const command = $derived(shell === 'custom' ? custom.trim() : shell === 'auto' ? '' : shell);
	const canConnect = $derived(status !== 'loading' && !live && (shell !== 'custom' || !!command));
	const uid = $props.id();

	function send(msg: object) {
		if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg));
	}

	function socketUrl(term: TerminalHandle['term']): string {
		return apiSocketUrl(`${containerPath(envId, containerId)}/exec`, {
			cmd: command || undefined,
			user: user.trim() || undefined,
			cols: term.cols,
			rows: term.rows
		});
	}

	/** Errors before the upgrade arrive as HTTP JSON; a WebSocket cannot read them. */
	async function explainFailure(url: string): Promise<string> {
		try {
			const res = await fetch(url.replace(/^ws/, 'http'), { credentials: 'same-origin' });
			const body: unknown = await res.json().catch(() => undefined);
			if (body && typeof body === 'object' && 'message' in body) {
				return String((body as { message: unknown }).message);
			}
		} catch {
			// Fall through to the generic text.
		}
		return m.terminal_failed_generic();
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
			else if (typeof ev.data === 'string') term.write(ev.data);
		};
		socket.onclose = async (ev) => {
			if (ws !== socket) return;
			ws = undefined;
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
	class="on-dark flex flex-col overflow-hidden rounded-(--radius-card) bg-term"
	aria-label={m.terminal_region({ name })}
>
	<form
		class="flex flex-wrap items-end gap-3 border-b border-term-line bg-term-bar px-3 py-2.5 text-[13px] text-term-ink"
		onsubmit={(e) => {
			e.preventDefault();
			if (live) disconnect();
			else connect();
		}}
	>
		<label class="flex flex-col gap-1">
			<span class="text-xs font-medium text-nav-muted">{m.terminal_shell()}</span>
			<select
				class="h-8 rounded-md border border-nav-line bg-nav-raised px-2 text-[13px] text-brand-light"
				bind:value={shell}
				disabled={live}
			>
				<option value="auto">{m.terminal_shell_auto()}</option>
				<option value="sh">sh</option>
				<option value="bash">bash</option>
				<option value="custom">{m.terminal_shell_custom()}</option>
			</select>
		</label>
		{#if shell === 'custom'}
			<label class="flex min-w-48 flex-1 flex-col gap-1">
				<span class="text-xs font-medium text-nav-muted">{m.terminal_command()}</span>
				<input
					class="h-8 rounded-md border border-nav-line bg-nav-raised px-2 font-mono text-[13px] text-brand-light placeholder:text-nav-muted"
					placeholder={m.terminal_command_placeholder()}
					bind:value={custom}
					maxlength={512}
					disabled={live}
					autocomplete="off"
					spellcheck={false}
				/>
			</label>
		{/if}
		<label class="flex w-48 flex-col gap-1">
			<span class="text-xs font-medium text-nav-muted">
				{m.terminal_user()} <span class="font-normal">({m.field_optional()})</span>
			</span>
			<input
				class="h-8 rounded-md border border-nav-line bg-nav-raised px-2 font-mono text-[13px] text-brand-light placeholder:text-nav-muted"
				placeholder={m.terminal_user_placeholder()}
				bind:value={user}
				disabled={live}
				autocomplete="off"
				spellcheck={false}
			/>
		</label>
		<button
			bind:this={connectButton}
			type="submit"
			class="inline-flex h-8 items-center gap-1.5 rounded-md border px-3 text-xs font-semibold whitespace-nowrap
				{live
				? 'border-nav-line text-term-ink hover:bg-nav-raised'
				: 'border-nav-accent-line bg-brand-blue text-white hover:bg-brand-blue-dark'} disabled:opacity-50"
			disabled={!live && !canConnect}
		>
			{#if live}
				<Unplug class="size-3.5" aria-hidden="true" />{m.terminal_disconnect()}
			{:else}
				<Plug class="size-3.5" aria-hidden="true" />{m.terminal_connect()}
			{/if}
		</button>
	</form>

	<div class="h-[min(65vh,640px)] min-h-80 px-2 py-2">
		<div bind:this={host} class="h-full w-full" aria-describedby="{uid}-hint"></div>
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
						: status === 'connecting'
							? 'bg-brand-cyan'
							: 'bg-dot-neutral'}"
				aria-hidden="true"
			></span>
			{statusText}
		</span>
		<span id="{uid}-hint" class="flex flex-wrap gap-x-4">
			<span>{m.terminal_audit_note()}</span>
			<span>{m.terminal_leave_hint()}</span>
		</span>
	</div>
</section>
