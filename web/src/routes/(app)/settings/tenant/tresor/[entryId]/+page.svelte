<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		ArrowLeft,
		Bot,
		Ellipsis,
		EyeOff,
		GitFork,
		GitPullRequest,
		Layers,
		Lock,
		Package,
		RefreshCw,
		ShieldCheck,
		Sparkles,
		TriangleAlert,
		User
	} from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import VaultKindIcon from '#lib/components/vault/VaultKindIcon.svelte';
	import VaultRotateDialog from '#lib/components/vault/VaultRotateDialog.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import {
		aiLabel,
		expiryBadge,
		formatDay,
		kindLabel,
		type VaultEntry,
		type VaultReferences,
		type VaultUsageLine,
		VENDOR_VAULT_KINDS
	} from '#lib/vault.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { formatDateTime, formatRelative, getLocale, m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	const entryId = $derived(page.params.entryId ?? '');
	let entry = $state<VaultEntry | undefined>();
	// Remote support changes only the kinds of VENDOR_VAULT_KINDS (0.8.0).
	const canManage = $derived(
		session.can('vault:manage') &&
			(!session.vendorView || !entry || VENDOR_VAULT_KINDS.includes(entry.kind))
	);
	let refs = $state<VaultReferences | undefined>();
	let usage = $state<VaultUsageLine[] | undefined>();
	let failure = $state('');

	useBreadcrumbs(() => [
		{ label: m.v050_title(), href: '/settings/tenant/tresor' },
		{ label: entry?.name ?? '…' }
	]);

	async function load(id: string) {
		try {
			const path = { params: { path: { entryId: id } } };
			[entry, refs, usage] = await Promise.all([
				call(api.GET('/vault/{entryId}', path)),
				call(api.GET('/vault/{entryId}/references', path)),
				call(
					api.GET('/vault/{entryId}/usage', {
						params: { path: { entryId: id }, query: { limit: 50 } }
					})
				)
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load(entryId);
	});

	let rotateOpen = $state(page.url.searchParams.get('erneuern') === '1');

	// Delete; Git sources lose the reference (second confirmation via force).
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);
	async function remove() {
		if (!entry) return;
		deleteBusy = true;
		try {
			await call(
				api.DELETE('/vault/{entryId}', {
					params: {
						path: { entryId: entry.id },
						query: { force: (refs?.gitSources.length ?? 0) > 0 }
					}
				})
			);
			toasts.success(m.v050_deleted({ name: entry.name }));
			await goto('/settings/tenant/tresor');
		} catch (err) {
			toasts.error(m.v050_delete_failed(), errorMessage(err));
		} finally {
			deleteBusy = false;
			deleteOpen = false;
		}
	}

	let testing = $state(false);
	async function test() {
		if (!entry) return;
		testing = true;
		try {
			const r = await call(
				api.POST('/vault/{entryId}/test', { params: { path: { entryId: entry.id } } })
			);
			if (r.ok) toasts.success(r.message);
			else toasts.error(m.v050_test_failed(), r.message);
			void load(entry.id);
		} catch (err) {
			toasts.error(m.v050_test_failed(), errorMessage(err));
		} finally {
			testing = false;
		}
	}

	const menu = $derived.by((): MenuEntry[] => {
		if (!entry || !canManage) return [];
		const items: MenuEntry[] = [];
		if (entry.kind === 'registry')
			items.push({ label: m.v050_test(), onselect: test, disabled: testing });
		// Nobody deletes a Tresor entry in remote support (0.8.0).
		if (!session.vendorView)
			items.push({ label: m.v050_delete(), danger: true, onselect: () => (deleteOpen = true) });
		return items;
	});

	/** "heute 10:42", "gestern 22:14", "15.12. 09:20". */
	function when(at: string): string {
		const d = new Date(at);
		const tag = getLocale() === 'en' ? 'en-GB' : 'de-DE';
		const time = new Intl.DateTimeFormat(tag, { hour: '2-digit', minute: '2-digit' }).format(d);
		const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
		const diff = Math.round((day(new Date()) - day(d)) / 86400000);
		if (diff === 0) return m.v050_today_at({ time });
		if (diff === 1) return m.v050_yesterday_at({ time });
		return (
			new Intl.DateTimeFormat(tag, { day: '2-digit', month: '2-digit' }).format(d) + ' ' + time
		);
	}

	const actorIcon = { assistant: Sparkles, mcp: Bot, stack: Layers, user: User, system: RefreshCw };
	const actorTone = {
		assistant: 'bg-[#e8f7fd] text-[#0e7490]',
		mcp: 'bg-[#eef2ff] text-[#3730a3]',
		stack: 'bg-[#f1f4f9] text-[#334155]',
		user: 'bg-[#ffedd5] text-[#c2410c]',
		system: 'bg-[#f1f4f9] text-[#334155]'
	};
	const modeLabel = {
		read: m.v050_mode_read,
		write: m.v050_mode_write,
		manage: m.v050_mode_manage
	};
	const modeTone = { read: 'vt-b-read', write: 'vt-b-write', manage: 'vt-b-off' };

	function pollText(s: number): string {
		if (!s) return m.v050_git_on_deploy();
		if (s % 3600 === 0) return m.v050_git_poll_hours({ count: s / 3600 });
		return m.v050_git_poll_min({ count: Math.round(s / 60) });
	}

	/** AI tools that may use the entry: reading without asking, pull requests with approval. */
	const aiRows = $derived.by(() => {
		const tools = refs?.aiTools ?? [];
		const rows: { key: string; write: boolean }[] = [];
		if (tools.some((t) => t.mode === 'read')) rows.push({ key: 'read', write: false });
		if (tools.some((t) => t.mode === 'write')) rows.push({ key: 'write', write: true });
		return rows;
	});
	const usedCount = $derived(
		new Set(refs?.secrets.map((s) => s.stackId)).size +
			(refs?.gitSources.length ?? 0) +
			(refs?.imagePulls ? 1 : 0) +
			aiRows.length
	);
	const secretStacks = $derived([
		...new Map((refs?.secrets ?? []).map((r) => [r.stackId, r])).values()
	]);
	const restartNeeded = $derived((refs?.secrets.length ?? 0) > 0);
</script>

{#if failure}
	<Notice kind="error" title={m.v050_load_failed()}>{failure}</Notice>
{:else if !entry}
	<div class="card p-6"><Spinner label={m.common_loading()} /></div>
{:else}
	<div class="flex flex-col gap-5">
		<a
			href="/settings/tenant/tresor"
			class="flex items-center gap-1.5 self-start text-[13px] font-semibold text-brand-blue"
		>
			<ArrowLeft class="size-[15px]" aria-hidden="true" />{m.v050_back()}
		</a>
		<div class="-mt-2 flex flex-wrap items-start justify-between gap-4">
			<div class="flex items-center gap-3.5">
				<VaultKindIcon kind={entry.kind} size={48} />
				<div class="flex flex-col gap-1.5">
					<h1 class="font-display text-[26px] leading-tight font-bold">{entry.name}</h1>
					<span class="flex flex-wrap items-center gap-2">
						<span class="vt-bd vt-k-{entry.kind}">{kindLabel(entry.kind)}</span>
						<span class="vt-bd vt-b-{entry.aiAccess}">
							{m.v050_ai_prefix({ level: aiLabel(entry.aiAccess) })}
						</span>
						{#if entry.status === 'expiring' || entry.status === 'expired'}
							<span class="vt-bd {entry.status === 'expired' ? 'vt-b-err' : 'vt-b-warn'}">
								{expiryBadge(entry.status, entry.daysLeft)}
							</span>
						{/if}
						{#if entry.aiAccess === 'write' && entry.writeNeedsApproval}
							<span class="flex items-center gap-1 text-xs text-ink-muted">
								<ShieldCheck class="size-[13px]" aria-hidden="true" />{m.v050_write_with_approval()}
							</span>
						{/if}
					</span>
				</div>
			</div>
			{#if canManage}
				<div class="flex gap-2">
					<a
						class="btn btn-neutral h-[38px] font-semibold"
						href="/settings/tenant/tresor/{entry.id}/bearbeiten"
					>
						{m.v050_edit()}
					</a>
					<button
						type="button"
						class="btn btn-primary h-[38px]"
						onclick={() => (rotateOpen = true)}
					>
						<RefreshCw class="size-4" aria-hidden="true" />{m.v050_rotate()}
					</button>
					{#if menu.length}
						<Menu
							label={m.v050_more({ name: entry.name })}
							items={menu}
							triggerClass="btn btn-neutral h-[38px] px-[9px]"
						>
							{#snippet trigger()}<Ellipsis
									class="size-[18px] text-ink-muted"
									aria-hidden="true"
								/>{/snippet}
						</Menu>
					{/if}
				</div>
			{/if}
		</div>

		{#if entry.status === 'expiring' || entry.status === 'expired'}
			<div class="vt-warnbox">
				<TriangleAlert class="mt-0.5 size-4 shrink-0 text-[#b45309]" aria-hidden="true" />
				<span>
					{entry.status === 'expired' ? m.v050_expired_before() : m.v050_expiring_before()}<b>
						{formatDay(entry.expiresAt)}
					</b>{entry.status === 'expired' ? m.v050_expired_after() : m.v050_expiring_after()}
				</span>
			</div>
		{/if}

		<!-- Side by side only with room for the usage log next to the settings column:
		     from a page area of 1224 px (a 1536 px window, or 2000 px next to the dock). -->
		<div class="grid grid-cols-1 items-start gap-4 @main-2xl:grid-cols-[minmax(0,1fr)_360px]">
			<div class="flex flex-col gap-4">
				<section class="card flex flex-col gap-4 p-5">
					<h2 class="font-display text-base font-bold">{m.v050_facts()}</h2>
					<dl class="vt-kv">
						<dt>{m.v050_fact_value()}</dt>
						<dd class="flex flex-wrap items-center gap-2.5">
							<span class="vt-lock">
								<Lock
									class="size-3 text-brand-cyan"
									strokeWidth={2.2}
									aria-hidden="true"
								/>{m.v050_value_set()}
							</span>
							<span class="text-[13px] text-ink-muted">
								{entry.valueChangedBy
									? m.v050_value_changed_by({
											when: formatRelative(entry.valueChangedAt),
											by: entry.valueChangedBy
										})
									: m.v050_value_changed({ when: formatRelative(entry.valueChangedAt) })}
							</span>
						</dd>
						{#if entry.username}
							<dt>{m.v050_fact_user()}</dt>
							<dd class="vt-mono text-[13px]">{entry.username}</dd>
						{/if}
						{#if entry.host}
							<dt>{m.v050_fact_registry()}</dt>
							<dd class="vt-mono text-[13px]">{entry.host}</dd>
						{/if}
						{#if entry.kind === 'git'}
							<dt>{m.v050_form_auth()}</dt>
							<dd>
								{entry.authMode === 'ssh' ? m.v050_form_auth_ssh() : m.v050_form_auth_https()}
							</dd>
						{/if}
						<dt>{m.v050_fact_expires()}</dt>
						<dd>
							{#if entry.expiresAt}
								{formatDay(entry.expiresAt)}
								<span class="text-[#6b7488]">
									· {(entry.daysLeft ?? 0) >= 0
										? m.v050_in_days({ days: entry.daysLeft ?? 0 })
										: m.v050_days_ago({ days: -(entry.daysLeft ?? 0) })}{entry.remindDays
										? ' · ' + m.v050_reminder({ days: entry.remindDays })
										: ''}
								</span>
							{:else}
								<span class="text-ink-muted">{m.v050_status_no_expiry()}</span>
							{/if}
						</dd>
						<dt>{m.v050_col_targets()}</dt>
						<dd>
							{#if entry.targets.length}
								<span class="flex flex-wrap gap-1">
									{#each entry.targets as t (t)}<span class="vt-chip">{t}</span>{/each}
								</span>
							{:else}
								<span class="text-ink-muted">{m.v050_targets_none()}</span>
							{/if}
						</dd>
						{#if entry.description}
							<dt>{m.v050_fact_purpose()}</dt>
							<dd>{entry.description}</dd>
						{/if}
						<dt>{m.v050_col_ai()}</dt>
						<dd>
							{#if entry.aiAccess === 'off'}
								{m.v050_ai_sentence_off()}
							{:else}
								{aiLabel(entry.aiAccess)} ·
								{entry.aiForBuiltin && entry.aiForMcp
									? m.v050_ai_both()
									: entry.aiForBuiltin
										? m.v050_form_builtin()
										: entry.aiForMcp
											? m.v050_form_mcp()
											: m.v050_ai_none()}
								{#if entry.aiAccess === 'write'}
									· {entry.writeNeedsApproval
										? m.v050_ai_needs_approval()
										: m.v050_ai_no_approval()}
								{/if}
							{/if}
						</dd>
						{#if entry.publicKey}
							<dt>{m.v050_fact_public_key()}</dt>
							<dd class="flex flex-col items-start gap-1.5">
								<code class="vt-mono text-[12px] break-all">{entry.fingerprint ?? ''}</code>
								<CopyButton text={entry.publicKey} />
							</dd>
						{/if}
						{#if entry.kind === 'registry' && entry.lastTestAt}
							<dt>{m.v050_fact_test()}</dt>
							<dd class={entry.lastTestOk ? '' : 'text-danger-ink'}>
								{entry.lastTestMessage}
								<span class="text-[#6b7488]">· {formatRelative(entry.lastTestAt)}</span>
							</dd>
						{/if}
						<dt>{m.v050_fact_created()}</dt>
						<dd>
							{formatDay(entry.createdAt)}
							{m.v050_by({ name: entry.createdBy })}
							{#if entry.origin}
								<span class="text-[#6b7488]">
									· {entry.origin === 'git' ? m.v050_origin_git() : m.v050_origin_registry()}
								</span>
							{/if}
						</dd>
					</dl>
				</section>

				<section class="card overflow-hidden">
					<div class="flex items-center justify-between px-5 pt-[18px] pb-3.5">
						<h2 class="font-display text-base font-bold">{m.v050_usage_title()}</h2>
						{#if session.can('audit:read')}
							<a
								href="/settings/tenant/audit?action=vault."
								class="text-[13px] font-semibold text-brand-blue"
							>
								{m.v050_usage_audit()}
							</a>
						{/if}
					</div>
					<div class="overflow-x-auto">
						<table class="vt-table min-w-[560px]">
							<caption class="sr-only">{m.v050_usage_title()}</caption>
							<thead>
								<tr>
									<th scope="col">{m.v050_usage_when()}</th>
									<th scope="col">{m.v050_usage_who()}</th>
									<th scope="col">{m.v050_usage_what()}</th>
									<th scope="col" class="min-w-36">{m.v050_usage_result()}</th>
								</tr>
							</thead>
							<tbody>
								{#each usage ?? [] as u (u.id)}
									{@const Icon = actorIcon[u.actorKind]}
									<tr>
										<td class="whitespace-nowrap text-[#6b7488]" title={formatDateTime(u.at)}>
											{when(u.at)}
										</td>
										<td>
											<span class="flex items-center gap-2">
												<span
													class="vt-kt size-[26px] shrink-0 rounded-full {actorTone[u.actorKind]}"
												>
													<Icon class="size-3.5" aria-hidden="true" />
												</span>
												<span class="flex flex-col">
													<b class="text-[13px] whitespace-nowrap">{u.actorName}</b>
													{#if u.actorDetail}<span class="text-xs text-[#6b7488]">
															{u.actorDetail}
														</span>{/if}
												</span>
											</span>
										</td>
										<td>
											<span class="flex flex-col items-start gap-1.5">
												<span>
													{u.action}{#if u.target && !u.action.includes(u.target)}
														<span class="text-[#6b7488]">{' · ' + u.target}</span>{/if}
												</span>
												<span class="vt-bd {modeTone[u.mode]}">{modeLabel[u.mode]()}</span>
											</span>
										</td>
										<td>
											<span class="flex flex-col gap-1">
												<span class="vt-st">
													<span class="vt-dot {u.outcome === 'ok' ? '' : 'red'}"></span>
													{u.outcome === 'ok'
														? u.mode === 'write'
															? m.vai_outcome_done()
															: m.v050_outcome_ok()
														: u.outcome === 'blocked'
															? m.v050_outcome_blocked()
															: m.v050_outcome_failed()}
												</span>
												{#if u.reason}<span class="text-xs text-[#6b7488]">{u.reason}</span>{/if}
											</span>
										</td>
									</tr>
								{:else}
									<tr>
										<td colspan="4" class="py-8 text-center text-ink-muted">
											{m.v050_usage_empty()}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
					<div class="border-t border-line px-5 py-3 text-xs text-[#6b7488]">
						{m.v050_usage_footer()}
					</div>
				</section>
			</div>

			<aside class="flex flex-col gap-4">
				<section class="card flex flex-col px-5 pt-[18px] pb-2">
					<div class="flex items-center justify-between">
						<h2 class="font-display text-base font-bold">{m.v050_col_used()}</h2>
						<span class="text-xs text-[#6b7488]">{usedCount}</span>
					</div>
					{#if secretStacks.length}
						<div class="vt-section-label mt-3.5 mb-0.5">{m.v050_used_secrets()}</div>
						{#each secretStacks as r (r.stackId)}
							{@const names = refs!.secrets.filter((x) => x.stackId === r.stackId)}
							<div class="flex items-center gap-3 border-t border-line-soft py-3">
								<span class="vt-kt vt-k-neutral size-[30px]">
									<Layers class="size-4" aria-hidden="true" />
								</span>
								<span class="flex grow flex-col gap-1">
									<b class="text-[13px]">{r.stackName}</b>
									<span class="text-xs text-[#6b7488]">
										{m.v050_rotate_secret({
											list: names.map((x) => x.secretName).join(', ')
										})}{names.some((x) => x.needsRestart) ? ' · ' + m.v050_restart_needed() : ''}
									</span>
								</span>
								<a
									href="/stacks/{r.stackId}?tab=secrets"
									class="text-[13px] font-semibold text-brand-blue"
								>
									{m.v050_open()}
								</a>
							</div>
						{/each}
					{/if}
					{#if refs?.gitSources.length}
						<div class="vt-section-label mt-3.5 mb-0.5">{m.v050_used_git()}</div>
						{#each refs.gitSources as g (g.kind + g.id)}
							<div class="flex items-center gap-3 border-t border-line-soft py-3">
								<span class="vt-kt vt-k-neutral size-[30px]">
									{#if g.kind === 'stack'}<Layers
											class="size-4"
											aria-hidden="true"
										/>{:else}<GitFork class="size-4" aria-hidden="true" />{/if}
								</span>
								<span class="flex grow flex-col gap-1">
									<b class="text-[13px]">{g.name}</b>
									<span class="text-xs text-[#6b7488]">
										{g.kind === 'catalog'
											? m.v050_git_catalog()
											: g.autoDeploy
												? m.v050_git_auto({ ref: g.ref || 'main' })
												: pollText(g.pollSeconds)}
									</span>
								</span>
								{#if g.kind === 'stack'}
									<a
										href="/stacks/{g.id}?tab=git"
										class="text-[13px] font-semibold text-brand-blue"
									>
										{m.v050_open()}
									</a>
								{/if}
							</div>
						{/each}
					{/if}
					{#if refs?.imagePulls}
						<div class="vt-section-label mt-3.5 mb-0.5">{m.v050_used_registry()}</div>
						<div class="flex items-center gap-3 border-t border-line-soft py-3">
							<span class="vt-kt vt-k-neutral size-[30px]">
								<Package class="size-4" aria-hidden="true" />
							</span>
							<span class="flex grow flex-col gap-1">
								<b class="text-[13px]">{m.v050_used_pulls_title()}</b>
								<span class="text-xs text-[#6b7488]">
									{[
										entry.usePulls ? m.v050_form_registry_pulls() : '',
										entry.useScans ? m.v050_form_registry_scans() : ''
									]
										.filter(Boolean)
										.join(' · ')}
								</span>
							</span>
						</div>
					{/if}
					{#if aiRows.length}
						<div class="vt-section-label mt-3.5 mb-0.5">{m.vai_used_ai()}</div>
						{#each aiRows as r (r.key)}
							<div class="flex items-center gap-3 border-t border-line-soft py-3">
								<span class="vt-kt vt-k-neutral size-[30px]">
									{#if r.write}<GitPullRequest class="size-4" aria-hidden="true" />{:else}<Sparkles
											class="size-4"
											aria-hidden="true"
										/>{/if}
								</span>
								<span class="flex grow flex-col gap-1">
									<b class="text-[13px]">{r.write ? m.vai_ai_pr() : m.vai_ai_reads()}</b>
									<span class="text-xs text-[#6b7488]">
										{r.write ? m.vai_ai_pr_note() : m.vai_ai_reads_note()}
									</span>
								</span>
								<span class="vt-bd {r.write ? 'vt-b-write' : 'vt-b-read'}">
									{r.write ? m.vai_badge_approval() : m.vai_read()}
								</span>
							</div>
						{/each}
					{/if}
					{#if !usedCount}
						<p class="border-t border-line-soft py-3 text-[13px] text-ink-muted">
							{m.v050_used_none_long()}
						</p>
					{/if}
				</section>
				<section class="card flex flex-col gap-2.5 px-[18px] py-4">
					<b class="flex items-center gap-2 text-[13px]">
						<RefreshCw class="size-[15px] text-brand-blue" aria-hidden="true" />{m.v050_on_rotate()}
					</b>
					<p class="vt-hint">
						{#if restartNeeded}
							{m.v050_on_rotate_restart({ count: secretStacks.length })}
						{:else if refs?.gitSources.length}
							{m.v050_on_rotate_git({ count: refs.gitSources.length })} <b>{m.v050_no_restart()}</b>
						{:else if refs?.imagePulls}
							{m.v050_on_rotate_pulls()} <b>{m.v050_no_restart()}</b>
						{:else}
							{m.v050_on_rotate_nothing()}
						{/if}
						{#if entry.aiAccess !== 'off'}{m.v050_on_rotate_ai()}{/if}
					</p>
				</section>
				<section class="vt-dark flex flex-col gap-2 px-4 py-3.5">
					<b class="flex items-center gap-2 text-white">
						<EyeOff class="size-4 text-brand-cyan" aria-hidden="true" />{m.v050_nobody_title()}
					</b>
					{meCloud() ? m.cloud_v050_nobody_text() : m.v050_nobody_text()}
				</section>
			</aside>
		</div>
	</div>

	{#if canManage}
		<VaultRotateDialog bind:open={rotateOpen} {entry} {refs} ondone={() => load(entry!.id)} />
		<ConfirmDialog
			bind:open={deleteOpen}
			title={m.v050_delete_title({ name: entry.name })}
			description={refs?.gitSources.length
				? refs.gitSources.length === 1
					? m.fx050_delete_git_one()
					: m.v050_delete_git({ count: refs.gitSources.length })
				: m.v050_delete_text()}
			confirmLabel={m.v050_delete()}
			danger
			busy={deleteBusy}
			onconfirm={remove}
		/>
	{/if}
{/if}
