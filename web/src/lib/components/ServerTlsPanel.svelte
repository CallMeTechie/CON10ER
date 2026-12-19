<script lang="ts">
	import { ChevronDown, X } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import Toggle from './Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { downloadText } from '#lib/download.ts';
	import {
		daysUntil,
		formatDay,
		formatDayTime,
		type ServerTls,
		type ServerTlsInput
	} from '#lib/sysupdate.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	type Mode = 'custom' | 'acme' | 'off';

	let data = $state<ServerTls | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let renewing = $state(false);
	let checking = $state(false);
	const uid = $props.id();

	// form
	let mode = $state<Mode>('off');
	let httpsPort = $state(8443);
	let httpPort = $state(80);
	let redirect = $state(true);
	let hsts = $state(false);
	let certSource = $state<'upload' | 'files'>('upload');
	let certFile = $state('');
	let keyFile = $state('');
	let certPem = $state('');
	let certName = $state('');
	let keyPem = $state('');
	let keyName = $state('');
	let domains = $state<string[]>([]);
	let domainDraft = $state('');
	let email = $state('');
	let directory = $state<'production' | 'staging' | 'custom'>('production');
	let directoryUrl = $state('');

	function fill(d: ServerTls) {
		const s = d.settings;
		mode = s.mode;
		httpsPort = s.httpsPort;
		httpPort = s.httpPort;
		redirect = s.redirect;
		hsts = s.hsts;
		certSource = s.certSource;
		certFile = s.certFile;
		keyFile = s.keyFile;
		certPem = keyPem = certName = keyName = '';
		domains = [...s.acmeDomains];
		domainDraft = '';
		email = s.acmeEmail;
		directory = s.acmeDirectory;
		directoryUrl = s.acmeDirectoryUrl;
	}

	async function load() {
		try {
			data = await call(api.GET('/system/tls'));
			fill(data);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	// While a certificate is being issued, look again every few seconds.
	$effect(() => {
		if (!data?.issuing) return;
		const t = setInterval(async () => {
			try {
				const d = await call(api.GET('/system/tls'));
				data = d;
				if (!d.issuing) clearInterval(t);
			} catch {
				clearInterval(t);
			}
		}, 3000);
		return () => clearInterval(t);
	});

	const locked = $derived(!!data?.managedByEnv);

	function addDomain() {
		const v = domainDraft.trim().toLowerCase().replace(/,+$/, '');
		if (v && !domains.includes(v)) domains = [...domains, v];
		domainDraft = '';
	}

	async function pick(e: Event, kind: 'cert' | 'key') {
		const f = (e.currentTarget as HTMLInputElement).files?.[0];
		if (!f) return;
		const text = await f.text();
		if (kind === 'cert') {
			certPem = text;
			certName = f.name;
		} else {
			keyPem = text;
			keyName = f.name;
		}
	}

	async function save() {
		if (domainDraft.trim()) addDomain();
		const body: ServerTlsInput = {
			mode,
			httpsPort: Number(httpsPort),
			httpPort: Number(httpPort),
			redirect,
			hsts,
			certSource,
			certFile: certFile.trim(),
			keyFile: keyFile.trim(),
			acmeDomains: domains,
			acmeEmail: email.trim(),
			acmeDirectory: directory,
			acmeDirectoryUrl: directoryUrl.trim()
		};
		if (certPem || keyPem) {
			body.certificatePem = certPem;
			body.privateKeyPem = keyPem;
		}
		busy = true;
		try {
			data = await call(api.PUT('/system/tls', { body }));
			fill(data);
			toasts.success(m.tls_saved());
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function renew() {
		renewing = true;
		try {
			data = await call(api.POST('/system/tls/renew'));
			toasts.success(m.tls_renewed());
		} catch (err) {
			toasts.error(errorMessage(err));
			void load();
		} finally {
			renewing = false;
		}
	}

	async function checkPort() {
		if (domainDraft.trim()) addDomain();
		checking = true;
		try {
			const r = await call(api.POST('/system/tls/check-port', { body: { domains } }));
			if (r.ok) toasts.success(r.message);
			else toasts.error(r.message);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			checking = false;
		}
	}

	const cert = $derived(data?.certificate);
	const renewDays = $derived(data?.renewBeforeDays ?? 30);
	const left = $derived(cert ? daysUntil(cert.notAfter) : 0);
	const total = $derived(
		cert
			? Math.max(
					1,
					Math.round(
						(new Date(cert.notAfter).getTime() - new Date(cert.notBefore).getTime()) / 86_400_000
					)
				)
			: 0
	);
	const used = $derived(cert ? Math.min(total, Math.max(0, total - left - 1)) : 0);
	const renewFrom = $derived(
		cert ? new Date(new Date(cert.notAfter).getTime() - renewDays * 86_400_000).toISOString() : ''
	);
	const httpsListener = $derived(data?.listeners.find((l) => l.kind === 'https'));
	const badErrors = $derived(data?.listeners.filter((l) => l.error) ?? []);
	const redirectUrl = $derived(
		`https://${domains[0] ?? (typeof location === 'undefined' ? 'localhost' : location.hostname)}${
			Number(httpsPort) === 443 ? '' : ':' + httpsPort
		}`
	);
	const acmeState = $derived.by(() => {
		if (data?.issuing) return { text: m.tls_status_issuing(), cls: 'text-ink' };
		if (data?.settings.mode !== 'acme' || !data.active)
			return { text: m.tls_status_inactive(), cls: 'text-ink-muted' };
		if (!cert) return { text: m.tls_status_none(), cls: 'text-warning-ink' };
		if (left < 0) return { text: m.tls_status_expired(), cls: 'text-danger-ink' };
		if (left < renewDays - 2) return { text: m.tls_status_expiring(), cls: 'text-warning-ink' };
		return { text: m.tls_status_valid(), cls: 'text-success-ink' };
	});

	const modes: { id: Mode; title: () => string; text: () => string }[] = [
		{ id: 'custom', title: m.tls_mode_custom, text: m.tls_mode_custom_text },
		{ id: 'acme', title: m.tls_mode_acme, text: m.tls_mode_acme_text },
		{ id: 'off', title: m.tls_mode_off, text: m.tls_mode_off_text }
	];
</script>

{#if !data}
	{#if failure}
		<Notice kind="error">{failure}</Notice>
	{:else}
		<div class="p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
{:else}
	<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1.6fr)_minmax(300px,1fr)]">
		<div class="flex min-w-0 flex-col gap-4">
			{#if locked}
				<Notice kind="info">{m.tls_env_managed()}</Notice>
			{/if}
			<section
				class="flex flex-col gap-4 rounded-xl border border-line bg-card p-5"
				aria-labelledby="{uid}-https"
			>
				<div class="flex items-start justify-between gap-4">
					<div>
						<h2 id="{uid}-https" class="font-display text-base font-bold">{m.tls_https_title()}</h2>
						<p class="mt-1 text-[13px] text-ink-muted">{m.tls_https_text()}</p>
					</div>
					{#if data.error}
						<span class="tls-badge bg-chip-error text-danger-ink" title={data.error}>
							<span class="size-1.5 rounded-full bg-status-danger" aria-hidden="true"></span>
							{m.tls_badge_error()}
						</span>
					{:else if data.active && httpsListener}
						<span class="tls-badge bg-chip-ok text-success-ink">
							<span class="size-1.5 rounded-full bg-dot-ok" aria-hidden="true"></span>
							{m.tls_badge_active({ port: data.settings.httpsPort })}
						</span>
					{:else}
						<span class="tls-badge bg-chip-neutral text-ink-muted">
							<span class="size-1.5 rounded-full bg-dot-neutral" aria-hidden="true"></span>
							{m.tls_badge_off()}
						</span>
					{/if}
				</div>
				<div role="radiogroup" aria-label={m.tls_mode_label()} class="grid gap-2.5 sm:grid-cols-3">
					{#each modes as md (md.id)}
						<label
							class="flex cursor-pointer items-start gap-2.5 rounded-[10px] {mode === md.id
								? 'border-2 border-brand-blue bg-[#f4f7fc] p-3.5'
								: 'border border-line p-[15px]'} {locked ? 'cursor-not-allowed opacity-70' : ''}"
						>
							<input
								type="radio"
								name="{uid}-mode"
								value={md.id}
								class="mt-0.5 accent-brand-blue"
								bind:group={mode}
								disabled={locked}
							/>
							<span class="flex flex-col gap-1">
								<b class="text-sm">{md.title()}</b>
								<span class="text-xs leading-normal text-ink-muted">{md.text()}</span>
							</span>
						</label>
					{/each}
				</div>
				{#if data.error}
					<p class="text-[13px] text-danger-ink">{data.error}</p>
				{/if}
				{#each badErrors as l (l.addr)}
					<p class="text-[13px] text-warning-ink">
						{m.tls_listener_error({ addr: l.addr, error: l.error ?? '' })}
					</p>
				{/each}
			</section>

			{#if mode === 'acme'}
				<section
					class="flex flex-col gap-3.5 rounded-xl border border-line bg-card p-5"
					aria-labelledby="{uid}-acme"
				>
					<h2 id="{uid}-acme" class="font-display text-base font-bold">{m.tls_acme_title()}</h2>
					<div class="grid grid-cols-1 gap-x-4 gap-y-3.5 md:grid-cols-2">
						<div class="flex flex-col gap-1.5">
							<label for="{uid}-domains" class="text-xs font-semibold text-ink-muted">
								{m.tls_domains()}
							</label>
							<div
								class="flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-line-strong px-2 py-[5px] focus-within:border-brand-blue"
							>
								{#each domains as d (d)}
									<span
										class="inline-flex items-center gap-1 rounded-md bg-select px-2 py-0.5 font-mono text-xs text-brand-blue"
									>
										{d}
										{#if !locked}
											<button
												type="button"
												class="grid"
												aria-label={m.tls_domain_remove({ domain: d })}
												onclick={() => (domains = domains.filter((x) => x !== d))}
											>
												<X class="size-2.5" strokeWidth={3} aria-hidden="true" />
											</button>
										{/if}
									</span>
								{/each}
								<input
									id="{uid}-domains"
									class="min-w-24 flex-1 border-0 bg-transparent font-mono text-[13px] outline-none placeholder:font-sans placeholder:text-ink-faint"
									bind:value={domainDraft}
									disabled={locked}
									placeholder={domains.length ? '' : m.tls_domains_placeholder()}
									onblur={addDomain}
									onkeydown={(e) => {
										if (e.key === 'Enter' || e.key === ',' || e.key === ' ') {
											e.preventDefault();
											addDomain();
										}
									}}
								/>
							</div>
							<span class="text-xs text-ink-muted">{m.tls_domains_hint()}</span>
						</div>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.tls_email()}</span>
							<input type="email" class="input" bind:value={email} disabled={locked} />
							<span class="text-xs text-ink-muted">{m.tls_email_hint()}</span>
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.tls_directory()}</span>
							<span class="relative">
								<select class="input appearance-none pr-9" bind:value={directory} disabled={locked}>
									<option value="production">{m.tls_dir_production()}</option>
									<option value="staging">{m.tls_dir_staging()}</option>
									<option value="custom">{m.tls_dir_custom()}</option>
								</select>
								<ChevronDown
									class="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 text-ink-muted"
									aria-hidden="true"
								/>
							</span>
							<span class="text-xs text-ink-muted">{m.tls_directory_hint()}</span>
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.tls_challenge()}</span>
							<span class="relative">
								<select class="input appearance-none pr-9" disabled={locked}>
									<option>{m.tls_challenge_http01()}</option>
								</select>
								<ChevronDown
									class="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 text-ink-muted"
									aria-hidden="true"
								/>
							</span>
							<span class="text-xs text-ink-muted">{m.tls_challenge_hint()}</span>
						</label>
						{#if directory === 'custom'}
							<label class="flex flex-col gap-1.5 md:col-span-2">
								<span class="text-xs font-semibold text-ink-muted">{m.tls_directory_url()}</span>
								<input
									class="input font-mono text-[13px]"
									bind:value={directoryUrl}
									placeholder="https://acme.example.de/directory"
									disabled={locked}
								/>
							</label>
						{/if}
					</div>
					<div
						class="grid gap-3 rounded-[10px] border border-line-soft bg-brand-light p-3.5 text-[13px] sm:grid-cols-3"
					>
						<div class="flex flex-col gap-1">
							<span class="text-xs text-ink-muted">{m.tls_status()}</span>
							<b class={acmeState.cls}>{acmeState.text}</b>
						</div>
						<div class="flex flex-col gap-1">
							<span class="text-xs text-ink-muted">{m.tls_issued()}</span>
							<b>{cert && data.settings.mode === 'acme' ? formatDayTime(cert.notBefore) : '–'}</b>
						</div>
						<div class="flex flex-col gap-1">
							<span class="text-xs text-ink-muted">{m.tls_next_renewal()}</span>
							<b>
								{cert && data.settings.mode === 'acme'
									? m.tls_next_renewal_value({ date: formatDay(renewFrom) })
									: '–'}
							</b>
							<span class="text-xs text-ink-muted">{m.tls_renew_before({ days: renewDays })}</span>
						</div>
					</div>
					<div class="flex flex-wrap gap-2">
						<button
							type="button"
							class="tls-btn"
							onclick={renew}
							disabled={renewing || locked || data.settings.mode !== 'acme' || !data.active}
						>
							{#if renewing}<Spinner />{/if}
							{m.tls_renew()}
						</button>
						<button
							type="button"
							class="tls-btn"
							onclick={checkPort}
							disabled={checking || domains.length === 0}
						>
							{#if checking}<Spinner />{/if}
							{m.tls_check_port()}
						</button>
					</div>
				</section>
			{:else if mode === 'custom'}
				<section
					class="flex flex-col gap-3.5 rounded-xl border border-line bg-card p-5"
					aria-labelledby="{uid}-custom"
				>
					<h2 id="{uid}-custom" class="font-display text-base font-bold">{m.tls_custom_title()}</h2>
					<div role="radiogroup" aria-label={m.tls_source()} class="flex gap-1.5">
						{#each [{ id: 'upload', label: m.tls_source_upload() }, { id: 'files', label: m.tls_source_files() }] as src (src.id)}
							<label
								class="cursor-pointer rounded-lg text-[13px] {certSource === src.id
									? 'border-2 border-brand-blue bg-select px-2.5 py-1.5 font-semibold text-brand-blue'
									: 'border border-line px-[11px] py-[7px] text-ink-faint'}"
							>
								<input
									type="radio"
									class="sr-only"
									name="{uid}-src"
									value={src.id}
									bind:group={certSource}
									disabled={locked}
								/>
								{src.label}
							</label>
						{/each}
					</div>
					{#if certSource === 'upload'}
						{#if data.settings.hasUploadedCertificate}
							<p class="text-[13px] text-ink-muted">{m.tls_uploaded_present()}</p>
						{/if}
						<div class="grid grid-cols-1 gap-x-4 gap-y-3.5 md:grid-cols-2">
							{#each [{ kind: 'cert', label: m.tls_cert_pem(), hint: m.tls_cert_pem_hint(), name: certName }, { kind: 'key', label: m.tls_key_pem(), hint: m.tls_key_pem_hint(), name: keyName }] as f (f.kind)}
								<div class="flex flex-col gap-1.5">
									<span class="text-xs font-semibold text-ink-muted" id="{uid}-{f.kind}-l">
										{f.label}
									</span>
									<label
										class="flex h-10 cursor-pointer items-center gap-3 rounded-lg border border-line-strong px-3 text-sm"
									>
										<input
											type="file"
											class="sr-only"
											accept=".pem,.crt,.key,.cer,text/plain"
											aria-labelledby="{uid}-{f.kind}-l"
											disabled={locked}
											onchange={(e) => pick(e, f.kind as 'cert' | 'key')}
										/>
										<span class="font-semibold text-brand-blue">{m.tls_pick_file()}</span>
										<span class="truncate text-ink-muted">
											{f.name ? m.tls_file_chosen({ name: f.name }) : m.tls_no_file()}
										</span>
									</label>
									<span class="text-xs text-ink-muted">{f.hint}</span>
								</div>
							{/each}
						</div>
					{:else}
						<div class="grid grid-cols-1 gap-x-4 gap-y-3.5 md:grid-cols-2">
							<label class="flex flex-col gap-1.5">
								<span class="text-xs font-semibold text-ink-muted">{m.tls_cert_file()}</span>
								<input
									class="input font-mono text-[13px]"
									bind:value={certFile}
									placeholder="/etc/con10er/tls/fullchain.pem"
									disabled={locked}
								/>
								<span class="text-xs text-ink-muted">{m.tls_files_hint()}</span>
							</label>
							<label class="flex flex-col gap-1.5">
								<span class="text-xs font-semibold text-ink-muted">{m.tls_key_file()}</span>
								<input
									class="input font-mono text-[13px]"
									bind:value={keyFile}
									placeholder="/etc/con10er/tls/privkey.pem"
									disabled={locked}
								/>
								<span class="text-xs text-ink-muted">{m.tls_files_hint()}</span>
							</label>
						</div>
					{/if}
				</section>
			{/if}

			{#if mode !== 'off'}
				<section
					class="flex flex-col gap-3.5 rounded-xl border border-line bg-card p-5"
					aria-labelledby="{uid}-ports"
				>
					<h2 id="{uid}-ports" class="font-display text-base font-bold">{m.tls_ports_title()}</h2>
					<div class="grid grid-cols-1 gap-x-4 gap-y-3.5 md:grid-cols-2">
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.tls_https_port()}</span>
							<input
								type="number"
								min="1"
								max="65535"
								class="input"
								bind:value={httpsPort}
								disabled={locked}
							/>
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.tls_http_port()}</span>
							<input
								type="number"
								min="0"
								max="65535"
								class="input"
								bind:value={httpPort}
								disabled={locked}
							/>
							<span class="text-xs text-ink-muted">{m.tls_http_port_hint()}</span>
						</label>
					</div>
					<div class="flex items-start gap-3 text-[13px]">
						<Toggle
							checked={redirect}
							label={m.tls_redirect()}
							disabled={locked}
							onchange={(v) => (redirect = v)}
						/>
						<span class="flex flex-col gap-0.5">
							<b>{m.tls_redirect()}</b>
							<span class="text-ink-muted">{m.tls_redirect_hint({ url: redirectUrl })}</span>
						</span>
					</div>
					<div class="flex items-start gap-3 text-[13px]">
						<Toggle
							checked={hsts}
							label={m.tls_hsts()}
							disabled={locked}
							onchange={(v) => (hsts = v)}
						/>
						<span class="flex flex-col gap-0.5">
							<b>{m.tls_hsts()}</b>
							<span class="text-ink-muted">{m.tls_hsts_hint()}</span>
						</span>
					</div>
				</section>
			{/if}

			{#if !locked}
				<div class="flex items-center justify-end gap-2.5">
					<span class="text-xs text-ink-muted">{m.tls_save_hint()}</span>
					<button
						type="button"
						class="btn btn-primary shrink-0 text-[13px]"
						onclick={save}
						disabled={busy}
					>
						{#if busy}<Spinner />{/if}
						{m.tls_save()}
					</button>
				</div>
			{/if}
		</div>

		<div class="flex flex-col gap-4">
			<section
				class="flex flex-col gap-3 rounded-xl border border-line bg-card p-5"
				aria-labelledby="{uid}-cert"
			>
				<h2 id="{uid}-cert" class="font-display text-base font-bold">{m.tls_cert_title()}</h2>
				{#if cert}
					<dl class="grid grid-cols-[110px_minmax(0,1fr)] gap-x-3 gap-y-2.5 text-[13px]">
						<dt class="text-ink-muted">{m.tls_issuer()}</dt>
						<dd>{cert.issuer}</dd>
						<dt class="text-ink-muted">{m.tls_valid_until()}</dt>
						<dd>
							<b>{formatDay(cert.notAfter)}</b>
							<span class="text-ink-muted">· {m.tls_days_left({ days: Math.max(0, left) })}</span>
						</dd>
						<dt class="text-ink-muted">{m.tls_valid_from()}</dt>
						<dd>{formatDay(cert.notBefore)}</dd>
						<dt class="text-ink-muted">{m.tls_sans()}</dt>
						<dd class="flex flex-wrap gap-1">
							{#each cert.sans as san (san)}
								<span
									class="rounded-md bg-[#f1f3f7] px-2 py-0.5 font-mono text-xs whitespace-nowrap text-[#344054]"
								>
									{san}
								</span>
							{/each}
						</dd>
						<dt class="text-ink-muted">{m.tls_key()}</dt>
						<dd>{cert.keyType}</dd>
						<dt class="text-ink-muted">{m.tls_sha256()}</dt>
						<dd class="font-mono text-[11.5px] break-all" title={cert.sha256}>
							{cert.sha256.slice(0, 23)}:…:{cert.sha256.slice(-8)}
						</dd>
					</dl>
					<progress
						class="tls-used"
						max={total}
						value={used}
						aria-label={m.tls_days_used({ used, total })}
					></progress>
					<span class="text-xs text-ink-muted">{m.tls_days_used({ used, total })}</span>
					{#if cert.chainPem}
						<button
							type="button"
							class="self-start text-[13px] font-semibold text-brand-blue hover:underline"
							onclick={() => downloadText('con10er-chain.pem', cert.chainPem)}
						>
							{m.tls_download_chain()}
						</button>
					{/if}
				{:else}
					<p class="text-[13px] text-ink-muted">{m.tls_no_cert()}</p>
				{/if}
			</section>
			<section
				class="flex flex-col gap-2.5 rounded-xl border border-line bg-card p-5"
				aria-labelledby="{uid}-hist"
			>
				<h2 id="{uid}-hist" class="font-display text-base font-bold">{m.tls_history()}</h2>
				{#each data.history as ev (ev.at + ev.message)}
					<div class="flex justify-between gap-2 text-[13px]">
						<span class={ev.kind === 'failed' ? 'text-danger-ink' : ''}>{ev.message}</span>
						<span class="whitespace-nowrap text-ink-muted">{formatDay(ev.at)}</span>
					</div>
				{:else}
					<p class="text-[13px] text-ink-muted">{m.tls_history_empty()}</p>
				{/each}
			</section>
			<section
				class="rounded-xl border border-line bg-page px-[18px] py-4 text-xs leading-relaxed text-ink-muted"
			>
				{m.tls_agents_note()}
			</section>
		</div>
	</div>
{/if}

<style>
	.tls-badge {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 4px 10px;
		border-radius: 999px;
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		white-space: nowrap;
	}
	.tls-btn {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
		height: 36px;
		padding: 0 14px;
		border-radius: 8px;
		border: 1px solid var(--color-line);
		background: #fff;
		color: var(--color-ink);
		font-size: 13px;
		font-weight: 500;
	}
	.tls-btn:not(:disabled):hover {
		background: var(--color-line-soft);
	}
	.tls-btn:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.tls-used {
		display: block;
		width: 100%;
		height: 6px;
		border: 0;
		border-radius: 3px;
		background: var(--color-line-soft);
		overflow: hidden;
		appearance: none;
	}
	.tls-used::-webkit-progress-bar {
		background: var(--color-line-soft);
		border-radius: 3px;
	}
	.tls-used::-webkit-progress-value {
		background: var(--color-dot-ok);
		border-radius: 3px;
	}
	.tls-used::-moz-progress-bar {
		background: var(--color-dot-ok);
		border-radius: 3px;
	}
</style>
