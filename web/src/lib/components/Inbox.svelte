<script lang="ts">
	import { Bell, KeyRound, ShieldAlert, ShieldCheck } from '@lucide/svelte';
	import Spinner from './Spinner.svelte';
	import { api, call } from '#lib/api/client.ts';
	import { approvalHref, approvalSummary, type ApprovalRequest } from '#lib/approvals.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { licenseInfo } from '#lib/license.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { operatorNotice } from '#lib/cloudmessages.ts';
	import { noticeText, type CloudStackNotice } from '#lib/cloud.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { updateHint } from '#lib/sysupdate.svelte.ts';
	import { formatDate, formatRelative, m } from '#lib/i18n.ts';
	import { loadNotices, type UserNotice } from '#lib/viewas.svelte.ts';

	/**
	 * Eingang (0.6.0, replaces the bell): approvals that wait for the user and notices such as
	 * expiring Tresor entries, an available update or firing alerts. The number on the button
	 * is what waits: open approvals plus notices not marked as read.
	 */
	usePolling(() => approvalSummary.refresh(), 20000);

	// Notices for this person from the server (0.6.0): a taken-over view, which the tenant
	// cannot switch off.
	let personal = $state<UserNotice[]>([]);
	usePolling(async () => {
		try {
			personal = await loadNotices();
		} catch {
			// optional
		}
	}, 60_000);
	const clock = (v: unknown) =>
		typeof v === 'string'
			? new Intl.DateTimeFormat(m.vb06_locale(), { timeStyle: 'short' }).format(new Date(v))
			: '';

	const id = $props.id();
	const READ_KEY = 'c10.inbox.read';

	interface Notice {
		key: string;
		title: string;
		meta: string;
		href: string;
		tone: 'warn' | 'danger' | 'info';
	}

	const pending = $derived(approvalSummary.summary?.pendingForMe ?? 0);
	const mine = $derived(approvalSummary.summary?.myPending ?? 0);
	const canSeeApprovals = $derived(
		session.canAny(['assistant:use', 'assistant:manage', 'approval:manage']) ||
			canAnywhere('approval:decide')
	);

	// Notices from the data the shell already loads; the key carries the value, so a notice
	// marked as read comes back when it changes (e.g. one more expiring entry).
	const notices = $derived.by((): Notice[] => {
		const out: Notice[] = [];
		for (const n of personal) {
			if (n.kind === 'remote_support') {
				// Fernsupport: the support connected, changed something or left a note.
				const d = n.data as Record<string, string | undefined>;
				const vendor = d.vendor ?? '';
				out.push({
					key: `remote:${n.id}`,
					title:
						d.event === 'note'
							? m.rs06_notice_note({ vendor, text: d.text ?? '' })
							: d.event === 'change'
								? m.rs06_notice_change({ vendor, what: d.text ?? '' })
								: m.rs06_notice_connect({ vendor }),
					meta: m.rs06_notice_meta({ time: clock(n.createdAt) }),
					href: '/help/remote',
					tone: d.event === 'change' ? 'warn' : 'info'
				});
				continue;
			}
			if (n.kind === 'support_request') {
				// Support-Anfragen (0.6.0): new requests, answers, hand-overs, the vendor's answers.
				const d = n.data as Record<string, string | number | undefined>;
				const number = Number(d.number ?? 0);
				const by = String(d.by ?? '');
				const subject = String(d.subject ?? '');
				const ev = String(d.event ?? '');
				const forMe = d.role === 'requester';
				const titles: Record<string, string> = {
					created: forMe ? m.sr06_n_received({ number }) : m.sr06_n_created({ number, by }),
					reply: forMe ? m.sr06_n_reply({ number, by }) : m.sr06_n_message({ number, by }),
					forwarded: forMe
						? m.sr06_n_forwarded_info({ number, by })
						: m.sr06_n_forwarded({ number, by }),
					returned: m.sr06_n_returned({ number, by }),
					escalated: m.sr06_n_escalated({ number, by }),
					closed: m.sr06_n_closed({ number, by }),
					reopened: m.sr06_n_reopened({ number, by }),
					vendor_reply: m.sr06_n_vendor_reply({ number, by }),
					remote_request: m.sr06_n_remote({ number, by }),
					vendor_failed: m.sr06_n_vendor_failed({ number }),
					vendor_closed: m.sr06_n_vendor_closed({ number })
				};
				out.push({
					key: `support:${n.id}`,
					title: titles[ev] ?? m.sr06_n_message({ number, by }),
					meta: `${subject} · ${clock(n.createdAt)}`,
					href: forMe ? `/help/requests/${number}` : `/help/inbox/${number}`,
					tone: ev === 'remote_request' || ev === 'vendor_failed' ? 'warn' : 'info'
				});
				continue;
			}
			if (n.kind === 'fullbackup') {
				// Komplettsicherung (0.7.0): imports, exports by the operator, failures, reminders.
				const d = n.data as Record<string, string | number | undefined>;
				const ev = String(d.event ?? '');
				const titles: Record<string, string> = {
					imported: m.fb_notice_imported({ by: String(d.by ?? ''), file: String(d.file ?? '') }),
					exported: m.fb_notice_exported({ by: String(d.by ?? '') }),
					failed: m.fb_notice_failed({ error: String(d.error ?? '') }),
					reminder: m.fb_notice_reminder(),
					account_restored: m.fb_notice_account({ tenant: String(d.tenant ?? '') })
				};
				out.push({
					key: `fullbackup:${n.id}`,
					title: titles[ev] ?? m.fb_tab(),
					meta: clock(n.createdAt),
					href:
						ev === 'imported' ? `/backups/import/${String(d.run ?? '')}` : '/backups?tab=complete',
					tone:
						ev === 'failed' ? 'danger' : ev === 'reminder' || ev === 'exported' ? 'warn' : 'info'
				});
				continue;
			}
			if (n.kind === 'cloud') {
				// CON10ER Cloud (0.11.0): the workspace is about to be deleted; for the operator a
				// trial the shop did not follow up.
				const d = n.data as Record<string, string | undefined>;
				if (d.event === 'trial_overdue') {
					out.push({
						key: `cloud:${n.id}`,
						title: m.cloud_n_trial_overdue({ tenant: d.tenant ?? '' }),
						meta: m.cloud_n_trial_meta({ date: formatDate(d.trialEndsAt) }),
						href: SETTINGS.cloud,
						tone: 'warn'
					});
				} else if (d.event === 'delete_7d' || d.event === 'delete_1d') {
					const date = formatDate(d.deleteAt);
					out.push({
						key: `cloud:${n.id}`,
						title:
							d.event === 'delete_1d'
								? m.cloud_n_delete_1d({ date })
								: m.cloud_n_delete_7d({ date }),
						meta: m.cloud_n_delete_meta(),
						href: SETTINGS.tenantBackup,
						tone: 'danger'
					});
				} else if (d.title) {
					// For the operator: no place left, a host nearly full, a customer at a limit …
					const t = operatorNotice(n.data);
					out.push({
						key: `cloud:${n.id}`,
						title: t.title,
						meta: t.text || clock(n.createdAt),
						href: SETTINGS.cloudHosts,
						tone: 'warn'
					});
				} else if (d.event === 'stack_limit') {
					out.push({
						key: `cloud:${n.id}`,
						title: noticeText({ kind: d.kind, stackName: d.stackName ?? '' } as CloudStackNotice),
						meta: clock(n.createdAt),
						href: `/stacks/${d.stackId ?? ''}`,
						tone: 'warn'
					});
				} else if (d.event === 'storage_full') {
					out.push({
						key: `cloud:${n.id}`,
						title: m.cloud_storage_title(),
						meta: clock(n.createdAt),
						href: '/volumes',
						tone: 'warn'
					});
				}
				continue;
			}
			if (n.kind !== 'viewas') continue;
			const d = n.data as Record<string, string | undefined>;
			const own =
				d.kind === 'user' && d.target === (session.user?.displayName || session.user?.username);
			const ended = d.endedAt ? m.vb06_notice_ended({ time: clock(d.endedAt) }) : '';
			out.push({
				key: `viewas:${n.id}:${d.endedAt ? 'e' : 'o'}`,
				title: own
					? m.vb06_notice_own({ time: clock(d.startedAt), operator: d.operator ?? '' })
					: m.vb06_notice_other({
							time: clock(d.startedAt),
							operator: d.operator ?? '',
							target: d.target ?? ''
						}),
				meta: [
					d.mode === 'write' ? m.vb06_notice_write() : m.vb06_notice_read(),
					d.reason ? m.vb06_notice_reason({ reason: d.reason }) : '',
					ended
				]
					.filter(Boolean)
					.join(' · '),
				href: session.can('audit:read') ? '/settings/tenant/audit?action=viewas' : '/',
				tone: 'info'
			});
		}
		const vault = shellData.vaultAttention ?? 0;
		if (vault > 0 && session.can('vault:read'))
			out.push({
				key: `vault:${vault}`,
				title: vault === 1 ? m.fx050_nav_dot_one() : m.v050_nav_dot({ count: vault }),
				meta: m.ia06_inbox_meta_vault(),
				href: SETTINGS.vault,
				tone: 'warn'
			});
		const firing = shellData.firingAlerts ?? 0;
		if (firing > 0)
			out.push({
				key: `alerts:${firing}`,
				title: m.mon_nav_firing({ count: firing }),
				meta: m.ia06_inbox_meta_monitoring(),
				href: '/monitoring/alerts',
				tone: 'danger'
			});
		const critical = shellData.counts.critical ?? 0;
		if (critical > 0)
			out.push({
				key: `critical:${critical}`,
				title: m.shell_critical_badge({ count: critical }),
				meta: m.ia06_inbox_meta_scans(),
				href: '/scans',
				tone: 'danger'
			});
		if (updateHint.available && session.can('system:update')) {
			const v = updateHint.status?.latest?.version ?? '';
			out.push({
				key: `update:${v}`,
				title: m.ia06_inbox_update({ version: v }),
				meta: m.ia06_inbox_meta_server(),
				href: SETTINGS.updates,
				tone: 'info'
			});
		}
		const lic = licenseInfo.summary?.state;
		if (
			(lic === 'grace' || lic === 'expired' || lic === 'invalid') &&
			session.can('settings:manage')
		)
			out.push({
				key: `license:${lic}`,
				title: lic === 'grace' ? m.lic_banner_grace_title() : m.lic_banner_expired_title(),
				meta: m.ia06_inbox_meta_server(),
				href: SETTINGS.license,
				tone: lic === 'grace' ? 'warn' : 'danger'
			});
		if (mine > 0)
			out.push({
				key: `mine:${mine}`,
				title: m.shell_bell_mine({ count: mine }),
				meta: m.ia06_inbox_meta_mine(),
				href: '/approvals?view=mine',
				tone: 'info'
			});
		return out;
	});

	let read = $state<string[]>(loadRead());
	function loadRead(): string[] {
		try {
			return JSON.parse(localStorage.getItem(READ_KEY) ?? '[]') as string[];
		} catch {
			return [];
		}
	}
	const unread = $derived(notices.filter((n) => !read.includes(n.key)));
	const count = $derived(pending + unread.length);

	function markAllRead() {
		read = notices.map((n) => n.key);
		try {
			localStorage.setItem(READ_KEY, JSON.stringify(read));
		} catch {
			// private mode: only for this page
		}
	}

	let button: HTMLButtonElement | undefined = $state();
	let popup: HTMLDivElement | undefined = $state();
	let expanded = $state(false);
	let position = $state('');
	let tab = $state<'approvals' | 'notices'>('approvals');
	let items = $state<ApprovalRequest[] | undefined>();
	let failed = $state(false);

	async function load() {
		failed = false;
		try {
			const list = await call(
				api.GET('/approvals', { params: { query: { status: 'pending', limit: 50 } } })
			);
			items = list.filter((a) => a.canDecide);
		} catch {
			failed = true;
		}
		void approvalSummary.refresh();
	}

	function onBeforeToggle(e: ToggleEvent) {
		if (e.newState !== 'open' || !button) return;
		const r = button.getBoundingClientRect();
		// Below the button, on a phone moved to the right as far as needed.
		const free = window.innerWidth - 8 - Math.min(420, window.innerWidth - 16);
		const right = Math.min(free, Math.max(8, window.innerWidth - r.right));
		position = `inset:auto;top:${r.bottom + 6}px;right:${right}px`;
		// Open on the tab that has something; approvals first.
		tab = pending > 0 || notices.length === 0 ? 'approvals' : 'notices';
		void load();
	}

	function onToggle(e: ToggleEvent) {
		expanded = e.newState === 'open';
		if (expanded) requestAnimationFrame(() => popup?.focus());
		else if (popup?.contains(document.activeElement)) button?.focus();
	}

	function close() {
		popup?.hidePopover();
	}

	$effect(() => {
		if (!expanded) return;
		window.addEventListener('resize', close);
		return () => window.removeEventListener('resize', close);
	});

	const label = $derived(count > 0 ? m.ia06_inbox_label({ count }) : m.ia06_inbox_label_none());
	const dot = {
		warn: 'text-status-warning',
		danger: 'text-status-danger',
		info: 'text-brand-blue'
	};
</script>

<button
	bind:this={button}
	type="button"
	class="inline-flex h-[38px] shrink-0 items-center gap-2 rounded-lg border border-line bg-card px-2.5 text-sm font-semibold text-ink hover:bg-line-soft sm:px-3"
	aria-label={label}
	title={label}
	aria-haspopup="dialog"
	aria-expanded={expanded}
	aria-controls="{id}-inbox"
	popovertarget="{id}-inbox"
	data-testid="inbox"
>
	<Bell class="size-[18px] text-ink-muted" strokeWidth={1.8} aria-hidden="true" />
	<span class="hidden sm:inline">{m.ia06_inbox()}</span>
	{#if count > 0}
		<span
			class="min-w-[18px] rounded-full bg-[#fbbf24] px-1.5 text-center text-[11px] leading-[18px] font-bold text-ink"
			aria-hidden="true"
		>
			{count > 99 ? '99+' : count}
		</span>
	{/if}
</button>

<div
	bind:this={popup}
	id="{id}-inbox"
	popover="auto"
	role="dialog"
	aria-label={m.ia06_inbox()}
	tabindex="-1"
	class="fixed m-0 w-[420px] max-w-[calc(100vw-16px)] rounded-xl border border-line bg-card p-0 text-ink shadow-lg"
	style={position}
	onbeforetoggle={onBeforeToggle}
	ontoggle={onToggle}
>
	<div class="flex items-center justify-between px-4 pt-3 pb-2">
		<h2 class="text-sm font-semibold">{m.ia06_inbox()}</h2>
		{#if unread.length > 0}
			<button type="button" class="text-xs text-ink-faint hover:text-ink" onclick={markAllRead}>
				{m.ia06_inbox_all_read()}
			</button>
		{/if}
	</div>
	<div class="flex gap-1 border-b border-line px-4" role="tablist" aria-label={m.ia06_inbox()}>
		{#each [{ id: 'approvals', label: m.ia06_inbox_tab_approvals(), n: pending }, { id: 'notices', label: m.ia06_inbox_tab_notices(), n: unread.length }] as t (t.id)}
			<button
				type="button"
				role="tab"
				aria-selected={tab === t.id}
				class="-mb-px border-b-2 px-3 py-2 text-sm {tab === t.id
					? 'border-brand-blue font-semibold text-brand-blue'
					: 'border-transparent text-ink-muted hover:text-ink'}"
				onclick={() => (tab = t.id as 'approvals' | 'notices')}
			>
				{t.label}{#if t.n > 0}&nbsp;{t.n}{/if}
			</button>
		{/each}
	</div>
	<div class="max-h-[360px] overflow-y-auto" role="tabpanel">
		{#if tab === 'approvals'}
			{#if failed}
				<p class="px-4 py-4 text-sm text-danger-ink">{m.shell_bell_failed()}</p>
			{:else if !items}
				<div class="grid place-items-center py-6"><Spinner /></div>
			{:else if items.length === 0}
				<p class="px-4 py-4 text-sm text-ink-muted">{m.shell_bell_empty()}</p>
			{:else}
				<ul class="divide-y divide-line-soft">
					{#each items.slice(0, 8) as a (a.id)}
						<li>
							<a
								href={approvalHref(a.id)}
								class="flex items-start gap-3 px-4 py-2.5 hover:bg-line-soft focus:bg-line-soft"
								onclick={close}
							>
								<ShieldCheck
									class="mt-0.5 size-4 shrink-0 {a.level === 'critical'
										? 'text-status-danger'
										: 'text-lv-server'}"
									aria-hidden="true"
								/>
								<span class="flex min-w-0 flex-1 flex-col gap-0.5">
									<span class="truncate text-[13px] font-semibold">{a.title}</span>
									<span class="truncate text-xs text-ink-faint">
										{m.ia06_inbox_approval_meta({
											user: a.requestedBy,
											when: formatRelative(a.createdAt),
											kind:
												a.level === 'critical'
													? m.ia06_inbox_four_eyes()
													: m.ia06_inbox_waits_for_you()
										})}
									</span>
								</span>
							</a>
						</li>
					{/each}
				</ul>
			{/if}
		{:else if notices.length === 0}
			<p class="px-4 py-4 text-sm text-ink-muted">{m.ia06_inbox_no_notices()}</p>
		{:else}
			<ul class="divide-y divide-line-soft">
				{#each notices as n (n.key)}
					{@const unseen = !read.includes(n.key)}
					<li>
						<a
							href={n.href}
							class="flex items-start gap-3 px-4 py-2.5 hover:bg-line-soft focus:bg-line-soft"
							onclick={close}
						>
							{#if n.key.startsWith('vault:')}
								<KeyRound class="mt-0.5 size-4 shrink-0 {dot[n.tone]}" aria-hidden="true" />
							{:else}
								<ShieldAlert class="mt-0.5 size-4 shrink-0 {dot[n.tone]}" aria-hidden="true" />
							{/if}
							<span class="flex min-w-0 flex-1 flex-col gap-0.5">
								<span class="text-[13px] {unseen ? 'font-semibold' : 'font-medium text-ink-muted'}">
									{n.title}
								</span>
								<span class="truncate text-xs text-ink-faint">{n.meta}</span>
							</span>
						</a>
					</li>
				{/each}
			</ul>
		{/if}
	</div>
	<div
		class="flex items-center justify-between rounded-b-xl border-t border-line bg-page px-4 py-2.5 text-[13px]"
	>
		{#if canSeeApprovals}
			<a href="/approvals" class="font-semibold text-brand-blue hover:underline" onclick={close}>
				{m.ia06_inbox_all_approvals()}
			</a>
		{:else}
			<span></span>
		{/if}
		<a href="/" class="font-semibold text-brand-blue hover:underline" onclick={close}>
			{m.ia06_inbox_all_notices()}
		</a>
	</div>
</div>
