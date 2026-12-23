<script lang="ts">
	import {
		ChevronDown,
		ChevronRight,
		Download,
		Eye,
		EyeOff,
		ListFilter,
		ShieldCheck,
		Webhook
	} from '@lucide/svelte';
	import AuditPersonal from '#lib/components/AuditPersonal.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Tabs, { tabIds } from '#lib/components/Tabs.svelte';
	import TerminalSessions from '#lib/components/TerminalSessions.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		api,
		call,
		errorMessage,
		type AuditEvent,
		type AuditVerification
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import type { Tone } from '#lib/containers.ts';
	import { downloadBlob } from '#lib/download.ts';
	import { meCloud, workspace } from '#lib/cloud.svelte.ts';
	import { formatDateTime, formatNumber, m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';

	/**
	 * 0.6.0: the audit log of the tenant (Einstellungen › Mandant, only its events) or of the
	 * whole server (Einstellungen › Server, every tenant and the server's own events; only
	 * platform administrators).
	 */
	let { scope = 'tenant' }: { scope?: 'tenant' | 'server' } = $props();
	const title = $derived(scope === 'server' ? m.ia06_s_server_audit() : m.ia06_s_tenant_audit());
	const subtitle = $derived(
		scope === 'server' ? m.ia06_server_audit_subtitle() : m.ia06_tenant_audit_subtitle()
	);
	// Platform administrators in the platform view ("Alle Mandanten") read the tenant log of
	// the tenant they work in, the server scope everything.
	const tenantFilter = $derived(
		scope === 'tenant' && isPlatformAdmin() ? meTenant()?.activeId || undefined : undefined
	);
	const tenantNames = $derived(
		new Map((meTenant()?.tenants ?? []).map((t) => [t.id, t.name] as const))
	);

	useBreadcrumbs(() => [{ label: title }]);

	// Names, addresses and browsers arrive partly hidden; whoever holds audit:reveal
	// can fetch them in full. Not in a borrowed view.
	const canReveal = $derived(session.can('audit:reveal') && !session.me?.view);

	const wantedTab = page.url.searchParams.get('tab');
	let tab = $state(wantedTab === 'sessions' || wantedTab === 'personal' ? wantedTab : 'events');
	const tabItems = $derived([
		{ id: 'events', label: m.audit_tab_events() },
		{ id: 'sessions', label: m.audit_tab_sessions() },
		...(canReveal ? [{ id: 'personal', label: m.audit_tab_personal() }] : [])
	]);

	function onTab(id: string) {
		hideAll();
		const url = new URL(page.url.href);
		if (id === 'events') url.searchParams.delete('tab');
		else url.searchParams.set('tab', id);
		void goto(url, { replace: true, shallow: true });
	}

	const PAGE_SIZE = 100;

	let items = $state<AuditEvent[] | undefined>();
	let nextBefore = $state<number | undefined>();
	let failure = $state('');
	let loadingMore = $state(false);
	// ?action= preselects a filter (e.g. "vault." from the Tresor).
	const initialAction = page.url.searchParams.get('action') ?? '';
	let actionFilter = $state(initialAction);
	// ?actor= preselects a person, e.g. "Hersteller-Support (Marc Backes)" from Fernsupport.
	const initialActor = page.url.searchParams.get('actor') ?? '';
	let actorFilter = $state(initialActor);
	let applied = $state({ action: initialAction, actor: initialActor, actorId: '' });
	let expanded = $state<Set<number>>(new Set());
	let verifying = $state(false);
	let verification = $state<AuditVerification | undefined>();
	let verifyFailure = $state('');

	async function fetchPage(before?: number) {
		return call(
			api.GET('/audit', {
				params: {
					query: {
						limit: PAGE_SIZE,
						before,
						action: applied.action || undefined,
						actor: applied.actor || undefined,
						actorId: applied.actorId || undefined,
						tenantId: tenantFilter,
						scope: scope === 'server' ? 'server' : undefined
					}
				}
			})
		);
	}

	async function reload() {
		items = undefined;
		failure = '';
		expanded = new Set();
		hideAll();
		try {
			const page = await fetchPage();
			items = page.items;
			nextBefore = page.nextBefore;
		} catch (err) {
			failure = errorMessage(err);
			items = [];
		}
	}

	async function more() {
		if (nextBefore == null) return;
		loadingMore = true;
		try {
			const page = await fetchPage(nextBefore);
			items = [...(items ?? []), ...page.items];
			nextBefore = page.nextBefore;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			loadingMore = false;
		}
	}

	$effect(() => {
		void applied;
		if (tab === 'events') void reload();
	});

	function applyFilters(e: SubmitEvent) {
		e.preventDefault();
		applied = { action: actionFilter.trim(), actor: actorFilter.trim(), actorId: '' };
	}

	function resetFilters() {
		actionFilter = '';
		actorFilter = '';
		applied = { action: '', actor: '', actorId: '' };
	}

	/** Only the entries of the account behind an entry; works with hidden names, too. */
	function onlyActor(e: AuditEvent) {
		actorFilter = '';
		applied = { action: applied.action, actor: '', actorId: e.actorId ?? '' };
	}

	// Revealed entries live only here: leaving the page, another tab or a new list hides them.
	let revealed = $state<Record<number, AuditEvent>>({});
	let revealing = $state<number | 'all' | undefined>();
	const shownItems = $derived(items?.map((e) => revealed[e.seq] ?? e));
	const hidden = (e: AuditEvent) =>
		e.personal.actor === 'masked' || e.personal.resource === 'masked';
	const revealable = $derived((items ?? []).filter(hidden));
	const allRevealed = $derived(
		revealable.length > 0 && revealable.every((e) => revealed[e.seq] !== undefined)
	);

	function hideAll() {
		revealed = {};
	}

	async function fetchRevealed(seqs: number[]) {
		const of = items;
		const found: Record<number, AuditEvent> = {};
		// The server shows at most 500 entries per call.
		for (let i = 0; i < seqs.length; i += 500) {
			const res = await call(
				api.POST('/audit/reveal', { body: { seqs: seqs.slice(i, i + 500), scope } })
			);
			for (const e of res.items) found[e.seq] = e;
		}
		if (of === items) revealed = { ...revealed, ...found };
	}

	async function toggleReveal(e: AuditEvent) {
		if (revealed[e.seq]) {
			const { [e.seq]: _, ...rest } = revealed;
			revealed = rest;
			return;
		}
		revealing = e.seq;
		try {
			await fetchRevealed([e.seq]);
		} catch (err) {
			toasts.error(m.audit_reveal_failed(), errorMessage(err));
		} finally {
			revealing = undefined;
		}
	}

	async function toggleAll() {
		if (allRevealed) {
			hideAll();
			return;
		}
		revealing = 'all';
		try {
			await fetchRevealed(revealable.filter((e) => !revealed[e.seq]).map((e) => e.seq));
		} catch (err) {
			toasts.error(m.audit_reveal_failed(), errorMessage(err));
		} finally {
			revealing = undefined;
		}
	}

	function toggle(seq: number) {
		const next = new Set(expanded);
		if (next.has(seq)) next.delete(seq);
		else next.add(seq);
		expanded = next;
	}

	async function verify() {
		verifying = true;
		verifyFailure = '';
		verification = undefined;
		try {
			verification = await call(api.GET('/audit/verify'));
		} catch (err) {
			verifyFailure = errorMessage(err);
		} finally {
			verifying = false;
		}
	}

	// Export as CSV (0.11.0): the log of the active tenant with the action filter. In CON10ER
	// Cloud it is part of the plan.
	let exporting = $state(false);
	$effect(() => {
		if (scope === 'tenant' && meCloud()) void workspace.refresh().catch(() => undefined);
	});
	const exportInPlan = $derived(!meCloud() || !!workspace.value?.features.auditExport);
	const canExport = $derived(scope === 'tenant' && !!meTenant()?.activeId);

	let exportOpen = $state(false);
	let exportFull = $state(false);

	function startExport() {
		if (!canReveal) {
			void exportCsv();
			return;
		}
		exportFull = false;
		exportOpen = true;
	}

	async function exportCsv() {
		exporting = true;
		try {
			const blob = await call(
				api.GET('/audit/export', {
					params: {
						query: {
							action: applied.action || undefined,
							reveal: (canReveal && exportFull) || undefined
						}
					},
					parseAs: 'blob'
				})
			);
			const day = new Date().toISOString().slice(0, 10);
			downloadBlob(`con10er-audit-${day}.csv`, blob as unknown as Blob);
			exportOpen = false;
		} catch (err) {
			toasts.error(m.cloud_audit_export_failed(), errorMessage(err));
		} finally {
			exporting = false;
		}
	}

	const outcome: Record<AuditEvent['outcome'], { tone: Tone; label: () => string }> = {
		success: { tone: 'ok', label: m.audit_outcome_success },
		failure: { tone: 'error', label: m.audit_outcome_failure },
		denied: { tone: 'warn', label: m.audit_outcome_denied }
	};

	function actor(e: AuditEvent): string {
		if (e.personal.actor === 'deleted' && !e.actorName) return m.audit_deleted();
		if (e.actorType === 'system') return e.actorName || m.audit_actor_system();
		if (e.actorType === 'anonymous') return e.actorName || m.audit_actor_anonymous();
		if (e.actorType === 'webhook') return m.git_audit_actor_webhook();
		return e.actorName;
	}

	/** The actor as one line for narrow screens, where the actor column is out of view. */
	function actorLine(e: AuditEvent): string {
		const va = viewAs(e);
		if (va?.kind === 'vendor' && va.operator) return va.operator;
		if (
			(va || e.action.startsWith('viewas.')) &&
			va?.kind !== 'vendor' &&
			scope === 'tenant' &&
			!isPlatformAdmin()
		)
			return m.vb06_audit_operator_support({ name: actor(e) });
		return actor(e);
	}

	// "Ansicht übernehmen" (0.6.0): the operator acted "für" the viewed person or tenant.
	function viewAs(
		e: AuditEvent
	): { for: string; kind: string; mode: string; operator: string } | undefined {
		const v = e.details?.['viewAs'] as Record<string, string> | undefined;
		return v
			? {
					for: v['for'] ?? '',
					kind: v['kind'] ?? '',
					mode: v['mode'] ?? '',
					operator: v['operator'] ?? ''
				}
			: undefined;
	}
	function duration(sec: number): string {
		const min = Math.floor(sec / 60);
		return min > 0 ? m.vb06_duration_min({ min, sec: sec % 60 }) : m.vb06_duration_sec({ sec });
	}
	function viewAsText(e: AuditEvent): string | undefined {
		const d = e.details ?? {};
		const str = (k: string) => (typeof d[k] === 'string' ? (d[k] as string) : '');
		switch (e.action) {
			case 'viewas.start':
				return m.vb06_audit_start({
					target:
						str('kind') === 'user'
							? (e.resourceName ?? m.audit_deleted())
							: `${str('kind') === 'provider' ? m.vb06_role_provider() : m.vb06_role_tenant()} · ${e.resourceName ?? ''}`,
					mode: str('mode') === 'write' ? m.vb06_mode_write() : m.vb06_mode_read(),
					minutes: String(d['minutes'] ?? ''),
					reason: str('reason') || '–'
				});
			case 'viewas.end':
				return m.vb06_audit_end({ duration: duration(Number(d['durationSeconds'] ?? 0)) });
			case 'viewas.page':
				return m.vb06_audit_page({ path: str('path') });
			case 'viewas.tool':
				return m.vb06_audit_tool();
			case 'viewas.blocked':
				return m.vb06_audit_blocked({ request: e.resourceName ?? '' });
			case 'viewas.extend':
				return m.vb06_audit_extend();
		}
		return undefined;
	}

	function resource(e: AuditEvent): string {
		const v = viewAsText(e);
		if (v) return v;
		const name =
			e.resourceName ||
			(e.personal.resource === 'deleted' ? m.audit_deleted() : '') ||
			e.resourceId;
		return name ? `${e.resourceType}: ${name}` : e.resourceType;
	}

	function details(e: AuditEvent): string {
		const extra = {
			id: e.id,
			requestId: e.requestId,
			sourceIp: e.sourceIp,
			userAgent: e.userAgent,
			environmentId: e.environmentId,
			resourceId: e.resourceId,
			details: e.details
		};
		return JSON.stringify(extra, null, 2);
	}
</script>

<svelte:window onpagehide={hideAll} />
<svelte:head><title>{title} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader {title} {subtitle}>
		{#snippet actions()}
			{#if tab === 'events' && canExport}
				<button
					type="button"
					class="btn btn-secondary"
					disabled={exporting || !exportInPlan}
					title={exportInPlan ? undefined : m.cloud_audit_export_plan()}
					onclick={startExport}
				>
					<Download class="size-4" aria-hidden="true" />
					{exporting ? m.cloud_audit_exporting() : m.cloud_audit_export()}
				</button>
			{/if}
			{#if tab === 'events'}
				<button type="button" class="btn btn-secondary" disabled={verifying} onclick={verify}>
					<ShieldCheck class="size-4" aria-hidden="true" />
					{verifying ? m.audit_verifying() : m.audit_verify()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<Tabs
		items={tabItems}
		bind:value={tab}
		prefix="audit"
		label={m.audit_sections()}
		onchange={onTab}
	/>

	{#if tab === 'sessions'}
		{@const ids = tabIds('audit', 'sessions')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
			<TerminalSessions />
		</div>
	{:else if tab === 'personal' && canReveal}
		{@const ids = tabIds('audit', 'personal')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="-1"
			class="flex flex-col gap-5"
		>
			<AuditPersonal {scope} />
		</div>
	{:else}
		{@const ids = tabIds('audit', 'events')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="-1"
			class="flex flex-col gap-5"
		>
			{#if verification}
				{#if verification.ok}
					<Notice kind="success" title={m.audit_verify_ok()}>
						{m.audit_verify_checked({ count: formatNumber(verification.checked) })}
						{#if verification.erased}
							{m.audit_verify_erased({ count: formatNumber(verification.erased) })}
						{/if}
						{#if verification.converting}{m.audit_converting()}{/if}
					</Notice>
				{:else}
					<Notice kind="error" title={m.audit_verify_broken()}>
						{#if verification.brokenAtSeq != null}
							{m.audit_verify_broken_at({ seq: verification.brokenAtSeq })}
						{/if}
						{verification.message ?? ''}
						{#if verification.brokenBefore}{m.audit_verify_before()}{/if}
						{m.audit_verify_checked({ count: formatNumber(verification.checked) })}
					</Notice>
				{/if}
			{:else if verifyFailure}
				<Notice kind="error" title={m.audit_verify_failed()}>{verifyFailure}</Notice>
			{/if}

			<form class="flex flex-wrap items-end gap-3" onsubmit={applyFilters}>
				<label class="flex flex-col gap-1.5 text-sm">
					<span class="font-medium">{m.audit_filter_action()}</span>
					<input
						class="input w-56 font-mono"
						placeholder={m.audit_filter_action_placeholder()}
						bind:value={actionFilter}
					/>
				</label>
				<label class="flex flex-col gap-1.5 text-sm">
					<span class="font-medium">{m.audit_filter_actor()}</span>
					<input
						class="input w-56"
						aria-describedby={canReveal ? undefined : 'audit-actor-hint'}
						bind:value={actorFilter}
					/>
				</label>
				<button type="submit" class="btn btn-primary">{m.common_apply_filter()}</button>
				{#if applied.action || applied.actor || applied.actorId}
					<button type="button" class="btn btn-ghost" onclick={resetFilters}>
						{m.common_reset_filter()}
					</button>
				{/if}
				{#if canReveal && revealable.length}
					<button
						type="button"
						class="btn btn-secondary sm:ml-auto"
						aria-pressed={allRevealed}
						disabled={revealing !== undefined}
						data-testid="audit-reveal-all"
						onclick={toggleAll}
					>
						{#if allRevealed}<EyeOff class="size-4" aria-hidden="true" />{:else}<Eye
								class="size-4"
								aria-hidden="true"
							/>{/if}
						{allRevealed ? m.audit_hide_all() : m.audit_reveal_all()}
					</button>
				{/if}
			</form>
			{#if applied.actorId}
				<p class="text-sm text-ink-muted">{m.audit_only_actor_active()}</p>
			{/if}
			<p id="audit-actor-hint" class="-mt-2 text-xs text-ink-muted">
				{canReveal ? m.audit_hidden_hint_reveal() : m.audit_hidden_hint()}
			</p>

			{#if failure}
				<Notice kind="error" title={m.audit_load_failed()}>{failure}</Notice>
			{/if}

			<div class="card relative overflow-x-auto">
				{#if !items}
					<div class="p-6"><Spinner label={m.common_loading()} /></div>
				{:else}
					<table class="data-table min-w-[820px]">
						<caption class="sr-only">{m.audit_table_caption()}</caption>
						<thead>
							<tr>
								<th scope="col" class={canReveal ? 'w-20' : 'w-10'}>
									<span class="sr-only">{m.audit_col_details()}</span>
								</th>
								<th scope="col">{m.audit_col_seq()}</th>
								<th scope="col">{m.audit_col_time()}</th>
								{#if scope === 'server'}
									<th scope="col">{m.ia06_audit_col_tenant()}</th>
								{/if}
								<th scope="col">{m.audit_col_actor()}</th>
								<th scope="col">{m.audit_col_action()}</th>
								<th scope="col">{m.audit_col_resource()}</th>
								<th scope="col">{m.audit_col_outcome()}</th>
							</tr>
						</thead>
						<tbody>
							{#each shownItems ?? [] as e (e.seq)}
								{@const open = expanded.has(e.seq)}
								<tr>
									<td class="whitespace-nowrap">
										<button
											type="button"
											class="btn-ghost inline-grid size-7 place-items-center rounded-md"
											aria-expanded={open}
											aria-controls="audit-{e.seq}"
											aria-label={m.audit_toggle_details({ seq: e.seq })}
											onclick={() => toggle(e.seq)}
										>
											{#if open}
												<ChevronDown class="size-4" aria-hidden="true" />
											{:else}
												<ChevronRight class="size-4" aria-hidden="true" />
											{/if}
										</button>
										{#if canReveal && (revealed[e.seq] || hidden(e))}
											<button
												type="button"
												class="btn-ghost inline-grid size-7 place-items-center rounded-md"
												aria-pressed={!!revealed[e.seq]}
												aria-label={m.audit_reveal_entry({ seq: e.seq })}
												title={revealed[e.seq] ? m.audit_hide() : m.audit_reveal()}
												disabled={revealing !== undefined}
												data-testid="audit-reveal"
												onclick={() => toggleReveal(e)}
											>
												{#if revealed[e.seq]}
													<EyeOff class="size-4" aria-hidden="true" />
												{:else}
													<Eye class="size-4" aria-hidden="true" />
												{/if}
											</button>
										{/if}
									</td>
									<td class="font-mono text-[13px] text-ink-muted tabular-nums">{e.seq}</td>
									<td class="whitespace-nowrap">
										<time datetime={e.at}>{formatDateTime(e.at)}</time>
										<span class="block max-w-44 truncate text-xs text-ink-muted sm:hidden">
											{actorLine(e)}
										</span>
									</td>
									{#if scope === 'server'}
										<td class="whitespace-nowrap text-[13px]">
											{e.tenantId ? (tenantNames.get(e.tenantId) ?? e.tenantId) : '–'}
										</td>
									{/if}
									<td>
										{#if e.actorType === 'webhook'}
											<Webhook
												class="mr-1 inline size-3.5 align-[-2px] text-ink-muted"
												aria-hidden="true"
											/>
										{/if}
										<!-- Fernsupport: the support person by name (0.8.0). -->
										{#if e.personal.actor === 'deleted' && !viewAs(e)}
											<span class="text-ink-muted italic">{actor(e)}</span>
										{:else}
											{actorLine(e)}
										{/if}
										{#if viewAs(e)}
											{@const va = viewAs(e)}
											<span class="block text-xs text-lv-me">
												{va?.kind === 'vendor'
													? m.rs06_audit_remote()
													: va?.kind === 'user'
														? m.vb06_audit_for({ name: va.for })
														: m.vb06_audit_as({
																name:
																	va?.kind === 'provider'
																		? m.vb06_role_provider()
																		: m.vb06_role_tenant()
															})}
											</span>
										{/if}
										{#if e.details?.['importedBy']}
											<span class="block text-xs text-warning-ink" data-testid="audit-imported">
												{m.audit_imported()}
											</span>
										{/if}
										{#if e.actorType === 'assistant' && Array.isArray(e.details?.['approvedBy']) && (e.details['approvedBy'] as unknown[]).length}
											<span class="block text-xs text-ink-muted" data-testid="audit-by-assistant">
												{m.dock_audit_by_assistant({
													users: (e.details['approvedBy'] as unknown[]).join(', ')
												})}
											</span>
										{/if}
										{#if e.details?.['autonomous'] === true && typeof e.details['onBehalfOf'] === 'string'}
											<span class="block text-xs text-ink-muted" data-testid="audit-autonomous">
												{m.asst_auto_audit({ user: e.details['onBehalfOf'] })}
											</span>
										{/if}
										{#if e.sourceIp}<span class="block text-xs text-ink-faint">
												{e.sourceIp}
											</span>{/if}
									</td>
									<td class="font-mono text-[13px]">{e.action}</td>
									<td
										class={viewAsText(e) ? 'max-w-80 text-[13px]' : 'max-w-56 truncate'}
										title={resource(e)}
									>
										{resource(e)}
									</td>
									<td>
										<StatusChip
											small
											tone={outcome[e.outcome].tone}
											label={e.action === 'viewas.blocked' &&
											e.details?.['code'] === 'view_read_only'
												? m.vb06_audit_blocked_ro()
												: outcome[e.outcome].label()}
										/>
									</td>
								</tr>
								{#if open}
									<tr id="audit-{e.seq}">
										<td></td>
										<td colspan={scope === 'server' ? 7 : 6} class="bg-page">
											<pre
												class="overflow-x-auto rounded-md bg-term p-3 font-mono text-xs leading-relaxed text-term-ink">{details(
													e
												)}</pre>
											{#if e.actorId && !applied.actorId}
												<button
													type="button"
													class="btn btn-secondary btn-sm mt-2"
													onclick={() => onlyActor(e)}
												>
													<ListFilter class="size-4" aria-hidden="true" />{m.audit_only_actor()}
												</button>
											{/if}
										</td>
									</tr>
								{/if}
							{:else}
								<tr>
									<td colspan={scope === 'server' ? 8 : 7} class="py-10 text-center text-ink-muted">
										{m.audit_empty()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
					{#if nextBefore != null}
						<div class="flex justify-center border-t border-line p-3">
							<button
								type="button"
								class="btn btn-secondary btn-sm"
								disabled={loadingMore}
								onclick={more}
							>
								{loadingMore ? m.common_loading() : m.audit_load_more()}
							</button>
						</div>
					{/if}
				{/if}
			</div>
		</div>
	{/if}
</div>

<ConfirmDialog
	bind:open={exportOpen}
	title={m.cloud_audit_export()}
	confirmLabel={exporting ? m.cloud_audit_exporting() : m.cloud_audit_export()}
	busy={exporting}
	onconfirm={exportCsv}
>
	<fieldset class="flex flex-col gap-3 text-sm">
		<legend class="sr-only">{m.audit_tab_personal()}</legend>
		<label class="flex items-start gap-2.5">
			<input type="radio" class="mt-0.5 size-4" bind:group={exportFull} value={false} />
			{m.audit_export_masked()}
		</label>
		<label class="flex items-start gap-2.5">
			<input type="radio" class="mt-0.5 size-4" bind:group={exportFull} value={true} />
			{m.audit_export_full()}
		</label>
	</fieldset>
</ConfirmDialog>
