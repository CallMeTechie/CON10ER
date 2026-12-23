<script lang="ts">
	import { ArrowRight } from '@lucide/svelte';
	import UserAvatar from '#lib/components/UserAvatar.svelte';
	import { api, call, type AuditEvent } from '#lib/api/client.ts';
	import { bytes, fileWhen, shortSum, type Scope } from '#lib/fullbackup.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { scope, title }: { scope: Scope; title?: string } = $props();

	let events = $state<AuditEvent[]>([]);
	const allowed = $derived(session.can('audit:read'));

	$effect(() => {
		if (!allowed) return;
		void call(
			api.GET('/audit', {
				params: {
					query: {
						action: 'fullbackup.',
						limit: 8,
						scope: scope === 'server' ? 'server' : undefined
					}
				}
			})
		)
			.then(
				(p) =>
					(events = p.items.filter(
						(e) =>
							scope === 'server' ||
							(!e.action.startsWith('fullbackup.server.') && detail(e, 'kind') !== 'server')
					))
			)
			.catch(() => (events = []));
	});

	function detail(e: AuditEvent, k: string): unknown {
		return (e.details as Record<string, unknown> | undefined)?.[k];
	}

	/** What happened, in words (no secret values ever reach the audit log). */
	function what(e: AuditEvent): string {
		const size = typeof detail(e, 'size') === 'number' ? bytes(detail(e, 'size') as number) : '';
		const sum = shortSum(detail(e, 'sha256') as string | undefined);
		const name = e.resourceName ?? (e.personal.resource === 'deleted' ? m.audit_deleted() : '');
		const failed = e.outcome !== 'success';
		const parts = (s: string) => [s, size, sum].filter(Boolean).join(' · ');
		switch (e.action) {
			case 'fullbackup.create':
				if (failed) return m.fb_h_create_failed({ error: String(detail(e, 'error') ?? '') });
				return parts(
					detail(e, 'kind') === 'partial'
						? m.fb_h_partial()
						: detail(e, 'withData')
							? m.fb_h_create_data()
							: m.fb_h_create()
				);
			case 'fullbackup.server.create':
				return parts(m.fb_h_server_create());
			case 'fullbackup.tenant.export':
				return parts(m.fb_h_tenant_export({ name }));
			case 'fullbackup.check':
				return failed
					? m.fb_h_check_bad({ detail: String(detail(e, 'detail') ?? '') })
					: parts(m.fb_h_check_ok());
			case 'fullbackup.test_restore':
				return failed
					? m.fb_h_test_denied()
					: m.fb_h_test_ok({ n: Number(detail(e, 'items') ?? 0) });
			case 'fullbackup.import':
				return m.fb_h_import({
					name,
					added: Number(detail(e, 'new') ?? 0),
					replaced: Number(detail(e, 'replaced') ?? 0)
				});
			case 'fullbackup.server.restore':
				return m.fb_h_server_restore({ name });
			case 'fullbackup.undo':
				return m.fb_h_undo();
			case 'fullbackup.download':
				return m.fb_h_download({ name });
			case 'fullbackup.delete':
				return m.fb_h_delete({ name });
			case 'fullbackup.key.setup':
				return m.fb_h_key_setup();
			case 'fullbackup.key.passphrase':
				return failed ? m.fb_h_key_denied() : m.fb_h_key_passphrase();
			case 'fullbackup.key.recovery':
				return m.fb_h_key_recovery();
			case 'fullbackup.schedule.update':
				return m.fb_h_schedule();
			case 'fullbackup.tenant.remind':
				return m.fb_h_remind({ name });
			case 'fullbackup.import.unlock':
				return m.fb_h_unlock_denied();
		}
		return e.action;
	}

	function system(e: AuditEvent) {
		return e.actorType === 'system';
	}
</script>

{#if allowed}
	<section class="card overflow-hidden" aria-labelledby="fb-history-title">
		<div class="flex items-center justify-between gap-3 px-5 pt-4 pb-3">
			<h3 id="fb-history-title" class="font-display text-base font-bold">
				{title ?? m.fb_history()}
			</h3>
			<a
				href={scope === 'server' ? '/settings/server/audit' : '/settings/tenant/audit'}
				class="inline-flex items-center gap-1 text-sm font-semibold text-brand-blue hover:underline"
			>
				{scope === 'server' ? m.fb_history_all() : m.fb_history_all_tenant()}<ArrowRight
					class="size-3.5"
					aria-hidden="true"
				/>
			</a>
		</div>
		<div class="relative overflow-x-auto">
			<table class="w-full min-w-[760px] text-[13px]">
				<caption class="sr-only">{title ?? m.fb_history()}</caption>
				<thead>
					<tr
						class="bg-brand-light text-left text-[11px] tracking-[.06em] text-ink-muted uppercase"
					>
						<th scope="col" class="w-[20%] border-y border-line px-4 py-2.5 font-semibold">
							{m.fb_col_when()}
						</th>
						<th scope="col" class="w-[22%] border-y border-line px-4 py-2.5 font-semibold">
							{m.fb_col_who()}
						</th>
						<th scope="col" class="border-y border-line px-4 py-2.5 font-semibold">
							{m.fb_col_what()}
						</th>
					</tr>
				</thead>
				<tbody>
					{#each events as e (e.id)}
						<tr class="border-b border-line-soft last:border-b-0">
							<td class="px-4 py-3 text-ink-muted">{fileWhen(e.at)}</td>
							<td class="px-4 py-3">
								{#if system(e)}
									{m.fb_system_scheduler()}
								{:else}
									<span class="inline-flex items-center gap-2">
										<UserAvatar
											user={{ id: e.actorId ?? e.actorName, username: e.actorName }}
											size="sm"
										/>
										{e.actorName || m.audit_deleted()}
									</span>
								{/if}
							</td>
							<td
								class="px-4 py-3 {e.outcome !== 'success' ? 'text-danger-ink' : ''}"
								title={e.outcome !== 'success' ? what(e) : undefined}
							>
								<span class="line-clamp-2 break-words">{what(e)}</span>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="3" class="px-4 py-6 text-center text-ink-muted">
								{m.fb_history_empty()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</section>
{/if}
