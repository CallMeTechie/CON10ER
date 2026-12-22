<script lang="ts">
	import { goto } from '$app/navigation';
	import {
		ArrowLeft,
		Archive,
		Bell,
		Check,
		CircleAlert,
		Clock,
		Database,
		Download,
		Eye,
		EyeOff,
		FileText,
		Globe,
		KeyRound,
		Layers,
		Lock,
		Network,
		Package,
		Play,
		Settings,
		ShieldCheck,
		TriangleAlert,
		Undo2,
		User,
		Users,
		X
	} from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		MAX_UPLOAD,
		actionChip,
		bytes,
		categoryCounts,
		categoryLabel,
		chipClass,
		clock,
		fileWhen,
		itemDetail,
		shortSum,
		uploadFile,
		type FullBackupFile,
		type FullBackupImport,
		type FullBackupPlanItem,
		type FullBackupPlanSettings,
		type FullBackupPlanVolume,
		type Resolution,
		type Scope
	} from '#lib/fullbackup.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let {
		importId,
		scope = 'tenant',
		fileId
	}: { importId?: string; scope?: Scope; fileId?: string } = $props();

	const back = $derived(scope === 'server' ? '/settings/server/backup' : '/backups?tab=complete');
	const q = $derived(scope === 'server' ? '?scope=server' : '');

	let imp = $state<FullBackupImport | undefined>();
	let failure = $state('');
	let targetName = $state('');
	let files = $state<FullBackupFile[]>([]);

	async function load(id: string) {
		try {
			imp = await call(
				api.GET('/full-backups/imports/{importId}', {
					params: { path: { importId: id }, query: { scope } }
				})
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void call(api.GET('/full-backups', { params: { query: { scope } } }))
			.then((o) => {
				targetName = scope === 'server' ? m.fb_the_server_cap() : (o.tenant?.name ?? '');
				files = o.files.filter((f) => f.status === 'ok' && (f.onTarget || f.downloadable));
			})
			.catch(() => undefined);
	});

	$effect(() => {
		if (!importId) {
			imp = undefined;
			if (fileId) void openStored(fileId);
			return;
		}
		void load(importId);
		const t = setInterval(() => {
			if (imp?.status === 'running') void load(importId);
		}, 1000);
		return () => clearInterval(t);
	});

	// ----- Step 1: the file -----
	let source = $state<'upload' | 'target'>('upload');
	let progress = $state(0);
	let uploading = $state(false);
	let picked = $state<File | undefined>();
	let abortUpload: (() => void) | undefined;

	async function upload(f: File) {
		picked = f;
		if (f.size > MAX_UPLOAD) {
			failure = m.fb_too_large();
			return;
		}
		failure = '';
		uploading = true;
		progress = 0;
		const up = uploadFile(`/api/v1/full-backups/uploads${q}`, f, {}, (p) => (progress = p));
		abortUpload = up.abort;
		try {
			const res = await up.promise;
			const r = await call(
				api.POST('/full-backups/imports', {
					params: { query: { scope } },
					body: { uploadId: res.uploadId }
				})
			);
			await goto(`/backups/import/${r.id}${q}`, { replaceState: true });
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			uploading = false;
		}
	}

	async function openStored(id: string) {
		failure = '';
		uploading = true;
		try {
			const r = await call(
				api.POST('/full-backups/imports', { params: { query: { scope } }, body: { fileId: id } })
			);
			await goto(`/backups/import/${r.id}${q}`, { replaceState: true });
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			uploading = false;
		}
	}

	function onDrop(e: DragEvent) {
		e.preventDefault();
		const f = e.dataTransfer?.files?.[0];
		if (f) void upload(f);
	}

	async function otherFile() {
		if (imp) {
			await call(
				api.DELETE('/full-backups/imports/{importId}', {
					params: { path: { importId: imp.id }, query: { scope } }
				})
			).catch(() => undefined);
		}
		picked = undefined;
		await goto(`/backups/import${q}`);
	}

	// ----- Step 2: unlock -----
	let unlockWith = $state<'passphrase' | 'code'>('passphrase');
	let secret = $state('');
	let showSecret = $state(false);
	let unlocking = $state(false);
	let previewMs = $state(0);
	let previewAt = $state('');

	async function unlock(e: SubmitEvent) {
		e.preventDefault();
		if (!imp) return;
		unlocking = true;
		failure = '';
		const t0 = performance.now();
		try {
			imp = await call(
				api.POST('/full-backups/imports/{importId}/unlock', {
					params: { path: { importId: imp.id }, query: { scope } },
					body: { secret }
				})
			);
			secret = '';
			previewMs = performance.now() - t0;
			previewAt = new Date().toISOString();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			unlocking = false;
		}
	}

	// ----- Step 3: preview -----
	const plan = $derived(imp?.plan);
	const settings = $derived(imp?.settings);
	let planBusy = $state(false);

	async function replan(patch: Partial<FullBackupPlanSettings>) {
		if (!imp || !settings) return;
		planBusy = true;
		const t0 = performance.now();
		try {
			imp = await call(
				api.PUT('/full-backups/imports/{importId}/plan', {
					params: { path: { importId: imp.id }, query: { scope } },
					body: { ...settings, ...patch }
				})
			);
			previewMs = performance.now() - t0;
			previewAt = new Date().toISOString();
		} catch (err) {
			toasts.error(m.fb_plan_failed(), errorMessage(err));
		} finally {
			planBusy = false;
		}
	}

	function resolve(id: string, r: Resolution | undefined) {
		const res = { ...(settings?.resolutions ?? {}) } as Record<string, Resolution>;
		if (r) res[id] = r;
		else delete res[id];
		void replan({ resolutions: res });
	}

	let renameValue = $state<Record<string, string>>({});
	let renameTimer: ReturnType<typeof setTimeout> | undefined;
	function rename(id: string, v: string) {
		renameValue = { ...renameValue, [id]: v };
		clearTimeout(renameTimer);
		renameTimer = setTimeout(() => {
			if (v.trim()) resolve(id, { choice: 'rename', value: v.trim() });
		}, 600);
	}

	type Filter = 'all' | 'new' | 'replace' | 'conflict' | 'same';
	let filter = $state<Filter>('all');
	let collapsed = $state<Record<string, boolean>>({});
	const visible = (it: { action: string; conflict?: unknown }) =>
		filter === 'all' ||
		(filter === 'conflict'
			? !!it.conflict
			: filter === 'same'
				? it.action === 'same'
				: it.action === filter);

	const groups = $derived.by(() => {
		if (!plan) return [];
		const order = [
			'stacks',
			'domains',
			'vault',
			'users',
			'notifications',
			'schedules',
			'backup',
			'settings',
			'monitoring'
		];
		return order
			.map((cat) => ({
				cat,
				items: plan.items.filter((i) => i.category === cat && i.action !== 'delete')
			}))
			.filter((g) => g.items.length || (g.cat === 'stacks' && plan.volumes.length));
	});
	const deletions = $derived(plan?.items.filter((i) => i.action === 'delete') ?? []);
	const openConflict = $derived(
		plan?.items.find((i) => i.action === 'conflict') ??
			(plan?.volumes.find((v) => v.action === 'conflict') as FullBackupPlanVolume | undefined)
	);
	const summary = $derived(plan?.summary);
	const decided = $derived((summary?.conflicts ?? 0) - (summary?.open ?? 0));
	const onlyHereText = $derived.by(() => {
		const list = plan?.onlyHere ?? [];
		const by: Record<string, string[]> = {};
		for (const it of list) (by[it.kind] ??= []).push(it.label);
		return Object.entries(by)
			.map(([k, l]) =>
				l.length === 1 ? `${kindLabelOf(k)} ${l[0]}` : `${l.length} ${kindLabelOf(k)}`
			)
			.join(', ');
	});
	function kindLabelOf(k: string) {
		return k === 'stack'
			? m.fb_kind_stack()
			: k === 'vault'
				? m.fb_kind_vault()
				: k === 'schedule'
					? m.fb_kind_schedule()
					: k;
	}

	const icons: Record<string, typeof Layers> = {
		stacks: Layers,
		domains: Globe,
		vault: Lock,
		users: Users,
		notifications: Bell,
		schedules: Clock,
		backup: Archive,
		settings: Package,
		monitoring: Network
	};
	const itemIcons: Record<string, typeof Layers> = {
		stack: Layers,
		route: Globe,
		vault: KeyRound,
		user: User,
		role: ShieldCheck,
		group: Users,
		binding: ShieldCheck,
		channel: Bell,
		schedule: Clock,
		policy: Archive,
		target: Archive,
		setting: Settings
	};

	function conflictOptions(it: {
		conflict?: { type: string; owner?: string; options: string[] } | undefined;
		label: string;
	}) {
		const c = it.conflict;
		if (!c) return [];
		return c.options.map((o) => ({
			id: o,
			title:
				o === 'file'
					? m.fb_c_file_title({
							stack: (it as FullBackupPlanItem).detail?.target
								? String((it as FullBackupPlanItem).detail.target).split('/')[0]
								: ''
						})
					: o === 'keep'
						? m.fb_c_keep_title({ owner: c.owner ?? '' })
						: o === 'rename'
							? c.type === 'route_owner'
								? m.fb_c_rename_domain_title()
								: m.fb_c_rename_title()
							: o === 'skip'
								? m.fb_c_skip_title()
								: m.fb_c_overwrite_title(),
			hint:
				o === 'file'
					? m.fb_c_file_hint({ owner: c.owner ?? '', label: it.label })
					: o === 'keep'
						? m.fb_c_keep_hint()
						: o === 'rename'
							? m.fb_c_rename_hint()
							: o === 'skip'
								? m.fb_c_skip_hint()
								: m.fb_c_overwrite_hint()
		}));
	}

	function conflictResult(c: { label: string; choice?: string }) {
		const f: Record<string, (a: { label: string }) => string> = {
			file: m.fb_rc_file,
			keep: m.fb_rc_keep,
			rename: m.fb_rc_rename,
			skip: m.fb_rc_skip,
			overwrite: m.fb_rc_overwrite
		};
		return (f[c.choice ?? ''] ?? ((a: { label: string }) => a.label))({ label: c.label });
	}

	function conflictText(it: {
		conflict?: { type: string; owner?: string } | undefined;
		label: string;
	}) {
		const c = it.conflict;
		if (!c) return '';
		if (c.type === 'route_owner') return m.fb_c_route({ owner: c.owner ?? '' });
		if (c.type === 'volume_exists') return m.fb_c_volume();
		return c.owner === 'other_tenant' || !c.owner
			? meCloud()
				? m.cloud_fb_taken_other()
				: m.fb_c_taken_other()
			: m.fb_c_taken({ owner: c.owner });
	}

	// ----- Step 4: apply -----
	let applying = $state(false);
	async function apply() {
		if (!imp) return;
		applying = true;
		try {
			imp = await call(
				api.POST('/full-backups/imports/{importId}/apply', {
					params: { path: { importId: imp.id }, query: { scope } }
				})
			);
		} catch (err) {
			toasts.error(m.fb_apply_failed(), errorMessage(err));
		} finally {
			applying = false;
		}
	}

	let undoOpen = $state(false);
	async function undo() {
		if (!imp) return;
		try {
			const r = await call(
				api.POST('/full-backups/imports/{importId}/undo', {
					params: { path: { importId: imp.id }, query: { scope } }
				})
			);
			await goto(`/backups/import/${r.id}${q}`);
		} catch (err) {
			toasts.error(m.fb_undo_failed(), errorMessage(err));
		}
	}

	// ----- Report -----
	type Report = {
		result?: {
			created?: Record<string, string[]>;
			replaced?: Record<string, string[]>;
			deleted?: Record<string, string[]>;
			audit?: number;
		};
		summary?: { same?: number; conflicts?: number };
		conflicts?: {
			category: string;
			label: string;
			choice?: string;
			value?: string;
			type?: string;
		}[];
		notes?: { level: string; code: string; args?: Record<string, unknown> }[];
		notified?: { kind: string; name: string; where: string; what: string }[];
		dns?: { domain: string; addresses: string[]; expected: string[]; ok: boolean }[];
		hosts?: { envId: string; name: string; command?: string }[];
	};
	const report = $derived((imp?.report ?? {}) as Report);
	const created = $derived(Object.values(report.result?.created ?? {}).flat());
	const replaced = $derived(Object.values(report.result?.replaced ?? {}).flat());
	const notes = $derived(report.notes ?? []);
	const warnings = $derived(notes.filter((n) => n.level === 'warn').length);

	const step = $derived(
		!imp
			? 0
			: imp.status === 'file' || imp.status === 'canceled'
				? 1
				: imp.status === 'preview'
					? 2
					: imp.status === 'running'
						? 3
						: 4
	);
	const stepLabels = [
		m.fb_w_file(),
		m.fb_w_unlock(),
		m.fb_w_preview(),
		m.fb_w_apply(),
		m.fb_w_report()
	];

	function stepTitle(key: string) {
		const t: Record<string, () => string> = {
			checkpoint: m.fb_s_checkpoint,
			server: m.fb_s_server,
			vault: m.fb_s_vault,
			users: m.fb_s_users,
			data: m.fb_s_data,
			stacks: m.fb_s_stacks,
			domains: m.fb_s_domains,
			other: m.fb_s_other,
			check: m.fb_s_check
		};
		return t[key]?.() ?? key;
	}

	function stepDetail(st: { key: string; detail?: Record<string, unknown> }): string {
		const d = st.detail ?? {};
		const n = (k: string) => (typeof d[k] === 'number' ? (d[k] as number) : 0);
		const labels = (k: string) => ((d[k] as string[] | undefined) ?? []).join(', ');
		if (d.error) return String(d.error);
		switch (st.key) {
			case 'checkpoint':
				return d.name ? m.fb_sd_checkpoint({ name: String(d.name), size: bytes(n('size')) }) : '';
			case 'server':
				return m.fb_sd_server({
					tenants: n('tenants'),
					hosts: n('hosts'),
					settings: n('settings')
				});
			case 'vault':
			case 'users':
				return (
					[
						n('created')
							? m.fb_sd_created({ n: n('created'), names: labels('createdLabels') })
							: '',
						n('replaced')
							? m.fb_sd_replaced({ n: n('replaced'), names: labels('replacedLabels') })
							: ''
					]
						.filter(Boolean)
						.join(' · ') || m.fb_sd_nothing()
				);
			case 'data':
				return m.fb_sd_data({ n: n('volumes'), size: bytes(n('bytes')) });
			case 'stacks': {
				const started = (d.started as string[] | undefined) ?? [];
				const failed = (d.failed as string[] | undefined) ?? [];
				return [
					started.length ? m.fb_sd_started({ names: started.join(', ') }) : '',
					failed.length ? m.fb_sd_failed({ names: failed.join(', ') }) : '',
					!started.length && !failed.length ? m.fb_sd_no_start() : ''
				]
					.filter(Boolean)
					.join(' · ');
			}
			case 'domains':
				return n('dnsPending')
					? meCloud()
						? m.cloud_fb_sd_dns_pending({ n: n('dnsPending') })
						: m.fb_sd_dns_pending({ n: n('dnsPending') })
					: m.fb_sd_domains({
							n: ((d.created as string[]) ?? []).length + ((d.replaced as string[]) ?? []).length
						});
			case 'other': {
				const parts: string[] = [];
				for (const [cat, v] of Object.entries(d)) {
					const c = v as { created?: number; replaced?: number };
					if (c.created || c.replaced)
						parts.push(`${categoryLabel(cat)}: +${c.created ?? 0} ~${c.replaced ?? 0}`);
				}
				return parts.join(' · ') || m.fb_sd_nothing();
			}
			case 'check':
				return m.fb_sd_check({ running: n('running'), total: n('total') });
		}
		return '';
	}

	function noteText(n: { code: string; args?: Record<string, unknown> }): string {
		const a = n.args ?? {};
		const s = (k: string) => String(a[k] ?? '');
		switch (n.code) {
			case 'dns_mismatch':
				return m.fb_n_dns({
					domain: s('domain'),
					now: ((a.addresses as string[]) ?? []).join(', ') || '–',
					expected: ((a.expected as string[]) ?? []).join(', ') || '–'
				});
			case 'stack_lost_domain':
				return m.fb_n_lost_domain({ stack: s('stack'), domain: s('domain') });
			case 'stack_failed':
				return m.fb_n_stack_failed({ stack: s('stack') });
			case 'data_failed':
				return m.fb_n_data_failed({ error: s('error') });
			case 'delete_refused':
				return m.fb_n_delete_refused({ label: s('label') });
			case 'import_refused':
				return m.fb_n_refused({ label: s('label'), reason: s('reason') });
			case 'import_draft_only':
				return m.fb_n_draft_only({ stack: s('stack') });
			case 'new_ip':
				return m.fb_n_new_ip({ old: s('old'), new: s('new'), n: s('domains') });
			case 'certificates_reissued':
				return meCloud()
					? m.cloud_fb_n_certs({ n: s('domains') })
					: m.fb_n_certs({ n: s('domains') });
			case 'license_reactivate':
				return m.fb_n_license();
			case 'agents_rejoin':
				return m.fb_n_agents({ n: s('hosts') });
			case 'server_settings_skipped':
				return m.fb_n_server_skipped();
			case 'server_bindings':
				return m.fb_n_server_bindings({ error: s('error') });
		}
		return n.code;
	}

	const statusChip = $derived.by(() => {
		if (!imp) return { label: '', tone: 'neutral' as const };
		switch (imp.status) {
			case 'running':
				return { label: m.fb_st_running(), tone: 'info' as const };
			case 'failed':
				return { label: m.fb_st_failed(), tone: 'error' as const };
			case 'undone':
				return { label: m.fb_st_undone(), tone: 'neutral' as const };
			case 'done':
				return warnings
					? { label: m.fb_st_done_notes({ n: warnings }), tone: 'warn' as const }
					: { label: m.fb_st_done(), tone: 'ok' as const };
		}
		return { label: '', tone: 'neutral' as const };
	});
</script>

<svelte:head><title>{m.fb_import_title()} · CON10ER</title></svelte:head>

<div class="flex min-w-0 flex-col gap-5 print:gap-3">
	<a
		href={back}
		class="inline-flex items-center gap-1.5 text-sm font-semibold text-brand-blue hover:underline print:hidden"
	>
		<ArrowLeft class="size-4" aria-hidden="true" />{scope === 'server'
			? m.fb_back_server()
			: m.fb_back()}
	</a>

	<div class="flex flex-wrap items-end justify-between gap-4">
		<div class="min-w-0">
			<div class="mb-2 flex flex-wrap items-center gap-2">
				<span
					class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-semibold {scope ===
					'server'
						? 'border-lv-server-line bg-lv-server-bg text-lv-server'
						: 'border-lv-tenant-line bg-lv-tenant-bg text-lv-tenant'}"
				>
					{step >= 3
						? scope === 'server'
							? m.fb_srv_chip()
							: m.fb_tenant_chip({ name: targetName })
						: m.fb_target_chip({ name: targetName })}
				</span>
				{#if step >= 3 && statusChip.label}
					<span
						class="rounded-full px-2 py-0.5 text-[11px] font-bold tracking-wide uppercase {chipClass[
							statusChip.tone
						]}"
					>
						{statusChip.label}
					</span>
				{/if}
			</div>
			<h1 class="font-display text-[28px] leading-tight font-bold">
				{step === 4
					? imp?.status === 'failed'
						? m.fb_import_failed_title()
						: imp?.kind === 'undo'
							? m.fb_undo_done_title()
							: m.fb_import_done_title()
					: step === 3
						? m.fb_import_running_title()
						: m.fb_import_title()}
			</h1>
			<p class="mt-1.5 text-sm text-ink-muted">
				{#if step >= 3 && imp}
					{imp.fileName} · {m.fb_mode_named({
						mode:
							imp.mode === 'missing'
								? m.fb_mode_missing()
								: imp.mode === 'copy'
									? m.fb_mode_copy()
									: m.fb_mode_replace()
					})} · {imp.createdBy} · {formatDateTime(imp.createdAt)}
				{:else if step === 2 && imp}
					{m.fb_preview_sub({ file: imp.fileName, n: summary?.total ?? 0 })}
				{:else}
					{m.fb_import_sub()}
				{/if}
			</p>
		</div>
		{#if step === 4 && imp}
			<div class="flex flex-wrap gap-2 print:hidden">
				<button type="button" class="btn btn-neutral h-10" onclick={() => window.print()}>
					<Download class="size-4" aria-hidden="true" />{m.fb_report_pdf()}
				</button>
				{#if imp.undoable}
					<button type="button" class="btn btn-neutral h-10" onclick={() => (undoOpen = true)}>
						<Undo2 class="size-4" aria-hidden="true" />{m.fb_undo()}
					</button>
				{/if}
				<a href={back} class="btn btn-primary h-10">{m.fb_to_overview()}</a>
			</div>
		{/if}
	</div>

	<ol
		class="card flex flex-wrap items-center gap-3 px-5 py-4 text-sm print:hidden"
		aria-label={m.fb_steps()}
	>
		{#each stepLabels as s, i (i)}
			{@const done = i < step || (step === 4 && imp?.status !== 'failed')}
			<li
				class="flex items-center gap-2 {i === step && !done
					? 'font-semibold text-brand-blue'
					: done
						? 'font-semibold text-success-ink'
						: 'text-ink-muted'}"
				aria-current={i === step ? 'step' : undefined}
			>
				<span
					class="grid size-6 place-items-center rounded-full text-xs {done
						? 'bg-dot-ok text-white'
						: i === step
							? 'bg-brand-blue text-white'
							: 'border border-line-strong'}"
				>
					{#if done}<Check class="size-3.5" aria-hidden="true" />{:else}{i + 1}{/if}
				</span>{s}
			</li>
			{#if i < 4}<li aria-hidden="true" class="h-px w-6 bg-line-strong"></li>{/if}
		{/each}
		<li class="ml-auto text-xs text-ink-muted">
			{step === 4 && imp?.undoable && imp.undoUntil
				? m.fb_undo_until({ date: formatDateTime(imp.undoUntil).split(',')[0] ?? '' })
				: m.fb_nothing_changes()}
		</li>
	</ol>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if step <= 1}
		<div class="grid gap-4 @main-xl:grid-cols-[minmax(0,1.62fr)_minmax(0,1fr)]">
			<div class="flex min-w-0 flex-col gap-4">
				<section class="card flex flex-col gap-4 p-5" aria-labelledby="fb-src-title">
					<div class="flex flex-wrap items-center justify-between gap-3">
						<h2 id="fb-src-title" class="font-display text-lg font-bold">{m.fb_where_from()}</h2>
						{#if !imp}
							<div
								class="inline-flex rounded-lg border border-line bg-brand-light p-1 text-sm"
								role="group"
							>
								<button
									type="button"
									aria-pressed={source === 'upload'}
									class="rounded-md px-3 py-1.5 {source === 'upload'
										? 'bg-card font-semibold shadow-sm'
										: 'text-ink-muted'}"
									onclick={() => (source = 'upload')}
								>
									{m.fb_src_upload()}
								</button>
								<button
									type="button"
									aria-pressed={source === 'target'}
									class="rounded-md px-3 py-1.5 {source === 'target'
										? 'bg-card font-semibold shadow-sm'
										: 'text-ink-muted'}"
									onclick={() => (source = 'target')}
								>
									{m.fb_src_target()}
								</button>
							</div>
						{/if}
					</div>
					{#if imp?.head}
						<div
							class="flex flex-col gap-3 rounded-xl border-2 border-dashed border-line-strong p-4"
						>
							<div class="flex flex-wrap items-center gap-3">
								<FileText class="size-5 text-brand-blue" aria-hidden="true" />
								<span class="min-w-0 flex-1">
									<b class="block truncate font-mono text-sm">{imp.fileName}</b>
									<span class="text-xs text-ink-muted">
										{bytes(imp.head.size)} · {m.fb_checksum_computed()}
									</span>
								</span>
								<span
									class="rounded-full px-2 py-0.5 text-[11px] font-bold tracking-wide uppercase {imp
										.head.checksumOk && imp.head.complete
										? chipClass.ok
										: chipClass.error}"
								>
									{imp.head.checksumOk && imp.head.complete
										? m.fb_file_intact()
										: m.fb_file_damaged()}
								</span>
								<button type="button" class="btn btn-neutral btn-sm" onclick={otherFile}>
									{m.fb_other_file()}
								</button>
							</div>
							<div class="h-1.5 rounded-full bg-dot-ok"></div>
						</div>
					{:else if source === 'upload'}
						<label
							class="flex cursor-pointer flex-col items-center gap-2 rounded-xl border-2 border-dashed border-line-strong p-8 text-center text-sm hover:bg-brand-light"
							ondragover={(e) => e.preventDefault()}
							ondrop={onDrop}
						>
							<input
								type="file"
								accept=".c10backup"
								class="sr-only"
								disabled={uploading}
								onchange={(e) => {
									const f = (e.currentTarget as HTMLInputElement).files?.[0];
									if (f) void upload(f);
								}}
							/>
							<FileText class="size-6 text-brand-blue" aria-hidden="true" />
							{#if uploading}
								<b>{picked?.name}</b>
								<span class="text-xs text-ink-muted">
									{m.fb_uploading({ p: Math.round(progress * 100) })}
								</span>
								<progress class="h-1.5 w-full max-w-md" max="1" value={progress}></progress>
								<button
									type="button"
									class="btn btn-neutral btn-sm"
									onclick={() => abortUpload?.()}
								>
									{m.common_cancel()}
								</button>
							{:else}
								<b>{m.fb_drop()}</b>
								<span class="text-xs text-ink-muted">
									{meCloud() ? m.cloud_fb_drop_hint() : m.fb_drop_hint()}
								</span>
							{/if}
						</label>
					{:else}
						<ul class="flex flex-col divide-y divide-line-soft rounded-lg border border-line">
							{#each files as f (f.id)}
								<li class="flex items-center gap-3 px-4 py-2.5 text-sm">
									<span class="min-w-0 flex-1">
										<b class="block truncate font-mono text-[13px]">{f.name}</b>
										<span class="text-xs text-ink-muted">
											{fileWhen(f.createdAt)} · {bytes(f.size)} · {f.repositoryName ??
												m.fb_downloaded()}
										</span>
									</span>
									<button
										type="button"
										class="btn btn-neutral btn-sm"
										disabled={uploading}
										onclick={() => openStored(f.id)}
									>
										{m.fb_choose()}
									</button>
								</li>
							{:else}
								<li class="px-4 py-6 text-center text-sm text-ink-muted">
									{m.fb_no_files_on_target()}
								</li>
							{/each}
						</ul>
					{/if}

					{#if imp?.head}
						{@const h = imp.head}
						<div class="flex flex-col gap-2">
							<b class="text-sm">{m.fb_head_title()}</b>
							<dl
								class="grid grid-cols-[150px_minmax(0,1fr)] gap-y-2 rounded-lg border border-line p-4 text-sm"
							>
								<dt class="text-ink-muted">{m.fb_head_format()}</dt>
								<dd>
									<code class="font-mono text-[13px]">c10backup</code> · {m.fb_version_n({
										n: h.format
									})}
								</dd>
								<dt class="text-ink-muted">{m.fb_head_made_with()}</dt>
								<dd class="flex items-center gap-2">
									CON10ER {h.con10er}<span
										class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase {h.compatible
											? chipClass.ok
											: chipClass.error}"
									>
										{h.compatible ? m.fb_fits() : m.fb_too_new()}
									</span>
								</dd>
								<dt class="text-ink-muted">{m.fb_head_created()}</dt>
								<dd>
									{formatDateTime(h.createdAt)} · {h.trigger === 'auto'
										? m.fb_auto()
										: m.fb_manual()}
								</dd>
								<dt class="text-ink-muted">{m.fb_head_kind()}</dt>
								<dd>
									{h.kind === 'server'
										? m.fb_kind_server_file()
										: h.kind === 'partial'
											? m.fb_kind_partial_file()
											: m.fb_kind_tenant_file()}
								</dd>
								<dt class="text-ink-muted">{m.fb_data()}</dt>
								<dd>{h.data ? m.fb_head_data_in() : m.fb_head_data_refs()}</dd>
								<dt class="text-ink-muted">{m.fb_col_size()}</dt>
								<dd>{bytes(h.size)}</dd>
								<dt class="text-ink-muted">{m.fb_head_checksum()}</dt>
								<dd class="flex items-center gap-2">
									<code class="font-mono text-[13px]">{shortSum(h.sha256)}</code><span
										class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase {h.checksumOk
											? chipClass.ok
											: chipClass.error}"
									>
										{h.checksumOk ? m.fb_matches() : m.fb_differs()}
									</span>
								</dd>
								<dt class="text-ink-muted">{m.fb_head_signature()}</dt>
								<dd class="flex items-center gap-2">
									{h.signed
										? h.ownSigner
											? m.fb_sig_ours()
											: m.fb_sig_other()
										: m.fb_sig_none()}{#if h.signed}<span
											class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase {h.signatureOk
												? chipClass.ok
												: chipClass.error}"
										>
											{h.signatureOk ? m.fb_genuine() : m.fb_invalid()}
										</span>{/if}
								</dd>
								<dt class="text-ink-muted">{m.fb_head_for()}</dt>
								<dd class="flex flex-wrap items-center gap-2">
									{#if h.wrapMode === 'key'}{m.fb_key_short()}
										<code class="font-mono text-[13px]">{h.keyId}</code>{#if h.keyIsOurs}<span
												class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase {chipClass.ok}"
											>
												{m.fb_yours()}
											</span>{/if}{:else if h.wrapMode === 'passphrase'}{m.fb_own_passphrase_short()}{:else}{m.fb_local_key()}{/if}
								</dd>
								{#if h.hint}<dt class="text-ink-muted">{m.fb_hint_label()}</dt>
									<dd>{h.hint}</dd>{/if}
							</dl>
							<p class="text-xs text-ink-muted">{m.fb_head_note()}</p>
							{#if (h.problems ?? []).length}<Notice kind="error" title={m.fb_file_damaged_title()}>
									{(h.problems ?? []).join('; ')}
								</Notice>{/if}
							{#if !h.compatible}<Notice kind="error" title={m.fb_update_first()}>
									{meCloud()
										? m.cloud_fb_update_first_text({ file: h.con10er })
										: m.fb_update_first_text({ file: h.con10er })}
								</Notice>{/if}
						</div>
					{/if}
				</section>

				{#if imp?.head && imp.status === 'file'}
					<section
						class="card flex flex-col gap-3 border-2 border-brand-blue p-5"
						aria-labelledby="fb-unlock-title"
					>
						<h2 id="fb-unlock-title" class="font-display text-lg font-bold">{m.fb_w_unlock()}</h2>
						{#if imp.head.wrapMode === 'key'}
							<div
								class="inline-flex self-start rounded-lg border border-line bg-brand-light p-1 text-sm"
								role="group"
							>
								<button
									type="button"
									aria-pressed={unlockWith === 'passphrase'}
									class="rounded-md px-3 py-1.5 {unlockWith === 'passphrase'
										? 'bg-card font-semibold shadow-sm'
										: 'text-ink-muted'}"
									onclick={() => (unlockWith = 'passphrase')}
								>
									{m.fb_with_passphrase()}
								</button>
								<button
									type="button"
									aria-pressed={unlockWith === 'code'}
									class="rounded-md px-3 py-1.5 {unlockWith === 'code'
										? 'bg-card font-semibold shadow-sm'
										: 'text-ink-muted'}"
									onclick={() => (unlockWith = 'code')}
								>
									{m.fb_with_code()}
								</button>
							</div>
						{/if}
						<form class="flex flex-col gap-2" onsubmit={unlock}>
							<label for="fb-secret" class="text-sm font-semibold">
								{unlockWith === 'code'
									? m.fb_recovery_code()
									: imp.head.wrapMode === 'passphrase'
										? m.fb_file_passphrase()
										: m.fb_passphrase_of({ name: targetName })}
							</label>
							<div class="relative">
								<input
									id="fb-secret"
									class="input h-11 pr-10 font-mono"
									type={showSecret ? 'text' : 'password'}
									autocomplete="off"
									placeholder={unlockWith === 'code' ? 'XXXX-XXXX-XXXX-XXXX-XXXX' : ''}
									bind:value={secret}
								/>
								<button
									type="button"
									class="btn-ghost absolute top-1/2 right-2 grid size-7 -translate-y-1/2 place-items-center rounded"
									aria-label={showSecret ? m.fb_hide() : m.fb_show()}
									onclick={() => (showSecret = !showSecret)}
								>
									{#if showSecret}<EyeOff class="size-4" aria-hidden="true" />{:else}<Eye
											class="size-4"
											aria-hidden="true"
										/>{/if}
								</button>
							</div>
							<p class="text-xs text-ink-muted">{m.fb_secret_note()}</p>
							<div class="mt-1 flex gap-2">
								<button
									type="submit"
									class="btn btn-primary"
									disabled={unlocking || !secret || !imp.head.compatible}
								>
									<KeyRound class="size-4" aria-hidden="true" />{unlocking
										? m.fb_unlocking()
										: m.fb_unlock_preview()}
								</button>
								<button type="button" class="btn btn-neutral" onclick={otherFile}>
									{m.common_cancel()}
								</button>
							</div>
						</form>
					</section>
				{/if}
			</div>
			<div class="flex min-w-0 flex-col gap-4">
				<section class="card flex flex-col gap-3 p-5">
					<h2 class="font-display text-base font-bold">{m.fb_what_can()}</h2>
					<ul class="flex flex-col gap-2.5 text-sm">
						{#if scope === 'server'}
							<li class="flex gap-2">
								<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" /><span>
									{m.fb_can_server()}
								</span>
							</li>
							<li class="flex gap-2">
								<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" /><span>
									{m.fb_can_server_running()}
								</span>
							</li>
						{:else}
							<li class="flex gap-2">
								<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" /><span>
									{meCloud()
										? m.cloud_fb_can_own({ name: targetName })
										: m.fb_can_own({ name: targetName })}
								</span>
							</li>
							<li class="flex gap-2">
								<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" /><span>
									{m.fb_can_partial()}
								</span>
							</li>
							<li class="flex gap-2">
								<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" /><span>
									{m.fb_can_versions()}
								</span>
							</li>
							<li class="flex gap-2">
								<X class="mt-0.5 size-4 flex-none text-danger-ink" aria-hidden="true" /><span>
									{meCloud() ? m.cloud_fb_cannot() : m.fb_cannot()}
								</span>
							</li>
						{/if}
					</ul>
				</section>
				<section class="card flex flex-col gap-2 p-5 text-sm">
					<h2 class="font-display text-base font-bold">{m.fb_big_files()}</h2>
					<p class="text-ink-muted">{m.fb_big_files_text()}</p>
				</section>
				<section class="card flex flex-col gap-2 p-5 text-sm">
					<h2 class="font-display text-base font-bold">{m.fb_newer_file()}</h2>
					<p class="text-ink-muted">
						{meCloud() ? m.cloud_fb_newer_file_text() : m.fb_newer_file_text()}
					</p>
				</section>
			</div>
		</div>
	{:else if step === 2 && plan && settings && summary}
		<section class="grid gap-3 sm:grid-cols-3 @main-xl:grid-cols-5" aria-label={m.fb_preview()}>
			<div class="fb-kpi">
				<span class="fb-kpi-label">{m.fb_dry_run()}</span>
				<span class="fb-kpi-value text-xl">
					{planBusy
						? m.fb_computing()
						: m.fb_done_in({ s: Math.max(1, Math.round(previewMs / 1000)) })}
				</span>
				<span class="text-xs text-ink-muted">
					{m.fb_compared_with({ time: previewAt ? fileWhen(previewAt) : '' })}
				</span>
			</div>
			<div class="fb-kpi">
				<span class="fb-kpi-label">{m.fb_k_new()}</span><span class="fb-kpi-value text-success-ink">
					{summary.new + summary.copy}
				</span><span class="text-xs text-ink-muted">
					{summary.dataBytes
						? m.fb_k_new_data({ size: bytes(summary.dataBytes) })
						: m.fb_k_new_hint()}
				</span>
			</div>
			<div class="fb-kpi">
				<span class="fb-kpi-label">{m.fb_k_replace()}</span><span
					class="fb-kpi-value text-brand-blue"
				>
					{summary.replace + summary.delete}
				</span><span class="text-xs text-ink-muted">{m.fb_k_replace_hint()}</span>
			</div>
			<div class="fb-kpi">
				<span class="fb-kpi-label">{m.fb_k_same()}</span><span class="fb-kpi-value">
					{summary.same + summary.keep + summary.skip}
				</span><span class="text-xs text-ink-muted">{m.fb_k_same_hint()}</span>
			</div>
			<div class="fb-kpi {summary.open ? 'fb-kpi-warn' : ''}">
				<span class="fb-kpi-label">{m.fb_k_conflicts()}</span>
				<span class="fb-kpi-value {summary.conflicts ? 'text-warning-ink' : ''}">
					{summary.conflicts}
				</span>
				<span class="text-xs {summary.open ? 'font-semibold text-warning-ink' : 'text-ink-muted'}">
					{m.fb_k_conflicts_hint({ decided, open: summary.open })}
				</span>
			</div>
		</section>

		<section class="card flex flex-col gap-3 p-5" aria-labelledby="fb-mode-title">
			<div class="flex items-center justify-between">
				<h2 id="fb-mode-title" class="font-display text-base font-bold">{m.fb_how_apply()}</h2>
				<span class="text-xs text-ink-muted">{m.fb_mode_note()}</span>
			</div>
			<div class="grid gap-3 md:grid-cols-3">
				{#each [['missing', m.fb_mode_missing(), m.fb_mode_missing_hint()], ['replace', m.fb_mode_replace(), m.fb_mode_replace_hint()], ['copy', m.fb_mode_copy(), m.fb_mode_copy_hint()]] as [id, title, hint] (id)}
					<label class="fb-choice" class:fb-on={settings.mode === id}>
						<input
							type="radio"
							name="fb-mode"
							checked={settings.mode === id}
							disabled={planBusy || scope === 'server'}
							onchange={() => replan({ mode: id as 'missing' | 'replace' | 'copy' })}
						/>
						<span><b>{title}</b><span class="fb-hint">{hint}</span></span>
					</label>
				{/each}
			</div>
		</section>

		<div class="grid gap-4 @main-xl:grid-cols-[minmax(0,1.98fr)_minmax(0,1fr)]">
			<section class="card overflow-hidden" aria-labelledby="fb-what-title">
				<div
					class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-5 py-3.5"
				>
					<h2 id="fb-what-title" class="font-display text-base font-bold">{m.fb_what_happens()}</h2>
					<div class="flex flex-wrap gap-2" role="group" aria-label={m.fb_files_filter()}>
						{#each [['all', m.fb_f_all(), summary.total], ['new', m.fb_k_new(), summary.new + summary.copy], ['replace', m.fb_k_replace(), summary.replace], ['conflict', m.fb_k_conflicts(), summary.conflicts], ['same', m.fb_k_same(), summary.same]] as [id, label, n] (id)}
							<button
								type="button"
								aria-pressed={filter === id}
								class="rounded-full border px-3 py-1.5 text-[13px] {filter === id
									? 'border-select-line bg-select font-semibold text-brand-blue'
									: id === 'conflict' && summary.open
										? 'border-status-warning text-warning-ink'
										: 'border-line hover:bg-line-soft'}"
								onclick={() => (filter = id as Filter)}
							>
								{label}
								{n}
							</button>
						{/each}
					</div>
				</div>
				<ul class="text-[13px]">
					{#each groups as g (g.cat)}
						{@const Icon = icons[g.cat] ?? Layers}
						{@const c = categoryCounts(g.items)}
						{@const shut =
							collapsed[g.cat] ??
							(c.new + c.replace + c.conflict + c.copy === 0 &&
								!(g.cat === 'stacks' && plan.volumes.length))}
						<li class="border-b border-line">
							<button
								type="button"
								class="flex w-full items-center gap-3 bg-brand-light px-4 py-2.5 text-left"
								aria-expanded={!shut}
								onclick={() => (collapsed = { ...collapsed, [g.cat]: !shut })}
							>
								<span aria-hidden="true" class="text-ink-muted">{shut ? '›' : '⌄'}</span>
								<Icon class="size-4 text-ink-muted" aria-hidden="true" />
								<b class="text-sm">{categoryLabel(g.cat)}</b>
								<span class="ml-auto flex flex-wrap gap-1.5">
									{#if c.new + c.copy}<span class="fb-count {chipClass.ok}">
											{m.fb_n_new({ n: c.new + c.copy })}
										</span>{/if}
									{#if c.replace}<span class="fb-count {chipClass.info}">
											{m.fb_n_replace({ n: c.replace })}
										</span>{/if}
									{#if c.same + c.keep + c.skip}<span class="fb-count {chipClass.neutral}">
											{m.fb_n_same({ n: c.same + c.keep + c.skip })}
										</span>{/if}
									{#if c.conflict}<span class="fb-count {chipClass.warn}">
											{m.fb_n_conflict({ n: c.conflict })}
										</span>{/if}
								</span>
							</button>
							{#if !shut}
								<ul>
									{#each g.items.filter(visible) as it (it.id)}
										{@const ItemIcon = itemIcons[it.kind] ?? Layers}
										{@const chip = actionChip(it.action)}
										<li
											class="flex flex-wrap items-center gap-3 border-t border-line-soft px-4 py-2.5 pl-10 {it.action ===
											'conflict'
												? 'fb-conflict-row'
												: ''}"
										>
											<ItemIcon class="size-4 flex-none text-ink-muted" aria-hidden="true" />
											<b class="font-semibold">{it.label}</b>
											<span class="min-w-0 flex-1 text-ink-muted">
												{it.conflict ? conflictText(it) : itemDetail(it)}
											</span>
											{#if it.table === 'users' && it.action === 'new'}
												<label class="flex items-center gap-1.5 text-[13px]">
													<input
														type="checkbox"
														class="size-4"
														checked={it.notify}
														onchange={(e) =>
															replan({
																notifyUsers: {
																	...(settings.notifyUsers ?? {}),
																	[it.id]: (e.currentTarget as HTMLInputElement).checked
																}
															})}
													/>
													{m.fb_mail_to({ name: it.label.split('@')[0] ?? it.label })}
												</label>
											{/if}
											{#if it.conflict}
												<select
													class="input h-8 w-[230px] text-[13px] {it.action === 'conflict'
														? 'border-status-warning'
														: ''}"
													value={it.conflict.choice ?? ''}
													onchange={(e) => {
														const v = (e.currentTarget as HTMLSelectElement).value;
														resolve(
															it.id,
															v
																? { choice: v as Resolution['choice'], value: renameValue[it.id] }
																: undefined
														);
													}}
												>
													<option value="">{m.fb_please_choose()}</option>
													{#each conflictOptions(it) as o (o.id)}<option value={o.id}>
															{o.title}
														</option>{/each}
												</select>
												{#if it.conflict.choice === 'rename'}
													<input
														class="input h-8 w-[200px] text-[13px]"
														placeholder={m.fb_new_name_ph()}
														value={renameValue[it.id] ?? it.conflict.value ?? ''}
														oninput={(e) =>
															rename(it.id, (e.currentTarget as HTMLInputElement).value)}
													/>
												{/if}
											{/if}
											<span
												class="rounded-full px-2 py-0.5 text-[11px] font-bold tracking-wide uppercase {chipClass[
													chip.tone
												]}"
											>
												{chip.label}
											</span>
										</li>
									{/each}
									{#if g.cat === 'stacks'}
										{#each plan.volumes.filter(visible) as v (v.id)}
											{@const chip = actionChip(v.action)}
											<li
												class="flex flex-wrap items-center gap-3 border-t border-line-soft px-4 py-2.5 pl-14 {v.action ===
												'conflict'
													? 'fb-conflict-row'
													: ''}"
											>
												<Database class="size-4 flex-none text-ink-muted" aria-hidden="true" />
												<b class="font-semibold">{m.fb_volume_named({ name: v.name })}</b>
												<span class="min-w-0 flex-1 text-ink-muted">
													{v.exists ? m.fb_vol_exists() : m.fb_vol_missing()} · {v.source === 'file'
														? m.fb_vol_from_file({ size: bytes(v.size) })
														: m.fb_vol_from_snap({
																snap: (v.snapshotId ?? '').slice(0, 8),
																repo: v.repository ?? ''
															})}{v.reason ? ' · ' + m.fb_vol_reason({ r: v.reason }) : ''}
												</span>
												{#if v.conflict}
													<select
														class="input h-8 w-[230px] text-[13px] {v.action === 'conflict'
															? 'border-status-warning'
															: ''}"
														value={v.conflict.choice ?? ''}
														onchange={(e) => {
															const c = (e.currentTarget as HTMLSelectElement).value;
															resolve(v.id, c ? { choice: c as Resolution['choice'] } : undefined);
														}}
													>
														<option value="">{m.fb_please_choose()}</option>
														<option value="overwrite">
															{v.source === 'file'
																? m.fb_c_overwrite_file()
																: m.fb_c_overwrite_snap()}
														</option>
														<option value="keep">{m.fb_c_keep_volume()}</option>
													</select>
												{/if}
												<span
													class="rounded-full px-2 py-0.5 text-[11px] font-bold tracking-wide uppercase {chipClass[
														chip.tone
													]}"
												>
													{chip.label}
												</span>
											</li>
										{/each}
									{/if}
								</ul>
							{/if}
						</li>
					{/each}
					{#if deletions.length}
						<li class="border-b border-line">
							<div class="flex items-center gap-3 bg-chip-error px-4 py-2.5">
								<TriangleAlert class="size-4 text-danger-ink" aria-hidden="true" /><b
									class="text-sm"
								>
									{m.fb_will_remove({ n: deletions.length })}
								</b>
							</div>
							<ul>
								{#each deletions as it (it.id)}
									<li class="flex items-center gap-3 border-t border-line-soft px-4 py-2 pl-10">
										<b class="font-semibold">{it.label}</b><span class="text-ink-muted">
											{categoryLabel(it.category)}
										</span><span
											class="ml-auto rounded-full px-2 py-0.5 text-[11px] font-bold uppercase {chipClass.error}"
										>
											{m.fb_act_delete()}
										</span>
									</li>
								{/each}
							</ul>
						</li>
					{/if}
				</ul>
				{#if settings.mode === 'replace' && (plan.onlyHere.length || settings.deleteMissing)}
					<label class="flex items-start gap-3 bg-brand-light px-5 py-3.5 text-[13px]">
						<input
							type="checkbox"
							class="mt-0.5 size-4"
							checked={settings.deleteMissing}
							onchange={(e) =>
								replan({ deleteMissing: (e.currentTarget as HTMLInputElement).checked })}
						/>
						<span>
							{#if settings.deleteMissing}
								<b>{m.fb_delete_missing_on()}</b>
							{:else}
								<b>{m.fb_only_here()}</b>
								{onlyHereText}
								{m.fb_only_here_stay()} <span class="text-ink-muted">{m.fb_only_here_tick()}</span>
							{/if}
						</span>
					</label>
				{/if}
			</section>

			<div class="flex min-w-0 flex-col gap-4">
				{#if openConflict}
					{@const oc = openConflict}
					<section
						class="card flex flex-col gap-3 border-2 border-status-warning bg-chip-warn/40 p-5"
						aria-labelledby="fb-oc-title"
					>
						<h2 id="fb-oc-title" class="flex items-center gap-2 font-display text-base font-bold">
							<TriangleAlert class="size-4 text-warning-ink" aria-hidden="true" />
							{m.fb_open_conflict({ label: 'label' in oc ? oc.label : oc.name })}
						</h2>
						<p class="text-sm">{'label' in oc ? conflictText(oc) : m.fb_c_volume()}</p>
						{#if 'label' in oc}
							{#each conflictOptions(oc) as o (o.id)}
								<label
									class="flex cursor-pointer gap-3 rounded-lg border border-line bg-card p-3 text-sm hover:border-select-line"
								>
									<input
										type="radio"
										name="fb-oc"
										class="mt-0.5 size-4"
										onchange={() =>
											o.id === 'rename'
												? (renameValue = { ...renameValue, [oc.id]: '' })
												: resolve(oc.id, { choice: o.id as Resolution['choice'] })}
									/>
									<span>
										<b class="block font-semibold">{o.title}</b><span
											class="text-[13px] text-ink-muted"
										>
											{o.hint}
										</span>
										{#if o.id === 'rename' && renameValue[oc.id] !== undefined}
											<input
												class="input mt-2 h-8 text-[13px]"
												placeholder={m.fb_new_name_ph()}
												value={renameValue[oc.id]}
												oninput={(e) => rename(oc.id, (e.currentTarget as HTMLInputElement).value)}
											/>
										{/if}
									</span>
								</label>
							{/each}
						{:else}
							{#each [['overwrite', oc.source === 'file' ? m.fb_c_overwrite_file() : m.fb_c_overwrite_snap(), m.fb_c_overwrite_hint()], ['keep', m.fb_c_keep_volume(), m.fb_c_keep_hint()]] as [id, title, hint] (id)}
								<label
									class="flex cursor-pointer gap-3 rounded-lg border border-line bg-card p-3 text-sm"
								>
									<input
										type="radio"
										name="fb-oc"
										class="mt-0.5 size-4"
										onchange={() => resolve(oc.id, { choice: id as Resolution['choice'] })}
									/>
									<span>
										<b class="block font-semibold">{title}</b><span
											class="text-[13px] text-ink-muted"
										>
											{hint}
										</span>
									</span>
								</label>
							{/each}
						{/if}
					</section>
				{/if}

				<section class="card flex flex-col gap-3 p-5" aria-labelledby="fb-map-title">
					<h2 id="fb-map-title" class="font-display text-base font-bold">{m.fb_mappings()}</h2>
					<div class="flex flex-col gap-1.5 text-sm">
						<b>{m.fb_map_tenant()}</b>
						{#each imp?.content?.sections ?? [] as sec (sec.id)}
							<div class="flex items-center gap-2">
								<code class="w-[40%] truncate font-mono text-xs">{sec.tenantName}</code><span
									class="text-ink-muted"
								>
									→
								</span>
								<span class="input flex h-8 flex-1 items-center text-[13px]">
									{imp?.options?.tenants.find((t) => t.id === settings.tenants?.[sec.id])?.name ??
										m.fb_left_out()}
								</span>
							</div>
						{/each}
					</div>
					{#if (imp?.content?.environments ?? []).length}
						<div class="flex flex-col gap-1.5 text-sm">
							<b>{m.fb_map_hosts()}</b>
							{#each imp?.content?.environments ?? [] as e (e.id)}
								{@const to = settings.environments?.[e.id] ?? ''}
								<div class="flex items-center gap-2">
									<code
										class="w-[40%] truncate font-mono text-xs {to !== e.id
											? 'text-ink-faint line-through'
											: ''}"
									>
										{e.name}
									</code><span class="text-ink-muted">→</span>
									<select
										class="input h-8 flex-1 text-[13px]"
										value={to}
										disabled={scope === 'server' || planBusy}
										onchange={(ev) =>
											replan({
												environments: {
													...(settings.environments ?? {}),
													[e.id]: (ev.currentTarget as HTMLSelectElement).value
												}
											})}
									>
										<option value="">{m.fb_left_out()}</option>
										{#each imp?.options?.environments ?? [] as o (o.id)}<option value={o.id}>
												{o.name}
											</option>{/each}
									</select>
									{#if to !== e.id}<span
											class="rounded-full px-1.5 py-0.5 text-[10px] font-bold uppercase {to
												? chipClass.info
												: chipClass.warn}"
										>
											{to ? m.fb_mapped() : m.fb_missing_here()}
										</span>{/if}
								</div>
							{/each}
						</div>
					{/if}
					{#if Object.keys(settings.dataFrom ?? {}).length}
						<div class="flex flex-col gap-1.5 text-sm">
							<b>{m.fb_data_from()}</b>
							{#each Object.entries(settings.dataFrom ?? {}) as [from, to] (from)}
								<div class="flex items-center gap-2">
									<select
										class="input h-8 flex-1 text-[13px]"
										value={to}
										disabled={planBusy}
										onchange={(ev) =>
											replan({
												dataFrom: {
													...(settings.dataFrom ?? {}),
													[from]: (ev.currentTarget as HTMLSelectElement).value
												}
											})}
									>
										<option value="">{m.fb_left_out()}</option>
										{#each imp?.options?.repositories ?? [] as o (o.id)}<option value={o.id}>
												{o.name}
											</option>{/each}
									</select>
									{#if to}<span
											class="rounded-full px-1.5 py-0.5 text-[10px] font-bold uppercase {chipClass.ok}"
										>
											{m.fb_reachable()}
										</span>{/if}
								</div>
							{/each}
						</div>
					{/if}
					<label class="flex items-center gap-2 text-sm">
						<input
							type="checkbox"
							class="size-4"
							checked={settings.restoreData}
							disabled={planBusy}
							onchange={(e) =>
								replan({ restoreData: (e.currentTarget as HTMLInputElement).checked })}
						/>{m.fb_restore_data()}
					</label>
					<label class="flex items-center gap-2 text-sm">
						<input
							type="checkbox"
							class="size-4"
							checked={settings.startStacks}
							disabled={planBusy}
							onchange={(e) =>
								replan({ startStacks: (e.currentTarget as HTMLInputElement).checked })}
						/>{m.fb_start_stacks()}
					</label>
					<p class="text-xs text-ink-muted">
						{meCloud() ? m.cloud_fb_map_note() : m.fb_map_note()}
					</p>
				</section>

				<section class="card flex flex-col gap-1.5 p-5 text-[13px]">
					<b class="text-sm">{m.fb_secret_stays()}</b>
					<p class="text-ink-muted">{m.fb_secret_stays_text()}</p>
				</section>
			</div>
		</div>

		<div class="card flex flex-wrap items-center gap-4 p-4 print:hidden">
			<Undo2 class="size-5 flex-none text-brand-blue" aria-hidden="true" />
			<p class="min-w-0 flex-1 text-[13px]">
				<b>{m.fb_checkpoint_note_b()}</b>
				{m.fb_checkpoint_note()}
			</p>
			<button type="button" class="btn btn-neutral" onclick={() => window.print()}>
				{m.fb_preview_pdf()}
			</button>
			<button
				type="button"
				class="btn btn-primary"
				disabled={!!summary.open || applying || planBusy}
				onclick={apply}
			>
				<Play class="size-4" aria-hidden="true" />{m.fb_apply()}
			</button>
		</div>
		{#if summary.open}
			<p
				class="-mt-3 flex items-center justify-end gap-1.5 text-[13px] font-semibold text-warning-ink print:hidden"
			>
				<TriangleAlert class="size-4" aria-hidden="true" />{m.fb_decide_first({ n: summary.open })}
			</p>
		{/if}
	{:else if step >= 3 && imp}
		<div class="grid gap-4 @main-xl:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
			<section class="card overflow-hidden" aria-labelledby="fb-steps-title">
				<div class="flex items-center justify-between border-b border-line px-5 py-3.5">
					<h2 id="fb-steps-title" class="font-display text-base font-bold">{m.fb_steps_title()}</h2>
					<span class="text-xs text-ink-muted">
						{m.fb_steps_count({
							done: imp.steps.filter((s) => s.status !== 'pending' && s.status !== 'running')
								.length,
							all: imp.steps.length,
							notes: warnings
						})}
					</span>
				</div>
				<ol>
					{#each imp.steps as st (st.key)}
						<li class="flex gap-3 border-b border-line-soft px-5 py-3 last:border-b-0">
							<span
								class="mt-0.5 grid size-6 flex-none place-items-center rounded-full {st.status ===
								'ok'
									? 'bg-dot-ok text-white'
									: st.status === 'warn'
										? 'bg-status-warning text-white'
										: st.status === 'failed'
											? 'bg-status-danger text-white'
											: st.status === 'running'
												? 'border-2 border-brand-blue'
												: 'border border-line-strong'}"
							>
								{#if st.status === 'ok'}<Check
										class="size-3.5"
										aria-hidden="true"
									/>{:else if st.status === 'warn'}<TriangleAlert
										class="size-3.5"
										aria-hidden="true"
									/>{:else if st.status === 'failed'}<CircleAlert
										class="size-3.5"
										aria-hidden="true"
									/>{:else if st.status === 'running'}<Spinner label="" />{/if}
							</span>
							<span class="min-w-0 flex-1">
								<b class="block text-sm">{stepTitle(st.key)}</b>
								<span class="text-[13px] text-ink-muted">
									{st.status === 'pending'
										? m.fb_waiting()
										: stepDetail({ key: st.key, detail: st.detail ?? undefined })}
								</span>
							</span>
							<span class="font-mono text-xs text-ink-muted tabular-nums">
								{st.status === 'pending' ? '' : clock(st.durationMs)}
							</span>
						</li>
					{/each}
				</ol>
			</section>
			<section class="card flex flex-col gap-3 p-5 print:hidden" aria-labelledby="fb-log-title">
				<div class="flex items-center justify-between">
					<h2 id="fb-log-title" class="font-display text-base font-bold">{m.fb_protocol()}</h2>
					<CopyButton
						text={imp.log}
						label={m.fb_copy()}
						class="inline-flex items-center gap-1.5 text-sm font-semibold whitespace-nowrap text-brand-blue hover:underline"
					/>
				</div>
				<pre
					class="max-h-[420px] overflow-auto rounded-lg bg-term p-4 font-mono text-xs leading-relaxed text-term-ink">{imp.log ||
						'…'}</pre>
				<p class="text-xs text-ink-muted">{m.fb_no_secrets_in_log()}</p>
			</section>
		</div>

		{#if step === 4}
			<section
				class="card flex flex-col gap-4 border-t-[3px] p-5 {imp.status === 'failed'
					? 'border-t-status-danger'
					: 'border-t-dot-ok'}"
				aria-labelledby="fb-rep-title"
			>
				<div class="flex items-center justify-between">
					<h2 id="fb-rep-title" class="font-display text-lg font-bold">{m.fb_report()}</h2>
					<span class="text-xs text-ink-muted">{m.fb_report_also()}</span>
				</div>
				{#if imp.error}<Notice kind="error" title={m.fb_import_failed_title()}>
						{imp.error}
					</Notice>{/if}
				<div class="grid gap-3 sm:grid-cols-2 @main-xl:grid-cols-4">
					<div class="rounded-lg bg-chip-ok p-4">
						<span class="text-xs font-semibold text-success-ink">{m.fb_r_created()}</span><b
							class="block font-display text-2xl text-success-ink"
						>
							{created.length}
						</b><span class="text-[13px] text-ink-muted">
							{created.slice(0, 8).join(', ')}{created.length > 8 ? ' …' : ''}
						</span>
					</div>
					<div class="rounded-lg bg-select p-4">
						<span class="text-xs font-semibold text-brand-blue">{m.fb_r_replaced()}</span><b
							class="block font-display text-2xl text-brand-blue"
						>
							{replaced.length}
						</b><span class="text-[13px] text-ink-muted">
							{replaced.slice(0, 8).join(', ')}{replaced.length > 8 ? ' …' : ''}
						</span>
					</div>
					<div class="rounded-lg bg-chip-neutral p-4">
						<span class="text-xs font-semibold text-ink-muted">{m.fb_k_same()}</span><b
							class="block font-display text-2xl"
						>
							{report.summary?.same ?? 0}
						</b><span class="text-[13px] text-ink-muted">{m.fb_r_same_hint()}</span>
					</div>
					<div class="rounded-lg bg-chip-warn p-4">
						<span class="text-xs font-semibold text-warning-ink">{m.fb_k_conflicts()}</span><b
							class="block font-display text-2xl text-warning-ink"
						>
							{(report.conflicts ?? []).length}
						</b><span class="text-[13px] text-ink-muted">
							{(report.conflicts ?? []).map(conflictResult).join(', ')}
						</span>
					</div>
				</div>
				{#if notes.length || (report.hosts ?? []).length}
					<div class="flex flex-col gap-2">
						<b class="text-sm">{m.fb_todo()}</b>
						{#each notes as n, i (i)}
							<div
								class="flex gap-3 rounded-lg border p-3 text-[13px] {n.level === 'warn'
									? 'border-status-warning/50 bg-chip-warn'
									: 'border-chip-info-line bg-chip-info'}"
							>
								{#if n.level === 'warn'}<TriangleAlert
										class="mt-0.5 size-4 flex-none text-warning-ink"
										aria-hidden="true"
									/>{:else}<CircleAlert
										class="mt-0.5 size-4 flex-none text-brand-blue"
										aria-hidden="true"
									/>{/if}
								<span>{noteText(n)}</span>
							</div>
						{/each}
						{#each report.hosts ?? [] as h (h.envId)}
							<div class="flex flex-col gap-2 rounded-lg border border-line p-3 text-[13px]">
								<b>{m.fb_join_host({ name: h.name })}</b>
								{#if h.command}
									<div class="flex items-start gap-2">
										<pre
											class="flex-1 overflow-auto rounded bg-term p-2 font-mono text-[11px] text-term-ink">{h.command}</pre>
										<CopyButton text={h.command} />
									</div>
								{:else}
									<span class="text-ink-muted">{m.fb_join_hosts_page()}</span>
								{/if}
							</div>
						{/each}
					</div>
				{/if}
				{#if (report.dns ?? []).length}
					<div class="flex flex-col gap-2">
						<b class="text-sm">{m.fb_dns_title()}</b>
						<table class="w-full text-[13px]">
							<thead>
								<tr
									class="bg-brand-light text-left text-[11px] tracking-wide text-ink-muted uppercase"
								>
									<th class="px-3 py-2">{m.fb_kind_route()}</th><th class="px-3 py-2">
										{m.fb_dns_now()}
									</th><th class="px-3 py-2">{m.fb_dns_should()}</th><th class="px-3 py-2"></th>
								</tr>
							</thead>
							<tbody>
								{#each report.dns ?? [] as d (d.domain)}
									<tr class="border-b border-line-soft">
										<td class="px-3 py-2 font-mono">{d.domain}</td><td class="px-3 py-2 font-mono">
											{(d.addresses ?? []).join(', ') || '–'}
										</td><td class="px-3 py-2 font-mono">
											{(d.expected ?? []).join(', ') || '–'}
										</td><td class="px-3 py-2">
											<span
												class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase {d.ok
													? chipClass.ok
													: chipClass.warn}"
											>
												{d.ok ? m.fb_dns_ok() : m.fb_dns_change()}
											</span>
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				{/if}
				{#if (report.notified ?? []).length}
					<div class="flex flex-col gap-2">
						<b class="text-sm">{m.fb_who_told()}</b>
						<div class="overflow-x-auto">
							<table class="w-full text-[13px]">
								<thead>
									<tr
										class="bg-brand-light text-left text-[11px] tracking-wide text-ink-muted uppercase"
									>
										<th class="w-[25%] px-3 py-2">{m.fb_col_who()}</th><th
											class="w-[18%] px-3 py-2"
										>
											{m.fb_col_where()}
										</th><th class="px-3 py-2">{m.fb_entry()}</th>
									</tr>
								</thead>
								<tbody>
									{#each report.notified ?? [] as n, i (i)}
										<tr class="border-b border-line-soft">
											<td class="px-3 py-2.5">
												<span
													class="inline-flex rounded-full border px-2.5 py-1 text-xs font-semibold {n.kind ===
													'admins'
														? 'border-lv-tenant-line bg-lv-tenant-bg text-lv-tenant'
														: n.kind === 'provider'
															? 'border-lv-provider-line bg-lv-provider-bg text-lv-provider'
															: 'border-lv-me-line bg-lv-me-bg text-lv-me'}"
												>
													{n.kind === 'admins' ? m.fb_admins_of({ name: n.name }) : n.name}
												</span>
											</td>
											<td class="px-3 py-2.5">
												{n.where === 'inbox+mail'
													? m.fb_inbox_mail()
													: n.where === 'mail'
														? m.fb_mail()
														: m.fb_audit_log()}
											</td>
											<td class="px-3 py-2.5">{n.what}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					</div>
				{/if}
			</section>
		{/if}
	{:else if imp && imp.status === 'preview' && !plan}
		<Notice kind="warning" title={m.fb_expired_title()}>
			{meCloud() ? m.cloud_fb_expired_text() : m.fb_expired_text()}
			<a href={`/backups/import${q}`} class="font-semibold text-brand-blue hover:underline">
				{m.fb_open_again()}
			</a>
		</Notice>
	{:else if !failure}
		<Spinner label={m.common_loading()} />
	{/if}
</div>

<ConfirmDialog
	bind:open={undoOpen}
	title={m.fb_undo_title()}
	description={m.fb_undo_text()}
	confirmLabel={m.fb_undo()}
	danger
	onconfirm={undo}
/>

<style>
	.fb-kpi {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 14px 16px;
		background: var(--color-card);
		border: 1px solid var(--color-line);
		border-radius: 12px;
	}
	.fb-kpi-warn {
		border: 2px solid var(--color-status-warning);
		background: var(--color-chip-warn);
	}
	.fb-kpi-label {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
	}
	.fb-kpi-value {
		font-family: var(--font-display);
		font-size: 24px;
		font-weight: 700;
		line-height: 1.15;
	}
	.fb-count {
		border-radius: 999px;
		padding: 1px 8px;
		font-size: 10.5px;
		font-weight: 700;
		letter-spacing: 0.04em;
		text-transform: uppercase;
	}
	.fb-conflict-row {
		background: #fffaf0;
		box-shadow: inset 3px 0 0 var(--color-status-warning);
	}
	.fb-choice {
		display: flex;
		gap: 12px;
		align-items: flex-start;
		padding: 13px 15px;
		border: 1px solid var(--color-line);
		border-radius: 10px;
		background: var(--color-card);
		cursor: pointer;
		font-size: 14px;
	}
	.fb-choice.fb-on {
		border: 2px solid var(--color-brand-blue);
		padding: 12px 14px;
	}
	.fb-choice input {
		margin-top: 3px;
		width: 16px;
		height: 16px;
		flex: none;
		accent-color: var(--color-brand-blue);
	}
	.fb-choice b {
		display: block;
		font-weight: 600;
	}
	.fb-hint {
		display: block;
		margin-top: 2px;
		font-size: 13px;
		line-height: 1.45;
		color: var(--color-ink-muted);
	}
	progress {
		appearance: none;
		border: 0;
		border-radius: 999px;
		background: var(--color-line-soft);
	}
	progress::-webkit-progress-bar {
		background: var(--color-line-soft);
		border-radius: 999px;
	}
	progress::-webkit-progress-value {
		background: var(--color-dot-ok);
		border-radius: 999px;
	}
	progress::-moz-progress-bar {
		background: var(--color-dot-ok);
		border-radius: 999px;
	}
</style>
