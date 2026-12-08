<script lang="ts">
	import { Bot, Trash2, User } from '@lucide/svelte';
	import StatusChip from './StatusChip.svelte';
	import type { ApiToken } from '#lib/api/client.ts';
	import { permissionLabel } from '#lib/access.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		tokens,
		caption,
		showOwner = false,
		onrevoke
	}: {
		tokens: ApiToken[];
		caption: string;
		showOwner?: boolean;
		onrevoke: (t: ApiToken) => void;
	} = $props();
</script>

<table class="data-table min-w-[880px]">
	<caption class="sr-only">{caption}</caption>
	<thead>
		<tr>
			<th scope="col">{m.token_col_name()}</th>
			{#if showOwner}<th scope="col">{m.token_col_owner()}</th>{/if}
			<th scope="col">{m.token_col_permissions()}</th>
			<th scope="col">{m.token_col_expires()}</th>
			<th scope="col">{m.token_col_last_used()}</th>
			<th scope="col">{m.token_col_created()}</th>
			<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
		</tr>
	</thead>
	<tbody>
		{#each tokens as t (t.id)}
			<tr>
				<td>
					<span class="font-medium">{t.name}</span>
					<code class="block font-mono text-xs text-ink-faint">{t.prefix}…</code>
				</td>
				{#if showOwner}
					<td>
						<span class="flex items-center gap-1.5">
							{#if t.ownerKind === 'service'}
								<Bot class="size-4 text-ink-faint" aria-hidden="true" />
								<span class="sr-only">{m.token_owner_service()}</span>
							{:else}
								<User class="size-4 text-ink-faint" aria-hidden="true" />
								<span class="sr-only">{m.token_owner_user()}</span>
							{/if}
							{t.ownerName}
						</span>
					</td>
				{/if}
				<td>
					{#if t.permissions.length === 0}
						<span class="text-ink-muted">{m.token_all_permissions()}</span>
					{:else}
						<span
							title={t.permissions.map((p) => `${p} – ${permissionLabel(p)}`).join('\n')}
							class="font-mono text-xs"
						>
							{t.permissions.slice(0, 3).join(', ')}{#if t.permissions.length > 3}
								<span class="font-sans text-ink-faint">
									{m.token_more({ count: t.permissions.length - 3 })}
								</span>{/if}
						</span>
					{/if}
				</td>
				<td class="whitespace-nowrap">
					{#if t.expired}
						<StatusChip small tone="error" label={m.token_expired()} />
					{:else if t.expiresAt}
						<time datetime={t.expiresAt} title={formatDateTime(t.expiresAt)}>
							{formatRelative(t.expiresAt)}
						</time>
					{:else}
						<span class="text-ink-muted">{m.token_never()}</span>
					{/if}
				</td>
				<td class="whitespace-nowrap text-ink-muted">
					{#if t.lastUsedAt}
						<time datetime={t.lastUsedAt} title={formatDateTime(t.lastUsedAt)}>
							{formatRelative(t.lastUsedAt)}
						</time>
						{#if t.lastUsedIp}<span class="block font-mono text-xs">{t.lastUsedIp}</span>{/if}
					{:else}
						{m.users_never()}
					{/if}
				</td>
				<td class="whitespace-nowrap text-ink-muted">
					<time datetime={t.createdAt} title={formatDateTime(t.createdAt)}>
						{formatRelative(t.createdAt)}
					</time>
					{#if t.createdBy}<span class="block text-xs">
							{m.token_by({ name: t.createdBy })}
						</span>{/if}
				</td>
				<td class="text-right">
					<button
						type="button"
						class="btn btn-secondary btn-sm"
						aria-label={m.token_revoke_label({ name: t.name })}
						onclick={() => onrevoke(t)}
					>
						<Trash2 class="size-3.5" aria-hidden="true" />{m.token_revoke()}
					</button>
				</td>
			</tr>
		{:else}
			<tr>
				<td colspan={showOwner ? 7 : 6} class="py-8 text-center text-ink-muted">
					{m.token_empty()}
				</td>
			</tr>
		{/each}
	</tbody>
</table>
