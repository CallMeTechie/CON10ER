<script lang="ts">
	import { Sparkles } from '@lucide/svelte';
	import type { AuditEvent } from '#lib/api/client.ts';
	import { formatWhen } from '#lib/dashboard.ts';
	import { m } from '#lib/i18n.ts';

	let { events }: { events: AuditEvent[] } = $props();

	const MARK = '\u0000';

	/** Phrase for an action; `{name}` becomes MARK so the name can be set in bold. */
	function phrase(e: AuditEvent): string | undefined {
		const name = MARK;
		const [kind, ...rest] = e.action.split('.');
		const sub = rest.join('.');
		if (kind === 'stack' || kind === 'container') {
			switch (sub) {
				case 'deploy':
					return m.dash_act_stack_deploy({ name });
				case 'rollback':
					return m.dash_act_stack_rollback({ name });
				case 'down':
					return m.dash_act_stack_down({ name });
				case 'pull':
					return m.dash_act_stack_pull({ name });
				case 'create':
					return m.dash_act_stack_create({ name });
				case 'delete':
					return m.dash_act_stack_delete({ name });
				case 'draft.save':
					return m.dash_act_stack_draft({ name });
				case 'start':
					return m.dash_act_start({ name });
				case 'stop':
					return m.dash_act_stop({ name });
				case 'restart':
					return m.dash_act_restart({ name });
				case 'kill':
					return m.dash_act_kill({ name });
				case 'pause':
					return m.dash_act_pause({ name });
				case 'unpause':
					return m.dash_act_unpause({ name });
				case 'remove':
					return m.dash_act_remove({ name });
			}
			return undefined;
		}
		switch (e.action) {
			case 'auth.login':
				return m.dash_act_login();
			case 'auth.logout':
				return m.dash_act_logout();
			case 'auth.setup':
				return m.dash_act_setup();
			case 'system.start':
				return m.dash_act_system_start();
			case 'git.sync':
				return m.dash_act_git_sync({ name });
			case 'git.deploy':
				return m.dash_act_git_deploy({ name });
			case 'image.pull':
				return m.dash_act_image_pull({ name });
			case 'image.remove':
				return m.dash_act_image_remove({ name });
			case 'job.create':
				return m.dash_act_job_create({ name });
			case 'job.finish':
				return m.dash_act_job_finish({ name });
			case 'schedule.fire':
				return m.dash_act_schedule_fire({ name });
			case 'approval.request':
				return m.dash_act_approval_request({ name });
			case 'approval.approved':
			case 'approval.approve':
				return m.dash_act_approval_approved({ name });
			case 'approval.reject':
				return m.dash_act_approval_reject({ name });
			case 'approval.execute':
				return m.dash_act_approval_execute({ name });
			case 'environment.create':
				return m.dash_act_env_create({ name });
			case 'kubernetes.pod.exec':
				return m.k8s_act_exec({ name });
			case 'kubernetes.workload.restart':
				return m.k8s_act_restart({ name });
			case 'kubernetes.workload.scale':
				return m.k8s_act_scale({ name });
			case 'kubernetes.manifest.apply':
				return m.k8s_act_apply({ name });
			case 'environment.delete':
				return m.dash_act_env_delete({ name });
			case 'backup.restore':
				return m.dash_act_backup_restore({ name });
			case 'user.create':
				return m.dash_act_user_create({ name });
		}
		return undefined;
	}

	interface Row {
		e: AuditEvent;
		before: string;
		name: string;
		after: string;
		/** Unknown actions show the action code. */
		code?: string;
		revision?: number;
	}

	const rows = $derived(
		events.map((e): Row => {
			const p = phrase(e);
			const name = e.resourceName || e.resourceId || '';
			const rev = e.details?.revision;
			const revision = typeof rev === 'number' && e.action.endsWith('.deploy') ? rev : undefined;
			if (!p) return { e, before: '', name, after: '', code: e.action, revision };
			const [before = '', after = ''] = p.split(MARK);
			return { e, before, name: p.includes(MARK) ? name : '', after, revision };
		})
	);

	function actor(e: AuditEvent): string {
		if (e.actorName === 'scheduler') return m.dash_actor_scheduler();
		if (e.actorName === 'system') return m.dash_actor_system();
		if (!e.actorName || e.actorType === 'system')
			return e.actorName ? e.actorName : m.dash_actor_system();
		return e.actorName;
	}

	function outcome(e: AuditEvent): { label: string; cls: string } {
		if (e.outcome === 'failure') return { label: m.dash_outcome_failure(), cls: 'text-danger-ink' };
		if (e.outcome === 'denied') return { label: m.dash_outcome_denied(), cls: 'text-warning-ink' };
		if (e.action === 'approval.request')
			return { label: m.dash_outcome_waiting(), cls: 'text-brand-blue' };
		return { label: m.dash_outcome_success(), cls: 'text-success-ink' };
	}
</script>

{#if events.length === 0}
	<p class="py-2.5 text-sm text-ink-muted">{m.dash_activity_empty()}</p>
{:else}
	<ul>
		{#each rows as r (r.e.id)}
			{@const o = outcome(r.e)}
			<li
				class="grid grid-cols-[64px_minmax(0,1fr)_auto] items-center gap-3 border-b border-line-soft py-2.5 text-sm last:border-b-0 md:grid-cols-[90px_160px_minmax(0,1fr)_120px]"
			>
				<time class="text-ink-muted tabular-nums" datetime={r.e.at}>{formatWhen(r.e.at)}</time>
				<span class="inline-flex min-w-0 items-center gap-1.5 truncate font-semibold">
					{#if r.e.actorType === 'assistant'}<Sparkles
							class="size-3.5 shrink-0 text-brand-blue"
							aria-hidden="true"
						/>{/if}
					<span class="truncate">{actor(r.e)}</span>
				</span>
				<span class="col-span-3 min-w-0 break-words md:col-span-1">
					{#if r.code}
						<span class="font-mono text-[13px]">{r.code}</span>{#if r.name}
							· <b class="font-semibold">{r.name}</b>{/if}
					{:else}
						{r.before}{#if r.name}<b class="font-semibold">{r.name}</b>{/if}{r.after}
					{/if}
					{#if r.revision != null}{' '}{m.dash_act_revision({ rev: r.revision })}{/if}
				</span>
				<span
					class="row-start-1 text-xs font-semibold uppercase {o.cls} col-start-3 md:col-start-auto md:row-start-auto"
				>
					{o.label}
				</span>
			</li>
		{/each}
	</ul>
{/if}
