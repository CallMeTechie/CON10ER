<script lang="ts">
	// Live logs of all tasks of a swarm service (or one task), newest first.
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { downloadText } from '#lib/download.ts';
	import { timestampKey } from '#lib/logs.ts';
	import { apiSocketUrl } from '#lib/ws.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { logLevel, TASK_COLORS, type ServiceLogLine, type SwarmTask } from '#lib/swarm.ts';

	let {
		envId,
		serviceId,
		serviceName,
		tasks
	}: { envId: string; serviceId: string; serviceName: string; tasks: SwarmTask[] } = $props();

	const MAX_LINES = 300;
	let lines = $state<ServiceLogLine[]>([]);
	let live = $state(false);
	let taskId = $state('');
	let nextKey = 0;
	const colors = new Map<string, string>();

	const taskName = $derived(tasks.find((t) => t.id === taskId)?.name ?? '');

	function colorOf(task: string): string {
		let c = colors.get(task);
		if (!c) {
			c = TASK_COLORS[colors.size % TASK_COLORS.length] ?? '';
			colors.set(task, c);
		}
		return c;
	}

	function clock(ts: string | undefined): string {
		if (!ts) return '';
		const d = new Date(ts);
		if (Number.isNaN(d.getTime())) return '';
		const p = (n: number) => String(n).padStart(2, '0');
		return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
	}

	function levelClass(level: string): string {
		return `whitespace-pre ${level.startsWith('WARN') ? 'text-[#FBBF24]' : 'text-[#F87171]'}`;
	}

	/** Inserts a line in time order (newest first); most lines arrive in order. */
	function insert(l: ServiceLogLine) {
		const key = l.time ? timestampKey(l.time) : '';
		const next = lines.slice();
		let i = 0;
		while (
			i < next.length &&
			key &&
			(next[i]?.time ? timestampKey(next[i]?.time ?? '') : '') > key
		) {
			i++;
		}
		next.splice(i, 0, l);
		if (next.length > MAX_LINES) next.length = MAX_LINES;
		lines = next;
	}

	$effect(() => {
		const path = `/environments/${encodeURIComponent(envId)}/swarm/services/${encodeURIComponent(serviceId)}/logs/stream`;
		const url = apiSocketUrl(path, { tail: 50, task: taskId || undefined });
		lines = [];
		colors.clear();
		let closed = false;
		let ws: WebSocket | undefined;
		let retry: ReturnType<typeof setTimeout> | undefined;
		const connect = () => {
			ws = new WebSocket(url);
			ws.onopen = () => (live = true);
			ws.onmessage = (ev) => {
				try {
					const msg = JSON.parse(String(ev.data)) as Omit<ServiceLogLine, 'key'>;
					insert({ ...msg, key: nextKey++ });
				} catch {
					// Ignore malformed messages.
				}
			};
			ws.onclose = () => {
				live = false;
				if (!closed) retry = setTimeout(connect, 5000);
			};
		};
		connect();
		return () => {
			closed = true;
			if (retry) clearTimeout(retry);
			ws?.close();
		};
	});

	const menu: MenuEntry[] = $derived([
		{ label: m.swarm_logs_all_tasks(), onselect: () => (taskId = '') },
		'separator',
		...tasks
			.filter((t, i, all) => all.findIndex((o) => o.name === t.name) === i)
			.map((t) => ({ label: `${t.name} · ${t.nodeName ?? ''}`, onselect: () => (taskId = t.id) }))
	]);

	async function download() {
		try {
			const text = await call(
				api.GET('/environments/{envId}/swarm/services/{serviceId}/logs', {
					params: {
						path: { envId, serviceId },
						query: { tail: '5000', timestamps: true, task: taskId || undefined }
					},
					parseAs: 'text'
				})
			);
			downloadText(`${taskName || serviceName}.log`, String(text));
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}
</script>

<section
	aria-label={m.swarm_logs_label()}
	class="on-dark flex min-h-[340px] min-w-0 flex-col overflow-hidden rounded-xl bg-brand-anthracite"
>
	<div
		class="flex items-center justify-between gap-3 border-b border-nav-line px-4 py-3 text-[#E2E8F0]"
	>
		<b class="truncate text-sm">
			{m.swarm_logs_title({ name: serviceName, scope: taskName || m.swarm_logs_all_tasks() })}
		</b>
		<span class="flex shrink-0 items-center gap-2 text-xs text-nav-muted">
			<span class="size-2 rounded-full {live ? 'bg-brand-mint' : 'bg-nav-muted'}"></span>
			{live ? m.swarm_logs_live() : m.swarm_logs_paused()}
		</span>
	</div>
	<!-- The lines scroll inside: the panel takes the height of the service panel next to it. -->
	<div class="relative min-h-[240px] flex-1">
		<div
			class="absolute inset-0 flex flex-col overflow-y-auto px-4 py-3 font-mono text-xs leading-[1.75] text-nav-ink"
			role="log"
			aria-live="off"
		>
			{#each lines as l (l.key)}
				{@const lv = logLevel(l.line)}
				<div class="flex">
					<span class="shrink-0 whitespace-pre {colorOf(l.task)}">{l.task}</span>
					<span class="whitespace-pre">{`  ${clock(l.time)} ${lv.before}`}</span>
					{#if lv.level}
						<span class={levelClass(lv.level)}>{lv.level}</span>
						<span class="whitespace-pre">{lv.after}</span>
					{/if}
				</div>
			{:else}
				<span class="text-nav-muted">{m.swarm_logs_empty()}</span>
			{/each}
		</div>
	</div>
	<div class="mt-auto flex gap-2 border-t border-nav-line px-4 py-2.5">
		<Menu
			label={m.swarm_logs_pick_task()}
			items={menu}
			align="start"
			dark
			triggerClass="h-[30px] rounded-md border border-nav-line bg-nav-raised px-2.5 text-xs font-medium text-[#E2E8F0] hover:border-nav-accent-line"
		>
			{#snippet trigger()}{m.swarm_logs_pick_task()}{/snippet}
		</Menu>
		<button
			type="button"
			class="h-[30px] rounded-md border border-nav-line bg-nav-raised px-2.5 text-xs font-medium text-[#E2E8F0] hover:border-nav-accent-line"
			onclick={download}
		>
			{m.swarm_logs_download()}
		</button>
	</div>
</section>
