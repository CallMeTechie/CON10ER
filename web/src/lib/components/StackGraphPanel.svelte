<script lang="ts">
	import { Database, X } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import StackServicesPanel from './StackServicesPanel.svelte';
	import {
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackOperation
	} from '#lib/api/client.ts';
	import {
		addDependency,
		addNetwork,
		addPort,
		addService,
		addVolume,
		attachNetwork,
		changeLabel,
		composeChanges,
		ComposeEditError,
		detachNetwork,
		NAME_RE,
		removeDependency,
		removeEnv,
		removeMount,
		removePort,
		removeService,
		removeVolume,
		setEnv,
		setImage,
		setRestart,
		type ComposeChange
	} from '#lib/compose-edit.ts';
	import { composeGraph, levels, type GraphService } from '#lib/compose-graph.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		stack,
		compose,
		baseline,
		canWrite,
		canDeploy,
		busy,
		onstarted,
		onedit,
		onshowdiff
	}: {
		stack: StackDetail;
		/** Current editor content (may be unsaved). */
		compose: string;
		/** What the changes are counted against: the deployed revision, else the saved draft. */
		baseline: string;
		canWrite: boolean;
		canDeploy: boolean;
		busy: boolean;
		onstarted: (op: StackOperation) => void;
		/** New compose.yaml text after an edit in the graph. */
		onedit: (compose: string) => void;
		onshowdiff: () => void;
	} = $props();

	const model = $derived(composeGraph(compose, stack.secretNames));
	const changes = $derived(composeChanges(baseline, compose) ?? []);

	// --- layout ---

	interface Pos {
		x: number;
		y: number;
	}
	interface Rect extends Pos {
		w: number;
		h: number;
	}
	const svcKey = (n: string) => `service:${n}`;
	const volKey = (n: string) => `volume:${n}`;

	let stored = $state<Record<string, Pos>>({});
	let layoutLoaded = $state(false);
	let sizes = $state<Record<string, { w: number; h: number }>>({});

	$effect(() => {
		const id = stack.id ?? '';
		untrack(() => void loadLayout(id));
	});

	async function loadLayout(id: string) {
		try {
			const l = await call(
				api.GET('/stacks/{stackId}/layout', { params: { path: { stackId: id } } })
			);
			stored = l.positions;
		} catch {
			// Without a stored layout the view arranges itself.
		}
		layoutLoaded = true;
	}

	let saveTimer: ReturnType<typeof setTimeout> | undefined;
	function saveLayout() {
		if (!canWrite) return;
		clearTimeout(saveTimer);
		saveTimer = setTimeout(async () => {
			try {
				await call(
					api.PUT('/stacks/{stackId}/layout', {
						params: { path: { stackId: stack.id ?? '' } },
						body: { positions: $state.snapshot(stored) }
					})
				);
			} catch (err) {
				toasts.error(m.stk2_layout_save_failed(), errorMessage(err));
			}
		}, 500);
	}
	$effect(() => () => clearTimeout(saveTimer));

	function measure(k: string, dim: 'w' | 'h', v: number | null | undefined) {
		if (v == null || v <= 0) return;
		const cur = size(k);
		if (cur[dim] !== v) sizes[k] = { ...cur, [dim]: v };
	}

	const size = (k: string) =>
		sizes[k] ?? (k.startsWith('volume:') ? { w: 140, h: 36 } : { w: 190, h: 140 });

	/** Positions for nodes without a stored one: columns by dependency depth. */
	function autoLayout(): Record<string, Pos> {
		const out: Record<string, Pos> = {};
		if (!model) return out;
		const lv = levels(model.services);
		const cols: GraphService[][] = [];
		for (const s of model.services) (cols[lv.get(s.name) ?? 0] ??= []).push(s);
		let x = 40;
		for (const col of cols) {
			if (!col) continue;
			let y = 48;
			let w = 0;
			for (const s of col) {
				const sz = size(svcKey(s.name));
				out[svcKey(s.name)] = { x, y };
				y += sz.h + 110;
				w = Math.max(w, sz.w);
			}
			x += w + 90;
		}
		// Volumes below the first service that mounts them.
		const below: Record<string, number> = {};
		for (const v of model.volumes) {
			const user = model.services.find((s) =>
				s.mounts.some((mt) => mt.kind === 'volume' && mt.source === v)
			);
			const at = user ? out[svcKey(user.name)] : undefined;
			if (user && at) {
				const sz = size(svcKey(user.name));
				const n = (below[user.name] = (below[user.name] ?? 0) + 1) - 1;
				out[volKey(v)] = {
					x: at.x + Math.max(0, (sz.w - 140) / 2) + n * 160,
					y: at.y + sz.h + 50
				};
			} else {
				out[volKey(v)] = { x, y: 48 };
				x += 160;
			}
		}
		return out;
	}

	const positions = $derived.by(() => {
		const auto = autoLayout();
		const out: Record<string, Pos> = {};
		for (const [k, p] of Object.entries(auto)) out[k] = stored[k] ?? p;
		return out;
	});

	function rect(k: string): Rect | undefined {
		const p = positions[k];
		if (!p) return undefined;
		return { ...p, ...size(k) };
	}

	function arrange() {
		stored = {};
		stored = autoLayout();
		saveLayout();
	}

	// --- edges ---

	const PORT = 54;
	function route(a: Rect, b: Rect): string {
		const aR = a.x + a.w;
		const aB = a.y + a.h;
		const bR = b.x + b.w;
		const bB = b.y + b.h;
		const acx = a.x + a.w / 2;
		const bcx = b.x + b.w / 2;
		const exitY = a.y + Math.min(a.h / 2, PORT);
		const lo = Math.max(a.x, b.x) + 16;
		const hi = Math.min(aR, bR) - 16;
		if (b.y >= aB + 12) {
			if (lo <= hi) return `M${Math.round((lo + hi) / 2)},${aB} V${b.y - 2}`;
			return `M${bcx > acx ? aR : a.x},${exitY} H${bcx} V${b.y - 2}`;
		}
		if (bB + 12 <= a.y) {
			if (lo <= hi) return `M${Math.round((lo + hi) / 2)},${a.y} V${bB + 2}`;
			return `M${bcx > acx ? aR : a.x},${exitY} H${bcx} V${bB + 2}`;
		}
		const ylo = Math.max(a.y, b.y) + 12;
		const yhi = Math.min(aB, bB) - 12;
		const y = Math.min(Math.max(a.y, b.y) + PORT, yhi);
		const entryY = b.y + Math.min(b.h / 2, PORT);
		if (b.x >= aR) {
			if (ylo <= yhi) return `M${aR},${y} H${b.x - 2}`;
			const mid = Math.round((aR + b.x) / 2);
			return `M${aR},${exitY} H${mid} V${entryY} H${b.x - 2}`;
		}
		if (bR <= a.x) {
			if (ylo <= yhi) return `M${a.x},${y} H${bR + 2}`;
			const mid = Math.round((a.x + bR) / 2);
			return `M${a.x},${exitY} H${mid} V${entryY} H${bR + 2}`;
		}
		return `M${acx},${a.y + a.h / 2} L${bcx},${b.y + b.h / 2}`;
	}

	const edges = $derived.by(() => {
		const out: { id: string; d: string }[] = [];
		for (const s of model?.services ?? []) {
			const a = rect(svcKey(s.name));
			for (const dep of s.dependsOn) {
				const b = rect(svcKey(dep));
				if (a && b) out.push({ id: `${s.name}>${dep}`, d: route(a, b) });
			}
		}
		return out;
	});

	const volumeEdges = $derived.by(() => {
		const out: { id: string; d: string }[] = [];
		for (const s of model?.services ?? []) {
			const a = rect(svcKey(s.name));
			for (const mt of s.mounts) {
				if (mt.kind !== 'volume') continue;
				const b = rect(volKey(mt.source));
				if (!a || !b) continue;
				const lo = Math.max(a.x, b.x) + 10;
				const hi = Math.min(a.x + a.w, b.x + b.w) - 10;
				const d =
					b.y >= a.y + a.h && lo <= hi
						? `M${Math.round((lo + hi) / 2)},${a.y + a.h} V${b.y}`
						: route(a, b);
				out.push({ id: `${s.name}~${mt.source}~${mt.index}`, d });
			}
		}
		return out;
	});

	/** Target paths of a volume, for the caption under its node. */
	function volumeTargets(v: string): string {
		const targets = new Set<string>();
		for (const s of model?.services ?? [])
			for (const mt of s.mounts)
				if (mt.kind === 'volume' && mt.source === v) targets.add(mt.target);
		return [...targets].join(', ');
	}

	function volumeUsers(v: string): { s: string; t: string }[] {
		return (model?.services ?? []).flatMap((s) =>
			s.mounts
				.filter((mt) => mt.kind === 'volume' && mt.source === v)
				.map((mt) => ({ s: s.name, t: mt.target }))
		);
	}

	// --- zoom and canvas size ---

	const ZOOMS = [50, 67, 75, 90, 100, 110, 125, 150];
	let zoom = $state(100);
	const z = $derived(zoom / 100);
	let canvasWidth = $state(800);
	const extent = $derived.by(() => {
		let w = 0;
		let h = 0;
		for (const k of Object.keys(positions)) {
			const r = rect(k);
			if (!r) continue;
			w = Math.max(w, r.x + r.w);
			h = Math.max(h, r.y + r.h + (k.startsWith('volume:') ? 30 : 0));
		}
		return { w: w + 40, h: h + 70 };
	});
	const svgW = $derived(Math.max(canvasWidth, extent.w * z));
	const svgH = $derived(Math.max(640, extent.h * z));

	function zoomBy(step: number) {
		const i = ZOOMS.indexOf(zoom);
		zoom = ZOOMS[Math.max(0, Math.min(ZOOMS.length - 1, (i < 0 ? 4 : i) + step))] ?? 100;
	}

	// --- selection and dragging ---

	let selected = $state<string | undefined>();
	$effect(() => {
		// Pick the first service once the model is there; drop a selection that vanished.
		const keys = new Set(Object.keys(positions));
		const first = model?.services[0]?.name;
		untrack(() => {
			if (selected && !keys.has(selected)) selected = undefined;
			if (!selected && first) selected = svcKey(first);
		});
	});

	let drag:
		| { key: string; id: number; sx: number; sy: number; ox: number; oy: number; moved: boolean }
		| undefined;

	function onPointerDown(e: PointerEvent, key: string) {
		if (e.button !== 0) return;
		const p = positions[key];
		if (!p) return;
		drag = { key, id: e.pointerId, sx: e.clientX, sy: e.clientY, ox: p.x, oy: p.y, moved: false };
	}

	function onPointerMove(e: PointerEvent) {
		if (!drag || e.pointerId !== drag.id || !canWrite) return;
		const dx = (e.clientX - drag.sx) / z;
		const dy = (e.clientY - drag.sy) / z;
		if (!drag.moved && Math.hypot(dx, dy) < 4) return;
		drag.moved = true;
		stored = {
			...stored,
			[drag.key]: {
				x: Math.max(0, Math.round(drag.ox + dx)),
				y: Math.max(0, Math.round(drag.oy + dy))
			}
		};
	}

	function onPointerUp(e: PointerEvent) {
		if (!drag || e.pointerId !== drag.id) return;
		const d = drag;
		drag = undefined;
		if (d.moved) saveLayout();
		else selected = d.key;
	}

	function onNodeKey(e: KeyboardEvent, key: string) {
		if (e.key === 'Enter' || e.key === ' ') {
			e.preventDefault();
			selected = key;
			return;
		}
		const step = e.shiftKey ? 64 : 16;
		const delta: Record<string, [number, number]> = {
			ArrowLeft: [-step, 0],
			ArrowRight: [step, 0],
			ArrowUp: [0, -step],
			ArrowDown: [0, step]
		};
		const d = delta[e.key];
		const p = positions[key];
		if (!d || !p || !canWrite) return;
		e.preventDefault();
		stored = { ...stored, [key]: { x: Math.max(0, p.x + d[0]), y: Math.max(0, p.y + d[1]) } };
		saveLayout();
	}

	// --- edits ---

	function edit(fn: (src: string) => string) {
		if (!canWrite) return;
		try {
			const next = fn(compose);
			if (next !== compose) onedit(next);
		} catch (err) {
			toasts.error(
				m.stk2_edit_failed(),
				err instanceof ComposeEditError ? err.message : errorMessage(err)
			);
		}
	}

	const selService = $derived(
		selected?.startsWith('service:')
			? model?.services.find((s) => svcKey(s.name) === selected)
			: undefined
	);
	const selVolume = $derived(
		selected?.startsWith('volume:') ? selected.slice('volume:'.length) : undefined
	);

	const changedServices = $derived(new Set(changes.map((c) => c.service).filter(Boolean)));
	function changeOf(svc: string, key: string, entry?: string): ComposeChange | undefined {
		return changes.find(
			(c) =>
				c.service === svc && c.key === key && (entry == null || c.entry === entry) && c.kind !== '-'
		);
	}

	// Inspector inputs
	let imageDraft = $state('');
	let portDraft = $state('');
	let portInternal = $state(false);
	let addingPort = $state(false);
	let envName = $state('');
	let envValue = $state('');
	let addingEnv = $state(false);
	// Strings, not the service object: the model is rebuilt on every refresh of the
	// stack page, and a new object must not overwrite the image being typed.
	const selName = $derived(selService?.name);
	const selImage = $derived(selService?.image);
	$effect(() => {
		const name = selName;
		const image = selImage;
		untrack(() => {
			imageDraft = image ?? '';
			void name;
		});
	});
	$effect(() => {
		void selected;
		untrack(() => {
			addingPort = false;
			addingEnv = false;
		});
	});

	function commitImage() {
		if (!selService || imageDraft.trim() === (selService.image ?? '')) return;
		const name = selService.name;
		const image = imageDraft;
		edit((src) => setImage(src, name, image));
	}

	function submitPort(e: SubmitEvent) {
		e.preventDefault();
		if (!selService) return;
		const v = portDraft.trim();
		if (!/^[0-9a-zA-Z.:/[\]-]+$/.test(v)) {
			toasts.error(m.stk2_port_invalid());
			return;
		}
		const name = selService.name;
		const internal = portInternal;
		edit((src) => addPort(src, name, v, internal));
		portDraft = '';
		addingPort = false;
	}

	function submitEnv(e: SubmitEvent) {
		e.preventDefault();
		if (!selService) return;
		const k = envName.trim();
		if (!/^[A-Za-z_][A-Za-z0-9_.-]*$/.test(k)) {
			toasts.error(m.stk2_env_invalid());
			return;
		}
		const name = selService.name;
		const value = envValue;
		edit((src) => setEnv(src, name, k, value));
		envName = '';
		envValue = '';
		addingEnv = false;
	}

	const RESTARTS = ['no', 'always', 'on-failure', 'unless-stopped'];

	// Toolbar dialogs
	let dialog = $state<'service' | 'volume' | 'network' | undefined>();
	let dlgName = $state('');
	let dlgImage = $state('');
	let dlgTarget = $state('');
	let dlgAttach = $state(true);
	let dlgOpen = $state(false);

	function openDialog(kind: 'service' | 'volume' | 'network') {
		dialog = kind;
		dlgName = '';
		dlgImage = '';
		dlgTarget = '';
		dlgAttach = !!selService;
		dlgOpen = true;
	}

	function submitDialog(e: SubmitEvent) {
		e.preventDefault();
		const name = dlgName.trim();
		if (!NAME_RE.test(name)) {
			toasts.error(m.stk2_name_invalid());
			return;
		}
		const target = selService?.name;
		if (dialog === 'service') {
			if (model?.services.some((s) => s.name === name)) {
				toasts.error(m.stk2_service_exists({ name }));
				return;
			}
			if (!dlgImage.trim()) {
				toasts.error(m.stk2_image_missing());
				return;
			}
			const image = dlgImage;
			edit((src) => addService(src, name, image));
			selected = svcKey(name);
		} else if (dialog === 'volume') {
			const path = dlgTarget.trim();
			if (dlgAttach && target && !path.startsWith('/')) {
				toasts.error(m.stk2_target_invalid());
				return;
			}
			const mount = dlgAttach && target ? { service: target, target: path } : undefined;
			edit((src) => addVolume(src, name, mount));
		} else if (dialog === 'network') {
			const attach = dlgAttach ? target : undefined;
			edit((src) => addNetwork(src, name, attach));
		}
		dlgOpen = false;
	}

	// --- live state and colours ---

	function liveDot(name: string): string {
		const cs = stack.servicesDetail.find((s) => s.name === name)?.containers ?? [];
		if (cs.length === 0) return 'bg-dot-neutral';
		const running = cs.filter((c) => c.state === 'running').length;
		if (running === cs.length) {
			return cs.some((c) => c.health === 'unhealthy') ? 'bg-status-warning' : 'bg-dot-ok';
		}
		return running > 0 ? 'bg-status-warning' : 'bg-dot-neutral';
	}

	const NET_COLORS = [
		'bg-chip-info text-[#075985]',
		'bg-select text-brand-blue',
		'bg-chip-ok text-success-ink',
		'bg-[#f3e8ff] text-[#6b21a8]',
		'bg-chip-warn text-[#92400e]'
	];
	function netClass(n: string): string {
		const i = Math.max(0, model?.networks.indexOf(n) ?? 0);
		return NET_COLORS[i % NET_COLORS.length] ?? 'bg-chip-info text-[#075985]';
	}

	function footer(s: GraphService): string {
		const parts: string[] = [];
		if (s.env.length)
			parts.push(s.env.length === 1 ? m.stk2_vars_one() : m.stk2_vars({ count: s.env.length }));
		const secrets = s.env.filter((e) => e.secret).length;
		if (secrets)
			parts.push(secrets === 1 ? m.stk2_secrets_one() : m.stk2_secrets({ count: secrets }));
		if (s.restart && !changeOf(s.name, 'restart')) parts.push(s.restart);
		if (s.healthcheck != null) parts.push(m.stk2_healthcheck({ cmd: s.healthcheck }).trim());
		return parts.join(' · ');
	}

	const portText = (internal: boolean, label: string) =>
		internal ? m.stk2_port_internal({ port: label }) : label;

	const shownChanges = $derived(changes.slice(0, 6));
	const changeTone = (c: ComposeChange) =>
		c.kind === '+' ? 'text-success-ink' : c.kind === '-' ? 'text-danger-ink' : 'text-[#92400e]';

	const otherServices = $derived(
		(model?.services ?? [])
			.map((s) => s.name)
			.filter((n) => n !== selService?.name && !selService?.dependsOn.includes(n))
	);
	const otherNetworks = $derived(
		(model?.networks ?? []).filter((n) => !selService?.networks.includes(n))
	);
</script>

<svelte:window onpointermove={onPointerMove} onpointerup={onPointerUp} />

{#snippet chip(text: string, cls: string)}
	<span class="rounded px-1.5 py-px text-[10.5px] {cls}">{text}</span>
{/snippet}

{#snippet mono(text: string, cls: string, title?: string)}
	<span class="rounded px-1.5 py-0.5 font-mono text-[11px] {cls}" {title}>{text}</span>
{/snippet}

{#snippet remove(item: string, onclick: () => void, cls = 'text-ink-faint hover:text-danger-ink')}
	{#if canWrite}
		<button type="button" class={cls} aria-label={m.stk2_remove_item({ item })} {onclick}>
			<X class="size-3" aria-hidden="true" />
		</button>
	{/if}
{/snippet}

<div class="flex flex-col gap-5">
	{#if !model}
		<Notice kind="warning">{m.stk_graph_unreadable()}</Notice>
	{:else}
		<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_360px]">
			<section class="card flex min-w-0 flex-col overflow-hidden" aria-label={m.stk2_canvas()}>
				<div class="flex flex-wrap items-center gap-2 border-b border-line px-3.5 py-2.5">
					{#if canWrite}
						<button
							type="button"
							class="stk2-tool stk2-tool-strong"
							onclick={() => openDialog('service')}
						>
							{m.stk2_add_service()}
						</button>
						<button type="button" class="stk2-tool" onclick={() => openDialog('volume')}>
							{m.stk2_add_volume()}
						</button>
						<button type="button" class="stk2-tool" onclick={() => openDialog('network')}>
							{m.stk2_add_network()}
						</button>
						<span class="h-5 w-px bg-line" aria-hidden="true"></span>
						<button type="button" class="stk2-tool" onclick={arrange}>{m.stk2_arrange()}</button>
					{:else}
						<span class="text-xs text-ink-muted">{m.stk2_read_only()}</span>
					{/if}
					<span class="flex-1"></span>
					<span class="inline-flex overflow-hidden rounded-md border border-line">
						<button
							type="button"
							class="grid size-7 place-items-center bg-card text-sm font-semibold hover:bg-line-soft disabled:opacity-40"
							aria-label={m.stk2_zoom_out()}
							disabled={zoom === ZOOMS[0]}
							onclick={() => zoomBy(-1)}
						>
							−
						</button>
						<span
							class="grid h-7 place-items-center border-x border-line px-2 text-xs tabular-nums"
							aria-live="polite"
						>
							{zoom} %
						</span>
						<button
							type="button"
							class="grid size-7 place-items-center bg-card text-sm font-semibold hover:bg-line-soft disabled:opacity-40"
							aria-label={m.stk2_zoom_in()}
							disabled={zoom === ZOOMS[ZOOMS.length - 1]}
							onclick={() => zoomBy(1)}
						>
							+
						</button>
					</span>
				</div>

				<div class="relative">
					<div class="stk2-canvas h-[640px] overflow-auto" bind:clientWidth={canvasWidth}>
						{#if layoutLoaded}
							<svg
								width={svgW}
								height={svgH}
								class="block"
								role="group"
								aria-label={m.stk2_canvas_label({ count: model.services.length })}
							>
								<defs>
									<marker
										id="stk2-arrow"
										viewBox="0 0 10 10"
										refX="9"
										refY="5"
										markerWidth="9"
										markerHeight="9"
										markerUnits="userSpaceOnUse"
										orient="auto-start-reverse"
									>
										<path d="M0,0 L10,5 L0,10 z" fill="#64748b" />
									</marker>
								</defs>
								<g transform="scale({z})">
									{#each volumeEdges as ed (ed.id)}
										<path
											d={ed.d}
											fill="none"
											stroke="#94a3b8"
											stroke-width="2"
											stroke-dasharray="5 4"
										/>
									{/each}
									{#each edges as ed (ed.id)}
										<path
											d={ed.d}
											fill="none"
											stroke="#64748b"
											stroke-width="2"
											marker-end="url(#stk2-arrow)"
										/>
									{/each}

									{#each model.volumes as v (v)}
										{@const k = volKey(v)}
										{@const p = positions[k]}
										{@const targets = volumeTargets(v)}
										{#if p}
											<foreignObject x={p.x} y={p.y} width="300" height="70">
												<div class="flex w-max flex-col gap-1.5">
													<div
														bind:offsetWidth={null, (w) => measure(k, 'w', w)}
														bind:offsetHeight={null, (h) => measure(k, 'h', h)}
														role="button"
														tabindex="0"
														aria-pressed={selected === k}
														aria-label={m.stk2_volume_node({ name: v })}
														class="flex min-w-[140px] cursor-grab touch-none items-center gap-2 rounded-full bg-[#f8fafc] px-3 py-2 text-xs select-none active:cursor-grabbing
															{selected === k ? 'outline-2 outline-brand-blue' : ''}
															border {changes.some((c) => c.path === `volumes.${v}`) ? 'border-[#f6ddb0]' : 'border-line-strong'}"
														onpointerdown={(e) => onPointerDown(e, k)}
														onkeydown={(e) => onNodeKey(e, k)}
													>
														<Database class="size-3.5 text-ink-muted" aria-hidden="true" />
														<b class="font-mono font-medium">{v}</b>
													</div>
													{#if targets}
														<span class="text-[11px] whitespace-nowrap text-ink-muted">
															{m.stk2_volume_caption({ path: targets })}
														</span>
													{/if}
												</div>
											</foreignObject>
										{/if}
									{/each}

									{#each model.services as s (s.name)}
										{@const k = svcKey(s.name)}
										{@const p = positions[k]}
										{@const changed = changedServices.has(s.name)}
										{@const binds = s.mounts.filter((mt) => mt.kind === 'bind')}
										{@const restartChange = changeOf(s.name, 'restart')}
										{@const foot = footer(s)}
										{#if p}
											<foreignObject x={p.x} y={p.y} width="240" height="400">
												<div
													bind:offsetWidth={null, (w) => measure(k, 'w', w)}
													bind:offsetHeight={null, (h) => measure(k, 'h', h)}
													role="button"
													tabindex="0"
													aria-pressed={selected === k}
													aria-label={m.stk2_service_node({ name: s.name })}
													class="flex w-max max-w-[220px] min-w-[150px] cursor-grab touch-none flex-col gap-2 rounded-[10px] bg-card p-3 select-none active:cursor-grabbing
														{selected === k
														? 'border-2 border-brand-blue shadow-[0_0_0_4px_rgba(31,75,153,0.12)]'
														: changed
															? 'border border-[#f6ddb0] shadow-[0_2px_6px_rgba(16,24,40,0.06)]'
															: 'border border-line shadow-[0_2px_6px_rgba(16,24,40,0.06)]'}"
													onpointerdown={(e) => onPointerDown(e, k)}
													onkeydown={(e) => onNodeKey(e, k)}
												>
													<div class="flex items-center justify-between gap-1.5">
														<span class="flex min-w-0 items-center gap-1.5 text-sm font-bold">
															<span
																class="size-2 shrink-0 rounded-full {liveDot(s.name)}"
																aria-hidden="true"
															></span>
															<span class="truncate">{s.name}</span>
														</span>
														{#if changed}
															<span
																class="size-2 shrink-0 rounded-full bg-status-warning"
																title={m.stk2_changed()}
															>
																<span class="sr-only">{m.stk2_changed()}</span>
															</span>
														{/if}
													</div>
													<span class="font-mono text-[11px] break-words text-ink-muted">
														{s.image ?? (s.build ? m.stk_graph_build() : '–')}
													</span>
													{#if s.networks.length}
														<div class="flex flex-wrap gap-1">
															{#each s.networks as n (n)}{@render chip(n, netClass(n))}{/each}
														</div>
													{/if}
													{#if s.ports.length || binds.length || restartChange}
														<div class="flex flex-wrap gap-1">
															{#each s.ports as pt (pt.key + pt.index)}
																{#if changeOf(s.name, pt.key, pt.raw)}
																	{@render mono(
																		`+ ${portText(pt.internal, pt.label)}`,
																		'bg-chip-warn text-[#92400e]'
																	)}
																{:else}
																	{@render mono(portText(pt.internal, pt.label), 'bg-[#f1f3f7]')}
																{/if}
															{/each}
															{#each binds as b (b.index)}
																{@render mono(
																	b.source,
																	'bg-chip-info text-[#075985]',
																	`${b.source} → ${b.target}`
																)}
															{/each}
															{#if restartChange}
																{@render mono(
																	`restart: ${s.restart ?? '–'}`,
																	'bg-chip-warn text-[#92400e]'
																)}
															{/if}
														</div>
													{/if}
													{#if foot}
														<span class="text-[11px] text-ink-muted">{foot}</span>
													{/if}
												</div>
											</foreignObject>
										{/if}
									{/each}
								</g>
							</svg>
						{/if}
					</div>
					<div
						class="pointer-events-none absolute bottom-4 left-6 flex gap-3.5 rounded-lg border border-line bg-card px-2.5 py-1.5 text-[11px] text-ink-muted"
						aria-hidden="true"
					>
						<span class="inline-flex items-center gap-1.5">
							<span class="h-0.5 w-[18px] bg-[#64748b]"></span>depends_on
						</span>
						<span class="inline-flex items-center gap-1.5">
							<span class="w-[18px] border-t-2 border-dashed border-[#94a3b8]"></span>
							{m.stk2_legend_volume()}
						</span>
						<span class="inline-flex items-center gap-1.5">
							<span class="size-2 rounded-full bg-status-warning"></span>{m.stk2_changed()}
						</span>
					</div>
				</div>

				{#if changes.length}
					<div
						class="flex flex-wrap items-center gap-x-4 gap-y-2.5 border-t border-line bg-[#fffaf0] px-3.5 py-3 text-xs"
						aria-live="polite"
					>
						<b class="text-[13px] text-[#92400e]">
							{changes.length === 1
								? m.stk2_changes_one()
								: m.stk2_changes({ count: changes.length })}
						</b>
						{#each shownChanges as c, i (i)}
							<span class="font-mono {changeTone(c)}">{changeLabel(c)}</span>
						{/each}
						{#if changes.length > shownChanges.length}
							<span class="text-ink-muted">
								{m.stk2_more_changes({ count: changes.length - shownChanges.length })}
							</span>
						{/if}
						<span class="flex-1"></span>
						<button
							type="button"
							class="text-[13px] font-semibold text-brand-blue hover:underline"
							onclick={onshowdiff}
						>
							{m.stk2_show_diff()}
						</button>
					</div>
				{/if}
			</section>

			<aside class="card flex min-w-0 flex-col" aria-label={m.stk2_inspector()}>
				{#if selService}
					{@const s = selService}
					<div class="flex items-center justify-between gap-2 border-b border-line px-4 py-3.5">
						<span class="flex min-w-0 flex-col gap-0.5">
							<span class="label-caps">{m.stk2_service()}</span>
							<b class="truncate font-display text-base">{s.name}</b>
						</span>
						{#if canWrite}
							<button
								type="button"
								class="h-[30px] rounded-md border border-[#f5b5b5] bg-card px-2.5 text-xs font-semibold text-danger-ink hover:bg-chip-error"
								onclick={() => edit((src) => removeService(src, s.name))}
							>
								{m.stk2_remove()}
							</button>
						{/if}
					</div>
					<div class="flex flex-col gap-3.5 px-4 py-3.5">
						<label class="flex flex-col gap-1.5">
							<span class="stk2-label">Image</span>
							<input
								class="input h-9 font-mono text-xs"
								bind:value={imageDraft}
								disabled={!canWrite}
								onchange={commitImage}
								onkeydown={(e) => e.key === 'Enter' && commitImage()}
							/>
						</label>

						<div class="flex flex-col gap-1.5">
							<span class="stk2-label">{m.stk2_ports()}</span>
							<div class="flex flex-wrap items-center gap-1.5">
								{#each s.ports as pt (pt.key + pt.index)}
									<span
										class="inline-flex items-center gap-1.5 rounded-md px-2 py-1.5 font-mono text-xs
											{changeOf(s.name, pt.key, pt.raw) ? 'bg-chip-ok text-success-ink' : 'bg-[#f1f3f7]'}"
									>
										{pt.internal ? m.stk2_port_internal_long({ port: pt.raw }) : pt.raw}
										{@render remove(pt.raw, () =>
											edit((src) => removePort(src, s.name, pt.key, pt.index))
										)}
									</span>
								{:else}
									<span class="text-xs text-ink-muted">{m.stk2_none()}</span>
								{/each}
								<span class="flex-1"></span>
								{#if canWrite && !addingPort}
									<button type="button" class="stk2-small" onclick={() => (addingPort = true)}>
										{m.stk2_add_port()}
									</button>
								{/if}
							</div>
							{#if addingPort}
								<form class="flex flex-wrap items-center gap-2" onsubmit={submitPort}>
									<input
										class="input h-8 w-32 font-mono text-xs"
										placeholder="80:8080"
										aria-label={m.stk2_port()}
										bind:value={portDraft}
									/>
									<label class="flex items-center gap-1.5 text-xs">
										<input
											type="checkbox"
											class="accent-brand-blue"
											bind:checked={portInternal}
										/>{m.stk2_internal_only()}
									</label>
									<button type="submit" class="stk2-small">{m.stk2_add()}</button>
									<button
										type="button"
										class="text-xs text-ink-muted"
										onclick={() => (addingPort = false)}
									>
										{m.common_cancel()}
									</button>
								</form>
							{/if}
						</div>

						<div class="flex flex-col gap-1.5">
							<span class="stk2-label">{m.stk2_environment()}</span>
							{#if s.env.length}
								<div class="overflow-hidden rounded-lg border border-line font-mono text-[11.5px]">
									{#each s.env as v (v.name)}
										{@const ch = changeOf(s.name, 'environment', v.name)}
										<div
											class="group relative grid grid-cols-[130px_minmax(0,1fr)] items-center gap-1 border-b border-line-soft px-2.5 py-1.5 last:border-b-0
												{ch ? 'bg-chip-ok text-success-ink' : ''}"
										>
											<span class="truncate" title={v.name}>{v.name}</span>
											{#if v.secret}
												<span class="font-sans text-ink-muted">{m.stk2_secret()}</span>
											{:else}
												<input
													class="min-w-0 truncate bg-transparent outline-none focus:bg-card {ch
														? 'text-success-ink'
														: 'text-ink-muted'}"
													value={v.value}
													disabled={!canWrite}
													aria-label={m.stk2_env_value({ name: v.name })}
													onchange={(e) => {
														const val = e.currentTarget.value;
														edit((src) => setEnv(src, s.name, v.name, val));
													}}
												/>
											{/if}
											{@render remove(
												v.name,
												() => edit((src) => removeEnv(src, s.name, v.name)),
												'absolute top-1/2 right-1.5 -translate-y-1/2 rounded bg-card p-0.5 text-ink-faint opacity-0 group-hover:opacity-100 hover:text-danger-ink focus:opacity-100'
											)}
										</div>
									{/each}
								</div>
							{/if}
							{#if addingEnv}
								<form class="flex items-center gap-2" onsubmit={submitEnv}>
									<input
										class="input h-8 w-32 font-mono text-xs"
										placeholder="NAME"
										aria-label={m.stk2_env_name()}
										bind:value={envName}
									/>
									<input
										class="input h-8 min-w-0 flex-1 font-mono text-xs"
										placeholder={m.stk2_value()}
										aria-label={m.stk2_value()}
										bind:value={envValue}
									/>
									<button type="submit" class="stk2-small">{m.stk2_add()}</button>
								</form>
							{:else if canWrite}
								<button
									type="button"
									class="stk2-small self-start"
									onclick={() => (addingEnv = true)}
								>
									{m.stk2_add_variable()}
								</button>
							{:else if !s.env.length}
								<span class="text-xs text-ink-muted">{m.stk2_none()}</span>
							{/if}
						</div>

						<div class="flex flex-col gap-1.5">
							<span class="stk2-label">{m.stk2_volumes()}</span>
							{#each s.mounts as mt (mt.index)}
								<div
									class="flex items-center justify-between gap-2 rounded-md px-2 py-1.5 text-xs
										{mt.kind === 'bind' ? 'bg-chip-info text-[#075985]' : 'bg-[#f1f3f7]'}"
								>
									<span class="min-w-0 truncate font-mono" title="{mt.source} → {mt.target}">
										{mt.source ? `${mt.source} → ${mt.target}` : mt.target}
									</span>
									<span class="flex shrink-0 items-center gap-1.5">
										{mt.kind === 'bind'
											? m.stk2_bind_mount()
											: mt.kind === 'tmpfs'
												? 'tmpfs'
												: m.stk2_legend_volume()}
										{@render remove(mt.target, () =>
											edit((src) => removeMount(src, s.name, mt.index))
										)}
									</span>
								</div>
							{:else}
								<span class="text-xs text-ink-muted">{m.stk2_none()}</span>
							{/each}
						</div>

						<div class="grid grid-cols-2 gap-2.5">
							<div class="flex min-w-0 flex-col gap-1.5">
								<span class="stk2-label">{m.stk2_networks()}</span>
								<div class="flex flex-wrap items-center gap-1">
									{#each s.networks as n (n)}
										<span
											class="inline-flex items-center gap-1 rounded px-1.5 py-[3px] text-[11px] {netClass(
												n
											)}"
										>
											{n}
											{@render remove(n, () => edit((src) => detachNetwork(src, s.name, n)), '')}
										</span>
									{:else}
										<span class="text-xs text-ink-muted">default</span>
									{/each}
								</div>
								{#if canWrite && otherNetworks.length}
									<select
										class="input h-7 px-1.5 text-xs"
										aria-label={m.stk2_attach_network()}
										onchange={(e) => {
											const v = e.currentTarget.value;
											e.currentTarget.value = '';
											if (v) edit((src) => attachNetwork(src, s.name, v));
										}}
									>
										<option value="">{m.stk2_attach_network()}</option>
										{#each otherNetworks as n (n)}<option value={n}>{n}</option>{/each}
									</select>
								{/if}
							</div>
							<div class="flex min-w-0 flex-col gap-1.5">
								<span class="stk2-label">{m.stk2_depends_on()}</span>
								<div class="flex flex-wrap items-center gap-1">
									{#each s.dependsOn as d (d)}
										<span
											class="inline-flex items-center gap-1 rounded bg-[#f1f3f7] px-1.5 py-[3px] text-[11px]"
										>
											{d}
											{@render remove(d, () => edit((src) => removeDependency(src, s.name, d)), '')}
										</span>
									{:else}
										<span class="text-xs text-ink-muted">{m.stk2_none()}</span>
									{/each}
								</div>
								{#if canWrite && otherServices.length}
									<select
										class="input h-7 px-1.5 text-xs"
										aria-label={m.stk2_add_dependency()}
										onchange={(e) => {
											const v = e.currentTarget.value;
											e.currentTarget.value = '';
											if (v) edit((src) => addDependency(src, s.name, v));
										}}
									>
										<option value="">{m.stk2_add_dependency()}</option>
										{#each otherServices as n (n)}<option value={n}>{n}</option>{/each}
									</select>
								{/if}
							</div>
						</div>

						<label class="flex flex-col gap-1.5">
							<span class="stk2-label">{m.stk2_restart()}</span>
							<select
								class="input h-9 font-mono text-[13px]"
								value={s.restart ?? ''}
								disabled={!canWrite}
								onchange={(e) => {
									const v = e.currentTarget.value;
									edit((src) => setRestart(src, s.name, v));
								}}
							>
								<option value="">{m.stk2_restart_unset()}</option>
								{#each RESTARTS as r (r)}<option value={r}>{r}</option>{/each}
								{#if s.restart && !RESTARTS.includes(s.restart)}
									<option value={s.restart}>{s.restart}</option>
								{/if}
							</select>
						</label>

						<p class="rounded-lg bg-page p-2.5 text-xs leading-normal text-ink-muted">
							{m.stk2_note_before()}<b class="text-ink">compose.yaml</b>{m.stk2_note_after()}
						</p>
					</div>
				{:else if selVolume}
					{@const v = selVolume}
					<div class="flex items-center justify-between gap-2 border-b border-line px-4 py-3.5">
						<span class="flex min-w-0 flex-col gap-0.5">
							<span class="label-caps">{m.stk2_legend_volume()}</span>
							<b class="truncate font-display text-base">{v}</b>
						</span>
						{#if canWrite}
							<button
								type="button"
								class="h-[30px] rounded-md border border-[#f5b5b5] bg-card px-2.5 text-xs font-semibold text-danger-ink hover:bg-chip-error"
								onclick={() => edit((src) => removeVolume(src, v))}
							>
								{m.stk2_remove()}
							</button>
						{/if}
					</div>
					<div class="flex flex-col gap-2 px-4 py-3.5 text-[13px]">
						<span class="stk2-label">{m.stk2_mounted_in()}</span>
						{#each volumeUsers(v) as u (u.s + u.t)}
							<span><b>{u.s}</b> <span class="font-mono text-ink-muted">{u.t}</span></span>
						{:else}
							<span class="text-ink-muted">{m.stk2_not_mounted()}</span>
						{/each}
					</div>
				{:else}
					<div class="flex flex-col gap-2 p-4 text-[13px] text-ink-muted">
						<span class="label-caps">{m.stk2_service()}</span>
						<p>{model.services.length ? m.stk2_select_hint() : m.stk_plan_no_services()}</p>
					</div>
				{/if}
			</aside>
		</div>
	{/if}

	<section class="flex flex-col gap-3" aria-labelledby="stk-graph-containers">
		<h2 id="stk-graph-containers" class="font-display text-base font-bold">
			{m.stk_graph_containers()}
		</h2>
		<StackServicesPanel {stack} {canDeploy} {busy} {onstarted} />
	</section>
</div>

<Modal
	bind:open={dlgOpen}
	size="sm"
	title={dialog === 'service'
		? m.stk2_dlg_service()
		: dialog === 'volume'
			? m.stk2_dlg_volume()
			: m.stk2_dlg_network()}
>
	<form id="stk2-dlg" class="flex flex-col gap-3" onsubmit={submitDialog}>
		<label class="flex flex-col gap-1.5">
			<span class="stk2-label">{m.stk2_name()}</span>
			<input class="input font-mono text-sm" bind:value={dlgName} />
		</label>
		{#if dialog === 'service'}
			<label class="flex flex-col gap-1.5">
				<span class="stk2-label">Image</span>
				<input
					class="input font-mono text-sm"
					placeholder="nginx:1.27-alpine"
					bind:value={dlgImage}
				/>
			</label>
		{:else if selService}
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="accent-brand-blue" bind:checked={dlgAttach} />
				{dialog === 'volume'
					? m.stk2_mount_into({ name: selService.name })
					: m.stk2_attach_to({ name: selService.name })}
			</label>
			{#if dialog === 'volume' && dlgAttach}
				<label class="flex flex-col gap-1.5">
					<span class="stk2-label">{m.stk2_target_path()}</span>
					<input
						class="input font-mono text-sm"
						placeholder="/var/lib/data"
						bind:value={dlgTarget}
					/>
				</label>
			{/if}
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (dlgOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="stk2-dlg" class="btn btn-primary">{m.stk2_add()}</button>
	{/snippet}
</Modal>

<style>
	.stk2-canvas {
		background-color: #fbfcfe;
		background-image: radial-gradient(#d5dbe6 1px, transparent 1px);
		background-size: 16px 16px;
	}
	.stk2-tool {
		height: 30px;
		padding: 0 10px;
		border-radius: 6px;
		border: 1px solid var(--color-line);
		background: var(--color-card);
		font-size: 12px;
		font-weight: 500;
		color: var(--color-ink);
	}
	.stk2-tool:hover {
		background: var(--color-line-soft);
	}
	.stk2-tool-strong {
		border-color: var(--color-line-strong);
		font-weight: 600;
		color: var(--color-brand-blue);
	}
	.stk2-small {
		height: 28px;
		padding: 0 8px;
		border-radius: 6px;
		border: 1px solid var(--color-line);
		background: var(--color-card);
		font-size: 12px;
		font-weight: 500;
		color: var(--color-brand-blue);
	}
	.stk2-small:hover {
		background: var(--color-select);
	}
	.stk2-label {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
	}
</style>
