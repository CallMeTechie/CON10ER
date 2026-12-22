<script lang="ts">
	import {
		ArrowRight,
		BookOpen,
		Check,
		ChevronDown,
		Cloud,
		ExternalLink,
		Link2,
		RefreshCw,
		Server,
		ShieldCheck
	} from '@lucide/svelte';
	import { untrack, type Snippet } from 'svelte';
	import CopyButton from '../CopyButton.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import StatusChip from '../StatusChip.svelte';
	import UsageLine from './UsageLine.svelte';
	import { composeFromRun, highlightLine } from '#lib/agentcommand.ts';
	import {
		api,
		ApiFailure,
		call,
		errorMessage,
		type Enrollment,
		type Environment
	} from '#lib/api/client.ts';
	import {
		planLimit,
		planName,
		stateLabel,
		STATE_TONE,
		workspace,
		type CloudWorkspace
	} from '#lib/cloud.svelte.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import { formatDate, m, roleLabel } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { roles } from '#lib/roles.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * First sign-in to a CON10ER Cloud workspace (B4): account, first server, team, first app.
	 * The command for the first server is there at once: the host is created on the first visit.
	 */
	let {
		ws,
		done,
		total,
		onclose
	}: { ws: CloudWorkspace; done: number; total: number; onclose: () => void } = $props();

	const name = $derived(
		(session.user?.displayName || session.user?.loginName || '').split(/\s+/)[0] ?? ''
	);
	const email = $derived(session.user?.email || session.user?.loginName || '');
	const mfaOn = $derived(session.me?.mfa?.enabled ?? false);
	const connected = $derived(ws.usage.ownHosts > 0);
	const team = $derived(ws.usage.users > 1);
	const app = $derived((ws.usage.stacks ?? 0) > 0);
	const current = $derived(!connected ? 2 : !team ? 3 : !app ? 4 : 0);

	// ---- step 2: the agent of the first server ----

	type Variant = 'docker' | 'podman' | 'compose';
	let variant = $state<Variant>('docker');
	let env = $state<Environment | undefined>();
	let enrollment = $state<Enrollment | undefined>();
	/** Engine the current token's command is for. */
	let engine = $state<'docker' | 'podman'>('docker');
	let hostsLoaded = $state(false);
	let busy = $state(false);
	let failure = $state('');
	let now = $state(Date.now());

	const canConnect = $derived(session.can('environment:manage'));
	const expired = $derived(!!enrollment && new Date(enrollment.expiresAt).getTime() <= now);
	const hours = $derived(
		enrollment
			? Math.max(1, Math.round((new Date(enrollment.expiresAt).getTime() - now) / 3_600_000))
			: 24
	);
	const compose = $derived(enrollment ? composeFromRun(enrollment.command) : undefined);
	const command = $derived(
		(variant === 'compose' && compose ? compose : (enrollment?.command ?? '')).trimEnd()
	);
	const lines = $derived(command.split('\n'));

	async function issue(forEngine: 'docker' | 'podman' = engine) {
		if (!env) return;
		busy = true;
		failure = '';
		try {
			enrollment = await call(
				api.POST('/environments/{envId}/enrollment', {
					params: { path: { envId: env.id }, query: { runtime: forEngine } }
				})
			);
			engine = forEngine;
			now = Date.now();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	/** Names like "acme-01"; the next number when a name is taken. */
	async function createHost(): Promise<Environment> {
		const slug = session.me?.tenant?.activeSlug || 'server';
		for (let i = 1; ; i++) {
			try {
				return await call(
					api.POST('/environments', { body: { name: `${slug}-${String(i).padStart(2, '0')}` } })
				);
			} catch (err) {
				if (i < 9 && err instanceof ApiFailure && err.code === 'conflict') continue;
				throw err;
			}
		}
	}

	async function loadHosts() {
		busy = true;
		failure = '';
		try {
			const list = await call(api.GET('/environments'));
			env = list.find((e) => e.status === 'pending');
			hostsLoaded = true;
			// Only on the very first visit: later a new token would end the copied command.
			if (!env && list.length === 0 && canConnect) {
				env = await createHost();
				void shellData.refresh();
				await issue();
			}
		} catch (err) {
			if (!planLimit.handle(err)) failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	$effect(() => {
		if (!connected && !hostsLoaded) untrack(() => void loadHosts());
	});

	async function choose(v: Variant) {
		variant = v;
		const want = v === 'podman' ? 'podman' : 'docker';
		if (enrollment && want !== engine) await issue(want);
	}

	// While waiting for the agent look every few seconds; afterwards now and then.
	usePolling(async () => {
		now = Date.now();
		const before = ws.usage.ownHosts;
		await workspace.refresh().catch(() => undefined);
		if ((workspace.value?.usage.ownHosts ?? 0) > before) void shellData.refresh();
	}, 4000);

	// ---- step 3: the team ----

	let address = $state('');
	let role = $state('operator');
	let inviting = $state(false);
	let inviteFailure = $state('');
	$effect(() => {
		void roles.load().catch(() => undefined);
	});
	const roleNames = $derived(
		(roles.list ?? [])
			.filter((r) => r.name !== 'assistant' && !r.permissions.includes('host:shell'))
			.map((r) => r.name)
	);
	const roleOptions = $derived(
		roleNames.length ? roleNames : ['administrator', 'operator', 'deployer', 'viewer', 'auditor']
	);
	const addressOk = $derived(/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(address.trim()));

	async function invite(e: SubmitEvent) {
		e.preventDefault();
		if (!addressOk || inviting) return;
		inviting = true;
		inviteFailure = '';
		try {
			await call(api.POST('/users', { body: { email: address.trim(), role, invite: true } }));
			toasts.success(m.email_users_invited({ email: address.trim() }));
			address = '';
			await workspace.refresh();
		} catch (err) {
			if (!planLimit.handle(err)) inviteFailure = errorMessage(err);
		} finally {
			inviting = false;
		}
	}

	// On a phone steps 3 and 4 are closed until they are tapped or their turn comes.
	let opened = $state<number[]>([]);
	const isOpen = (n: number) => opened.includes(n) || current === n;
	function toggle(n: number) {
		opened = opened.includes(n) ? opened.filter((x) => x !== n) : [...opened, n];
	}

	const seg = 'h-8 rounded-[7px] px-3.5 text-[13px] whitespace-nowrap';
</script>

{#snippet number(n: number, finished: boolean)}
	<span
		class="grid size-7 shrink-0 place-items-center rounded-full border-2 text-[13px] font-bold {finished
			? 'border-success-ink bg-success-ink text-white'
			: current === n
				? 'border-brand-blue bg-select text-brand-blue'
				: 'border-line-strong text-ink-muted'}"
	>
		{#if finished}
			<Check class="size-3.5" strokeWidth={3} aria-hidden="true" />
			<span class="sr-only">{m.cloud_step_done()}</span>
		{:else}{n}{/if}
	</span>
{/snippet}

{#snippet later(n: number, title: string, finished: boolean, body: Snippet)}
	<li class="flex gap-3.5 border-t border-line-soft px-[18px] py-4 max-sm:px-3.5 max-sm:py-3">
		{@render number(n, finished)}
		<div class="min-w-0 flex-1">
			<h2 class="text-[15px] font-bold max-sm:hidden">{title}</h2>
			<button
				type="button"
				class="flex min-h-7 w-full items-center justify-between gap-2 text-left text-[13px] font-bold sm:hidden"
				aria-expanded={isOpen(n)}
				onclick={() => toggle(n)}
			>
				{title}
				<ChevronDown
					class="size-4 text-ink-faint {isOpen(n) ? 'rotate-180' : ''}"
					aria-hidden="true"
				/>
			</button>
			<div class={isOpen(n) ? '' : 'max-sm:hidden'}>{@render body()}</div>
		</div>
	</li>
{/snippet}

{#snippet stepTeam()}
	<p class="mt-1 text-[13px] text-ink-muted">{m.cloud_s3_text()}</p>
	{#if inviteFailure}<div class="mt-2.5"><Notice kind="error">{inviteFailure}</Notice></div>{/if}
	<form class="mt-2.5 flex flex-wrap items-center gap-2" onsubmit={invite} novalidate>
		<input
			class="input min-w-[200px] flex-1"
			type="email"
			aria-label={m.cloud_s3_email()}
			placeholder={m.cloud_s3_placeholder()}
			autocomplete="off"
			autocapitalize="none"
			spellcheck={false}
			bind:value={address}
		/>
		<select
			class="input w-[170px] max-sm:w-auto max-sm:flex-1"
			aria-label={m.field_role()}
			bind:value={role}
		>
			{#each roleOptions as r (r)}<option value={r}>{roleLabel(r)}</option>{/each}
		</select>
		<button type="submit" class="btn btn-secondary" disabled={inviting || !addressOk}>
			<ArrowRight class="size-4" aria-hidden="true" />{m.cloud_s3_invite()}
		</button>
	</form>
	<p class="mt-2.5 text-xs text-ink-faint">
		{ws.limits.users < 0
			? m.cloud_s3_free_unlimited({ plan: planName(ws.plan) })
			: m.cloud_s3_free({
					free: Math.max(0, ws.limits.users - ws.usage.users),
					limit: ws.limits.users,
					plan: planName(ws.plan)
				})}
	</p>
{/snippet}

{#snippet stepApp()}
	<div class="flex flex-wrap items-start justify-between gap-3">
		<p class="mt-1 min-w-0 flex-1 basis-64 text-[13px] text-ink-muted">{m.cloud_s4_text()}</p>
		{#if connected}
			<a class="btn btn-secondary btn-sm sm:-mt-5" href="/apps">{m.cloud_s4_link()}</a>
		{:else}
			<button type="button" class="btn btn-secondary btn-sm sm:-mt-5" disabled>
				{m.cloud_s4_link()}
			</button>
		{/if}
	</div>
{/snippet}

<div class="flex flex-col gap-[18px] max-sm:gap-3.5">
	<header class="flex flex-wrap items-end justify-between gap-4 max-sm:gap-1.5">
		<div class="flex min-w-0 flex-col gap-1.5 max-sm:gap-1">
			<p class="flex items-center gap-2 text-xs text-ink-faint max-sm:hidden">
				<span
					class="inline-flex items-center gap-1.5 rounded-full bg-chip-info px-2.5 py-1 text-[11px] font-semibold tracking-wide text-[#075985] uppercase"
				>
					<Cloud class="size-3" strokeWidth={2.4} aria-hidden="true" />{m.cloud_brand()}
				</span>
				{#if ws.state === 'trial' && ws.trialEndsAt}
					{m.cloud_trial_until({ date: formatDate(ws.trialEndsAt) })}
				{/if}
			</p>
			<h1 class="font-display text-[30px] leading-tight font-bold break-words max-sm:text-2xl">
				{m.cloud_welcome_title({ name })}
			</h1>
			<p class="text-[15px] text-ink-muted max-sm:hidden">
				{m.cloud_welcome_text({ tenant: ws.name })}
			</p>
			<p class="text-[13px] text-ink-muted sm:hidden">
				{m.cloud_steps_done({ done, total })}
				{#if ws.state === 'trial' && ws.trialEndsAt}
					· {m.cloud_trial_until({ date: formatDate(ws.trialEndsAt) })}
				{/if}
			</p>
		</div>
		<div class="flex flex-col items-end gap-2 text-[13px] text-ink-muted max-sm:w-full">
			<button
				type="button"
				class="text-[13px] font-semibold text-brand-blue hover:underline max-sm:hidden"
				onclick={onclose}
			>
				{m.cloud_steps_close()}
			</button>
			<span class="flex items-center gap-2.5 max-sm:w-full">
				<span
					class="block h-2 w-40 overflow-hidden rounded-full bg-line-soft max-sm:h-1.5 max-sm:w-full"
				>
					<span
						class="block h-full rounded-full bg-success-ink"
						style="width:{(done / total) * 100}%"
					></span>
				</span>
				<span class="whitespace-nowrap max-sm:sr-only">{m.cloud_steps_done({ done, total })}</span>
			</span>
		</div>
	</header>

	<div class="flex items-start gap-4 max-lg:flex-col">
		<ol class="card w-full min-w-0 flex-1 overflow-hidden" aria-label={m.cloud_steps_list()}>
			<li class="flex gap-3.5 px-[18px] py-4 max-sm:items-center max-sm:px-3.5 max-sm:py-3">
				{@render number(1, true)}
				<div class="min-w-0 flex-1">
					<h2 class="text-[15px] font-bold max-sm:text-[13px]">{m.cloud_s1_title()}</h2>
					<p class="mt-0.5 text-[13px] break-words text-ink-muted max-sm:hidden">
						{m.cloud_s1_text({ email })}
					</p>
				</div>
				{#if mfaOn}
					<span class="text-[13px] text-success-ink max-sm:hidden">{m.cloud_s1_mfa_on()}</span>
				{:else}
					<a
						class="text-[13px] font-semibold whitespace-nowrap text-brand-blue hover:underline"
						href={SETTINGS.security}
					>
						{m.cloud_s1_mfa()}
					</a>
				{/if}
			</li>

			{#if connected}
				<li class="flex gap-3.5 border-t border-line-soft px-[18px] py-4 max-sm:px-3.5 max-sm:py-3">
					{@render number(2, true)}
					<div class="min-w-0 flex-1" role="status">
						<h2 class="text-[15px] font-bold max-sm:text-[13px]">{m.cloud_s2_done()}</h2>
						<p class="mt-0.5 text-[13px] text-ink-muted">
							{ws.limits.stacks < 0
								? m.cloud_s2_done_unlimited({ count: ws.usage.ownHosts })
								: m.cloud_s2_done_text({ count: ws.usage.ownHosts, limit: ws.limits.stacks })}
						</p>
					</div>
					<a
						class="text-[13px] font-semibold whitespace-nowrap text-brand-blue hover:underline"
						href="/hosts"
					>
						{m.nav_hosts()}
					</a>
				</li>
			{:else}
				<li class="flex gap-3.5 border-t border-line-soft bg-[#fbfcff] px-[18px] py-4 max-sm:p-3.5">
					{@render number(2, false)}
					<div class="flex min-w-0 flex-1 flex-col gap-3 max-sm:gap-2.5">
						<div>
							<h2 class="text-[15px] font-bold">{m.cloud_s2_title()}</h2>
							<p class="mt-1 text-[13px] text-ink-muted max-sm:hidden">
								{m.cloud_s2_text_a()} <b>{m.cloud_s2_text_b()}</b>
								{m.cloud_s2_text_c()}
							</p>
							<p class="mt-1 text-xs leading-normal text-ink-muted sm:hidden">
								{m.cloud_s2_text_short()}
							</p>
						</div>
						{#if failure}<Notice kind="error">{failure}</Notice>{/if}
						{#if enrollment}
							<div class="flex flex-wrap items-center gap-2.5 {expired ? '' : 'max-sm:hidden'}">
								<div
									role="radiogroup"
									aria-label={m.cloud_s2_engine()}
									class="inline-flex rounded-[9px] border border-line bg-line-soft p-0.5 max-sm:hidden"
								>
									{#each [{ id: 'docker', label: 'Docker' }, { id: 'podman', label: 'Podman' }, { id: 'compose', label: m.cloud_s2_compose() }] as v (v.id)}
										<button
											type="button"
											role="radio"
											aria-checked={variant === v.id}
											class="{seg} {variant === v.id
												? 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
												: 'font-medium text-ink-muted'}"
											disabled={busy}
											onclick={() => choose(v.id as Variant)}
										>
											{v.label}
										</button>
									{/each}
								</div>
								<span class="flex-1"></span>
								<span
									class="text-xs {expired
										? 'font-semibold text-danger-ink'
										: 'text-ink-faint'} max-sm:hidden"
								>
									{expired
										? m.cloud_s2_token_expired()
										: hours === 1
											? m.cloud_s2_token_one()
											: m.cloud_s2_token({ hours })}
								</span>
								<button
									type="button"
									class="btn btn-secondary btn-sm"
									disabled={busy}
									onclick={() => issue()}
								>
									<RefreshCw class="size-3.5" aria-hidden="true" />{m.cloud_s2_new_token()}
								</button>
							</div>
							<div class="relative">
								<!-- Focusable so keyboard users can scroll long lines. -->
								<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
								<pre
									class="on-dark overflow-x-auto rounded-[10px] bg-brand-anthracite px-4 py-3.5 font-mono text-xs leading-[1.65] text-[#e2e8f0] max-sm:[mask-image:linear-gradient(90deg,#000_85%,transparent)] max-sm:px-3 max-sm:py-2.5 max-sm:text-[10.5px] {expired
										? 'opacity-50'
										: ''}"
									aria-label={m.hosts_enroll_command()}
									tabindex="0">{#each lines as line, i (i)}{#each highlightLine(line) as part, j (j)}{#if part.kind !== 'plain'}<span
													class="text-[#fcd34d]">{part.text}</span
												>{:else if i === 0 && j === 0 && variant !== 'compose'}<span
													class="text-[#7dd3fc]">{part.text.slice(0, part.text.indexOf(' -'))}</span
												>{part.text.slice(
													part.text.indexOf(' -')
												)}{:else}{part.text}{/if}{/each}{'\n'}{/each}</pre>
								<div class="absolute top-2.5 right-2.5 max-sm:hidden">
									<CopyButton
										text={command}
										label={m.cloud_s2_copy()}
										class="inline-flex h-7 items-center gap-1.5 rounded-md bg-[#1e2a40] px-2.5 text-xs font-semibold text-[#e2e8f0] hover:bg-[#2a3a58]"
									/>
								</div>
							</div>
							<p class="-mt-1 text-xs text-ink-faint sm:hidden">
								{m.cloud_s2_swipe({ count: lines.length })}
							</p>
							<div class="sm:hidden">
								<CopyButton
									text={command}
									label={m.cloud_s2_copy_long()}
									class="btn btn-primary w-full"
								/>
							</div>
							{#if !expired}
								<div
									class="flex items-center gap-2.5 rounded-[9px] border border-chip-info-line bg-chip-info px-3 py-2.5 text-[13px]"
									role="status"
								>
									<span
										class="size-3.5 shrink-0 animate-spin rounded-full border-2 border-brand-cyan border-t-brand-blue"
										aria-hidden="true"
									></span>
									<span class="min-w-0 flex-1">
										<b>{m.cloud_s2_waiting()}</b>
										<span class="max-sm:hidden">{m.cloud_s2_waiting_text()}</span>
									</span>
									<span class="text-xs text-ink-muted max-lg:hidden">{m.cloud_s2_needs()}</span>
								</div>
							{/if}
						{:else if busy || !hostsLoaded}
							{#if !failure}<Spinner label={m.hosts_enroll_issuing()} />{/if}
						{:else if env && canConnect}
							<div class="flex flex-wrap items-center gap-3">
								<button type="button" class="btn btn-primary" onclick={() => issue()}>
									{m.cloud_s2_show()}
								</button>
								<span class="min-w-0 flex-1 basis-60 text-xs text-ink-muted">
									{m.cloud_s2_show_hint({ name: env.name })}
								</span>
							</div>
						{:else if canConnect}
							<div>
								<a class="btn btn-primary" href="/hosts/new">{m.hosts_add()}</a>
							</div>
						{/if}

						<div
							class="flex items-center gap-2.5 rounded-[10px] border-2 border-dashed border-line-strong bg-[#fafbfd] px-3.5 py-3 max-sm:hidden"
						>
							<Server class="size-[18px] shrink-0 text-ink-faint" aria-hidden="true" />
							<div class="min-w-0 flex-1">
								<p class="flex flex-wrap items-center gap-2 text-[13px] font-bold text-[#344054]">
									{m.cloud_s2_ours_title()}
									<span
										class="rounded-full bg-line-soft px-2 py-0.5 text-[10.5px] font-semibold tracking-wide text-ink-muted uppercase"
									>
										{m.cloud_s2_ours_tag()}
									</span>
								</p>
								<p class="mt-0.5 text-xs text-ink-muted">{m.cloud_s2_ours_text()}</p>
							</div>
							<a
								class="text-[13px] font-semibold whitespace-nowrap text-brand-blue hover:underline"
								href={ws.upgradeUrl}
								target="_blank"
								rel="noopener"
							>
								{m.cloud_s2_ours_link()}
							</a>
						</div>
						<p class="text-xs font-semibold sm:hidden">
							<a class="text-brand-blue" href={ws.upgradeUrl} target="_blank" rel="noopener">
								{m.cloud_s2_ours_title()}
							</a>
							<span
								class="ml-1 rounded-full bg-line-soft px-2 py-0.5 text-[10.5px] tracking-wide text-ink-muted uppercase"
							>
								{m.cloud_s2_ours_tag_short()}
							</span>
						</p>
					</div>
				</li>
			{/if}

			{@render later(3, m.cloud_s3_title(), team, stepTeam)}
			{@render later(4, m.cloud_s4_title(), app, stepApp)}
		</ol>

		<div class="flex w-80 shrink-0 flex-col gap-3.5 max-lg:w-full">
			<section class="card flex flex-col gap-3.5 p-[18px] max-sm:gap-2.5 max-sm:p-3.5">
				<div class="flex items-center justify-between gap-3">
					<div class="flex flex-col gap-0.5">
						<span class="text-xs text-ink-faint max-sm:hidden">{m.cloud_plan_label()}</span>
						<h2 class="font-display text-lg font-bold max-sm:text-[15px]">{planName(ws.plan)}</h2>
					</div>
					<StatusChip tone={STATE_TONE[ws.state]} label={stateLabel(ws.state)} />
				</div>
				<UsageLine label={m.cloud_hosts()} used={ws.usage.ownHosts} limit={ws.limits.stacks} />
				<UsageLine label={m.cloud_users()} used={ws.usage.users} limit={ws.limits.users} />
				<p class="flex justify-between text-[13px] max-sm:hidden">
					<span class="text-ink-muted">{m.cloud_containers()}</span><b>{m.cloud_unlimited()}</b>
				</p>
				<p class="flex justify-between text-[13px] max-sm:hidden">
					<span class="text-ink-muted">{m.cloud_location()}</span><b>{m.cloud_location_de()}</b>
				</p>
				<a
					class="btn btn-secondary btn-sm w-full border-t border-line-soft"
					href={ws.upgradeUrl}
					target="_blank"
					rel="noopener"
				>
					<ExternalLink class="size-3.5" aria-hidden="true" />{m.cloud_plan_manage()}
				</a>
			</section>
			<section class="card flex flex-col gap-2.5 p-[18px] text-[13px] max-sm:hidden">
				<h2 class="font-bold">{m.cloud_tips()}</h2>
				<p class="flex gap-2 leading-normal">
					<ShieldCheck class="mt-0.5 size-[15px] shrink-0 text-brand-blue" aria-hidden="true" />
					{m.cloud_tip_data()}
				</p>
				<p class="flex gap-2 leading-normal">
					<Link2 class="mt-0.5 size-[15px] shrink-0 text-brand-blue" aria-hidden="true" />
					{m.cloud_tip_conn()}
				</p>
				<p class="flex gap-2 leading-normal">
					<BookOpen class="mt-0.5 size-[15px] shrink-0 text-brand-blue" aria-hidden="true" />
					<a
						class="hover:text-brand-blue hover:underline"
						href={handbookHref('erste-schritte/cloud')}
					>
						{m.cloud_tip_book()}
					</a>
				</p>
			</section>
			<button
				type="button"
				class="text-[13px] font-semibold text-brand-blue sm:hidden"
				onclick={onclose}
			>
				{m.cloud_steps_close()}
			</button>
		</div>
	</div>
</div>
