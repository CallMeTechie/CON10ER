<script lang="ts">
	import { Sparkles } from '@lucide/svelte';
	import type { AuditEvent } from '#lib/api/client.ts';
	import { formatWhen } from '#lib/dashboard.ts';
	import { m } from '#lib/i18n.ts';
	import { activityKey, activityParts, objectKey, outcomeKind } from '#lib/auditoutcome.ts';
	import { attemptStatus, msg } from '#lib/auditphrases.ts';

	let { events }: { events: AuditEvent[] } = $props();

	const MARK = '\u0000';

	/**
	 * Phrase for an action; `{name}` becomes MARK so the name can be set in bold.
	 * Refused or failed attempts read "wollte … deployen" instead of "hat … deployt".
	 */
	function phrase(e: AuditEvent): string | undefined {
		const ok = outcomeKind(e.outcome) === 'ok';
		const key = activityKey(e.action);
		if (key) return msg(ok ? key : 'rel040_try_' + key, { name: MARK });
		const parts = activityParts(e.action);
		if (!parts) return undefined;
		const obj = msg(objectKey(parts.object), { name: MARK });
		return msg((ok ? 'v041_verb_' : 'v041_try_') + parts.verb, { obj });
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
			const name =
				e.resourceName ||
				(e.personal.resource === 'deleted' ? m.audit_deleted() : '') ||
				e.resourceId ||
				'';
			const rev = e.details?.revision;
			const revision = typeof rev === 'number' && e.action.endsWith('.deploy') ? rev : undefined;
			if (!p) return { e, before: '', name, after: '', code: e.action, revision };
			const [before = '', after = ''] = p.split(MARK);
			return { e, before, name: p.includes(MARK) ? name : '', after, revision };
		})
	);

	function actor(e: AuditEvent): string {
		if (e.personal.actor === 'deleted' && !e.actorName) return m.audit_deleted();
		if (e.actorName === 'scheduler') return m.dash_actor_scheduler();
		if (e.actorName === 'system') return m.dash_actor_system();
		if (!e.actorName || e.actorType === 'system')
			return e.actorName ? e.actorName : m.dash_actor_system();
		return e.actorName;
	}

	function outcome(e: AuditEvent): { label: string; title?: string; cls: string } {
		const st = attemptStatus(e.outcome, e.details?.reason);
		if (st)
			return {
				label: st.status,
				title: st.text,
				cls: st.tone === 'warn' ? 'text-warning-ink' : 'text-danger-ink'
			};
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
					{#if o.title && o.title !== o.label}<span class="text-ink-muted"> – {o.title}</span>{/if}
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
