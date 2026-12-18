<script lang="ts">
	import { goto } from '$app/navigation';
	import {
		Check,
		CircleAlert,
		FileText,
		Play,
		Plus,
		Terminal,
		TriangleAlert,
		Upload
	} from '@lucide/svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { MAX_UPLOAD, bytes, uploadFile, type FullBackupImport } from '#lib/fullbackup.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let token = $state('');
	let imp = $state<FullBackupImport | undefined>();
	let progress = $state(0);
	let uploading = $state(false);
	let failure = $state('');
	let secret = $state('');
	let useCode = $state(false);
	let busy = $state(false);
	let restoreData = $state(true);
	let dry = $state<FullBackupImport | undefined>();

	const header = $derived({ 'X-Setup-Token': token.trim() });

	async function upload(f: File) {
		if (!token.trim()) {
			failure = m.fb_fresh_token_first();
			return;
		}
		if (f.size > MAX_UPLOAD) {
			failure = m.fb_too_large();
			return;
		}
		failure = '';
		uploading = true;
		try {
			const up = await uploadFile('/api/v1/setup/restore/upload', f, header, (p) => (progress = p))
				.promise;
			imp = await call(
				api.POST('/setup/restore', { params: { header }, body: { uploadId: up.uploadId } })
			);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			uploading = false;
		}
	}

	async function unlock(e: SubmitEvent) {
		e.preventDefault();
		if (!imp) return;
		busy = true;
		failure = '';
		try {
			imp = await call(
				api.POST('/setup/restore/{importId}/unlock', {
					params: { path: { importId: imp.id }, header },
					body: { secret }
				})
			);
			secret = '';
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function start(dryRun: boolean) {
		if (!imp) return;
		busy = true;
		failure = '';
		try {
			const r = await call(
				api.POST('/setup/restore/{importId}/apply', {
					params: { path: { importId: imp.id }, header },
					body: { restoreData, dryRun }
				})
			);
			if (dryRun) dry = r;
			else imp = r;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	$effect(() => {
		if (imp?.status !== 'running') return;
		const id = imp.id;
		const t = setInterval(async () => {
			try {
				imp = await call(
					api.GET('/setup/restore/{importId}', { params: { path: { importId: id }, header } })
				);
			} catch {
				/* the server is busy restoring */
			}
		}, 1000);
		return () => clearInterval(t);
	});

	const content = $derived(imp?.content);
	const server = $derived(
		(content?.server ?? {}) as {
			ipv4?: string;
			domains?: string[];
			hosts?: { name: string; kind: string }[];
			users?: number;
			stacks?: number;
			licensed?: boolean;
			version?: string;
		}
	);
	const agents = $derived((server.hosts ?? []).filter((h) => h.kind === 'agent'));
	const tenantNames = $derived((content?.sections ?? []).map((s) => s.tenantName));
	const snapshots = $derived(content?.snapshots.length ?? 0);
	type Report = {
		notes?: { level: string; code: string; args?: Record<string, unknown> }[];
		hosts?: { envId: string; name: string; command?: string }[];
		dns?: { domain: string; addresses: string[]; expected: string[]; ok: boolean }[];
	};
	const report = $derived((imp?.report ?? {}) as Report);
	const done = $derived(imp?.status === 'done' || imp?.status === 'failed');

	const steps = $derived([
		{ key: 'server', label: m.fb_fresh_s1() },
		{ key: 'vault', label: m.fb_fresh_s2() },
		{ key: 'users', label: m.fb_fresh_s3() },
		{ key: 'data', label: m.fb_fresh_s4() },
		{ key: 'stacks', label: m.fb_fresh_s5() },
		{ key: 'domains', label: m.fb_fresh_s6() },
		{ key: 'check', label: m.fb_fresh_s7() }
	]);
	const stepStatus = (key: string) => imp?.steps.find((s) => s.key === key)?.status ?? 'pending';
</script>

<svelte:head><title>{m.fb_fresh_title()} · CON10ER</title></svelte:head>

<div class="grid gap-6 xl:grid-cols-[minmax(0,1.38fr)_minmax(0,1fr)]">
	<div class="flex min-w-0 flex-col gap-5">
		<div>
			<h1 class="font-display text-[34px] leading-tight font-bold">{m.fb_fresh_title()}</h1>
			<p class="mt-1.5 text-sm text-ink-muted">{m.fb_fresh_sub()}</p>
		</div>
		<div class="grid gap-3 sm:grid-cols-2">
			<a href="/setup" class="card flex flex-col gap-2 p-5 hover:border-select-line">
				<span class="flex items-center gap-3">
					<span class="size-4 rounded-full border-2 border-line-strong"></span><Plus
						class="size-4 text-brand-blue"
						aria-hidden="true"
					/><b>{m.fb_fresh_new()}</b>
				</span>
				<span class="text-sm text-ink-muted">{m.fb_fresh_new_hint()}</span>
			</a>
			<div
				class="card flex flex-col gap-2 border-2 border-brand-blue bg-select/40 p-5"
				aria-current="true"
			>
				<span class="flex items-center gap-3">
					<span class="grid size-4 place-items-center rounded-full border-2 border-brand-blue">
						<span class="size-2 rounded-full bg-brand-blue"></span>
					</span><Upload class="size-4 text-brand-blue" aria-hidden="true" /><b>
						{m.fb_fresh_restore()}
					</b>
				</span>
				<span class="text-sm text-ink-muted">{m.fb_fresh_restore_hint()}</span>
			</div>
		</div>

		{#if failure}<Notice kind="error">{failure}</Notice>{/if}

		<section class="card flex flex-col gap-4 p-5" aria-labelledby="fr-1">
			<h2 id="fr-1" class="font-display text-lg font-bold">1 · {m.fb_fresh_file_pass()}</h2>
			<label class="flex flex-col gap-1.5 text-sm font-semibold">
				{m.field_setup_token()}
				<input
					class="input font-mono font-normal"
					autocomplete="off"
					spellcheck="false"
					bind:value={token}
					disabled={!!imp}
				/>
				<span class="text-xs font-normal text-ink-muted">{m.setup_token_hint()}</span>
			</label>
			{#if !imp}
				<label
					class="flex cursor-pointer flex-col items-center gap-2 rounded-xl border-2 border-dashed border-line-strong p-6 text-center text-sm hover:bg-brand-light"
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
						<span>{m.fb_uploading({ p: Math.round(progress * 100) })}</span>
					{:else}
						<b>{m.fb_fresh_drop()}</b><span class="text-xs text-ink-muted">{m.fb_drop_hint()}</span>
					{/if}
				</label>
			{:else if imp.head}
				{@const h = imp.head}
				<div
					class="flex flex-wrap items-center gap-3 rounded-xl border-2 border-dashed border-line-strong p-4"
				>
					<FileText class="size-5 text-brand-blue" aria-hidden="true" />
					<span class="min-w-0 flex-1">
						<b class="block truncate font-mono text-sm">{imp.fileName}</b>
						<span class="text-xs text-ink-muted">
							{bytes(h.size)} · {h.kind === 'server' ? m.fb_srv_title() : h.kind} · CON10ER {h.con10er}
							· {formatDateTime(h.createdAt)}
						</span>
					</span>
					<span
						class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase {h.checksumOk &&
						h.complete
							? 'bg-chip-ok text-success-ink'
							: 'bg-chip-error text-danger-ink'}"
					>
						{h.checksumOk && h.complete ? m.fb_fresh_sum_ok() : m.fb_file_damaged()}
					</span>
					<span
						class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase {h.compatible
							? 'bg-chip-ok text-success-ink'
							: 'bg-chip-error text-danger-ink'}"
					>
						{h.compatible ? m.fb_fresh_version_ok() : m.fb_too_new()}
					</span>
				</div>
				{#if h.kind !== 'server'}<Notice kind="error">{m.fb_fresh_not_server()}</Notice>{/if}
				{#if !h.compatible}<Notice kind="error" title={m.fb_update_first()}>
						{m.fb_update_first_text({ file: h.con10er })}
					</Notice>{/if}
				{#if !imp.unlocked}
					<form class="grid gap-4 sm:grid-cols-2" onsubmit={unlock}>
						<label class="flex flex-col gap-1.5 text-sm font-semibold">
							{useCode ? m.fb_recovery_code() : m.fb_fresh_server_pass()}
							<input
								class="input font-mono font-normal"
								type="password"
								autocomplete="off"
								bind:value={secret}
							/>
							<span class="text-xs font-normal text-ink-muted">
								<button
									type="button"
									class="font-semibold text-brand-blue hover:underline"
									onclick={() => (useCode = !useCode)}
								>
									{useCode ? m.fb_fresh_use_pass() : m.fb_fresh_use_code()}
								</button>
							</span>
						</label>
						<label class="flex flex-col gap-1.5 text-sm font-semibold">
							{m.fb_fingerprint()}
							<input
								class="input font-mono font-normal text-ink-muted"
								readonly
								value={h.keyId ?? '–'}
							/>
							<span class="text-xs font-normal text-ink-muted">{m.fb_fresh_fp_hint()}</span>
						</label>
						<div class="sm:col-span-2">
							<button
								type="submit"
								class="btn btn-primary"
								disabled={busy || !secret || !h.compatible || h.kind !== 'server'}
							>
								{busy ? m.fb_unlocking() : m.fb_fresh_unlock()}
							</button>
						</div>
					</form>
				{:else}
					<div class="flex gap-3 rounded-lg border border-dot-ok/40 bg-chip-ok p-3 text-[13px]">
						<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" />
						<span>
							{m.fb_fresh_unlocked({
								n: tenantNames.length,
								names: tenantNames.join(', '),
								stacks: server.stacks ?? 0,
								users: server.users ?? 0,
								domains: server.domains?.length ?? 0,
								hosts: server.hosts?.length ?? 0
							})}
						</span>
					</div>
				{/if}
			{/if}
		</section>

		{#if imp?.unlocked && !done}
			<section class="card flex flex-col p-5" aria-labelledby="fr-2">
				<h2 id="fr-2" class="mb-2 font-display text-lg font-bold">2 · {m.fb_fresh_changes()}</h2>
				<div class="flex gap-3 border-b border-line-soft py-3">
					<TriangleAlert class="mt-0.5 size-4 flex-none text-warning-ink" aria-hidden="true" />
					<span class="text-sm">
						<b>{m.fb_fresh_ip({ old: server.ipv4 || '–' })}</b><span
							class="block text-[13px] text-ink-muted"
						>
							{m.fb_fresh_ip_text({ n: server.domains?.length ?? 0 })}
						</span>
					</span>
				</div>
				<div class="flex gap-3 border-b border-line-soft py-3">
					<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" />
					<span class="text-sm">
						<b>{m.fb_fresh_certs({ n: server.domains?.length ?? 0 })}</b><span
							class="block text-[13px] text-ink-muted"
						>
							{m.fb_fresh_certs_text()}
						</span>
					</span>
				</div>
				<div class="flex gap-3 border-b border-line-soft py-3">
					{#if server.licensed}
						<TriangleAlert class="mt-0.5 size-4 flex-none text-warning-ink" aria-hidden="true" />
					{:else}
						<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" />
					{/if}
					<span class="text-sm">
						<b>{server.licensed ? m.fb_fresh_license() : m.fb_fresh_license_free()}</b><span
							class="block text-[13px] text-ink-muted"
						>
							{server.licensed ? m.fb_fresh_license_text() : m.fb_fresh_license_none()}
						</span>
					</span>
				</div>
				{#if snapshots}
					<div class="flex items-start gap-3 border-b border-line-soft py-3">
						<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" />
						<span class="flex-1 text-sm">
							<b>{m.fb_fresh_data({ n: snapshots })}</b><span
								class="block text-[13px] text-ink-muted"
							>
								{m.fb_fresh_data_text()}
							</span>
						</span>
						<label class="flex items-center gap-2 text-sm">
							<input
								type="checkbox"
								class="size-4"
								bind:checked={restoreData}
							/>{m.fb_fresh_fetch()}
						</label>
					</div>
				{/if}
				{#if agents.length}
					<div class="flex gap-3 border-b border-line-soft py-3">
						<TriangleAlert class="mt-0.5 size-4 flex-none text-warning-ink" aria-hidden="true" />
						<span class="text-sm">
							<b>{m.fb_fresh_agents({ n: agents.length })}</b><span
								class="block text-[13px] text-ink-muted"
							>
								{m.fb_fresh_agents_text({ names: agents.map((a) => a.name).join(', ') })}
							</span>
						</span>
					</div>
				{/if}
				<div class="flex gap-3 py-3">
					<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" />
					<span class="text-sm">
						<b>{m.fb_fresh_login()}</b><span class="block text-[13px] text-ink-muted">
							{m.fb_fresh_login_text()}
						</span>
					</span>
				</div>
			</section>
			{#if dry?.plan}
				<Notice kind="info" title={m.fb_fresh_dry_title()}>
					{m.fb_fresh_dry({
						n: dry.plan.summary.new + dry.plan.summary.replace,
						same: dry.plan.summary.same
					})}
				</Notice>
			{/if}
			<div class="flex flex-wrap items-center gap-3">
				<button
					type="button"
					class="btn btn-primary h-11"
					disabled={busy}
					onclick={() => start(false)}
				>
					<Play class="size-4" aria-hidden="true" />{m.fb_fresh_start()}
				</button>
				<button
					type="button"
					class="btn btn-neutral h-11"
					disabled={busy}
					onclick={() => start(true)}
				>
					{m.fb_fresh_dry_run()}
				</button>
				<span class="text-[13px] text-ink-muted">{m.fb_fresh_dry_hint()}</span>
			</div>
		{/if}

		{#if done && imp}
			<section
				class="card flex flex-col gap-3 border-t-[3px] p-5 {imp.status === 'done'
					? 'border-t-dot-ok'
					: 'border-t-status-danger'}"
			>
				<h2 class="font-display text-lg font-bold">
					{imp.status === 'done' ? m.fb_fresh_done() : m.fb_import_failed_title()}
				</h2>
				{#if imp.error}<Notice kind="error">{imp.error}</Notice>{/if}
				{#each report.notes ?? [] as n, i (i)}
					<div
						class="flex gap-3 rounded-lg border p-3 text-[13px] {n.level === 'warn'
							? 'border-status-warning/50 bg-chip-warn'
							: 'border-chip-info-line bg-chip-info'}"
					>
						<CircleAlert class="mt-0.5 size-4 flex-none" aria-hidden="true" />
						<span>
							{n.code === 'license_reactivate'
								? m.fb_n_license()
								: n.code === 'agents_rejoin'
									? m.fb_n_agents({ n: String(n.args?.hosts ?? '') })
									: n.code === 'certificates_reissued'
										? m.fb_n_certs({ n: String(n.args?.domains ?? '') })
										: n.code === 'new_ip'
											? m.fb_n_new_ip({
													old: String(n.args?.old ?? ''),
													new: String(n.args?.new ?? ''),
													n: String(n.args?.domains ?? '')
												})
											: n.code}
						</span>
					</div>
				{/each}
				{#each report.hosts ?? [] as h (h.envId)}
					<div class="flex flex-col gap-2 rounded-lg border border-line p-3 text-[13px]">
						<b>{m.fb_join_host({ name: h.name })}</b>
						{#if h.command}<div class="flex items-start gap-2">
								<pre
									class="flex-1 overflow-auto rounded bg-term p-2 font-mono text-[11px] text-term-ink">{h.command}</pre>
								<CopyButton text={h.command} />
							</div>{/if}
					</div>
				{/each}
				{#if (report.dns ?? []).length}
					<b class="text-sm">{m.fb_dns_title()}</b>
					<ul class="text-[13px]">
						{#each report.dns ?? [] as d (d.domain)}
							<li class="flex justify-between border-b border-line-soft py-1.5">
								<span class="font-mono">{d.domain}</span><span class="font-mono text-ink-muted">
									{(d.addresses ?? []).join(', ') || '–'}
								</span>
							</li>
						{/each}
					</ul>
				{/if}
				<button type="button" class="btn btn-primary self-start" onclick={() => goto('/login')}>
					{m.fb_fresh_to_login()}
				</button>
			</section>
		{/if}
	</div>

	<div class="flex min-w-0 flex-col gap-5">
		<section class="card flex flex-col gap-3 p-5" aria-labelledby="fr-steps">
			<h2 id="fr-steps" class="flex items-center gap-2 font-display text-lg font-bold">
				<span class="grid size-8 place-items-center rounded-lg bg-lv-server-bg text-lv-server">
					<Terminal class="size-4" aria-hidden="true" />
				</span>{m.fb_fresh_how()}
			</h2>
			<p class="text-sm text-ink-muted">{m.fb_fresh_how_text()}</p>
			<ol class="rounded-lg bg-term p-4 font-mono text-[12.5px] leading-relaxed text-term-ink">
				{#each steps as s, i (s.key)}
					{@const st = stepStatus(s.key)}
					<li class="flex justify-between gap-3">
						<span>[{i + 1}/{steps.length}] {s.label}</span>
						<span
							class={st === 'ok'
								? 'text-brand-mint'
								: st === 'failed'
									? 'text-status-danger'
									: st === 'warn'
										? 'text-status-warning'
										: st === 'running'
											? 'text-brand-cyan'
											: 'text-term-muted'}
						>
							{st === 'ok'
								? 'ok'
								: st === 'running'
									? m.fb_fresh_running()
									: st === 'failed'
										? m.fb_st_failed()
										: st === 'warn'
											? m.fb_fresh_note()
											: m.fb_waiting()}
						</span>
					</li>
				{/each}
			</ol>
			{#if imp?.status === 'running'}<Spinner label={m.fb_import_running_title()} />{/if}
		</section>
		<section class="card flex flex-col gap-2 p-5 text-sm">
			<b>{m.fb_fresh_no_way_back()}</b>
			<p class="text-ink-muted">{m.fb_fresh_no_way_back_text()}</p>
		</section>
	</div>
</div>
