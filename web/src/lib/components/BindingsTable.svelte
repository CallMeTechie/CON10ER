<script lang="ts">
	import { Bot, Globe, Server, Trash2, User, Users } from '@lucide/svelte';
	import StatusChip from './StatusChip.svelte';
	import type { RoleBinding } from '#lib/api/client.ts';
	import { isExternalSource } from '#lib/idp.ts';
	import { formatDateTime, formatRelative, m, roleLabel } from '#lib/i18n.ts';

	let {
		bindings,
		caption,
		showSubject = true,
		serviceIds = new Set<string>(),
		canManage,
		onremove
	}: {
		bindings: RoleBinding[];
		caption: string;
		showSubject?: boolean;
		/** Ids of service accounts, to tell them apart from people. */
		serviceIds?: Set<string>;
		canManage: boolean;
		onremove: (b: RoleBinding) => void;
	} = $props();
</script>

<table class="data-table {showSubject ? 'min-w-[820px]' : 'min-w-[560px]'}">
	<caption class="sr-only">{caption}</caption>
	<thead>
		<tr>
			{#if showSubject}<th scope="col">{m.binding_col_subject()}</th>{/if}
			<th scope="col">{m.field_role()}</th>
			<th scope="col">{m.binding_col_scope()}</th>
			<th scope="col">{m.binding_col_created()}</th>
			{#if canManage}<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>{/if}
		</tr>
	</thead>
	<tbody>
		{#each bindings as b (b.id)}
			<tr>
				{#if showSubject}
					<td>
						<span class="flex items-center gap-2">
							{#if b.subjectType === 'group'}
								<Users class="size-4 text-ink-faint" aria-hidden="true" />
								<span class="sr-only">{m.binding_subject_group()}</span>
							{:else if serviceIds.has(b.subjectId)}
								<Bot class="size-4 text-ink-faint" aria-hidden="true" />
								<span class="sr-only">{m.binding_subject_service()}</span>
							{:else}
								<User class="size-4 text-ink-faint" aria-hidden="true" />
								<span class="sr-only">{m.binding_subject_user()}</span>
							{/if}
							<span class="font-medium">{b.subjectName}</span>
						</span>
					</td>
				{/if}
				<td>
					{roleLabel(b.role)}
					{#if isExternalSource(b.source)}
						<span class="ml-1"><StatusChip small tone="info" label={m.idp_badge_synced()} /></span>
					{/if}
				</td>
				<td>
					<span class="flex items-center gap-1.5">
						{#if b.environmentId}
							<Server class="size-4 text-ink-faint" aria-hidden="true" />
							{b.environmentName || b.environmentId.slice(0, 8)}
						{:else}
							<Globe class="size-4 text-ink-faint" aria-hidden="true" />
							{m.binding_scope_global()}
						{/if}
					</span>
				</td>
				<td class="whitespace-nowrap text-ink-muted">
					<time datetime={b.createdAt} title={formatDateTime(b.createdAt)}>
						{formatRelative(b.createdAt)}
					</time>
					{#if b.createdBy}<span class="block text-xs">
							{m.token_by({ name: b.createdBy })}
						</span>{/if}
				</td>
				{#if canManage}
					<td class="text-right">
						<button
							type="button"
							class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
							aria-label={m.binding_remove_label({
								role: roleLabel(b.role),
								subject: b.subjectName
							})}
							onclick={() => onremove(b)}
						>
							<Trash2 class="size-4" aria-hidden="true" />
						</button>
					</td>
				{/if}
			</tr>
		{:else}
			<tr>
				<td colspan="5" class="py-8 text-center text-ink-muted">{m.binding_empty()}</td>
			</tr>
		{/each}
	</tbody>
</table>
