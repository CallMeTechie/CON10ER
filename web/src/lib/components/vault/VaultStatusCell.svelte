<script lang="ts">
	import { expiryBadge, formatDay, type VaultEntry } from '#lib/vault.ts';
	import { formatRelative, m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	let { entry }: { entry: VaultEntry } = $props();

	/** The value was replaced after the entry was created. */
	const rotated = $derived(
		new Date(entry.valueChangedAt).getTime() - new Date(entry.createdAt).getTime() > 60_000
	);
</script>

{#if entry.status === 'expiring' || entry.status === 'expired'}
	<span class="vt-bd {entry.status === 'expired' ? 'vt-b-err' : 'vt-b-warn'}">
		{expiryBadge(entry.status, entry.daysLeft)}
	</span>
	<div class="mt-1 text-xs text-[#6b7488]">{formatDay(entry.expiresAt)}</div>
{:else if entry.status === 'unused'}
	<span class="vt-st">
		<span class="vt-dot grey"></span>{m.v050_status_unused({ days: entry.unusedDays ?? 0 })}
	</span>
{:else}
	<span class="vt-st"><span class="vt-dot"></span>{m.v050_status_ok()}</span>
	<div class="text-xs text-[#6b7488]">
		{#if entry.expiresAt}
			{m.v050_status_until({ date: formatDay(entry.expiresAt) })}
		{:else if rotated}
			{m.v050_status_changed({ when: formatRelative(entry.valueChangedAt) })}
		{:else}
			{m.v050_status_no_expiry()}
		{/if}
	</div>
{/if}
