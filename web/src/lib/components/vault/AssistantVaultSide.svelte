<script lang="ts">
	/**
	 * Side of a chat that used the Tresor: the entries used (never values), the rules of
	 * the GitHub tools and that MCP clients get the same tools.
	 */
	import { EyeOff } from '@lucide/svelte';
	import VaultKindIcon from './VaultKindIcon.svelte';
	import { session } from '#lib/session.svelte.ts';
	import { GITHUB_TOOLS, joinNames, type ConversationVaultEntry } from '#lib/vaultai.ts';
	import { m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	let { entries, base = 'main' }: { entries: ConversationVaultEntry[]; base?: string } = $props();

	const canVault = $derived(session.can('vault:read'));
	const github = $derived(entries.find((e) => e.kind === 'git' || e.kind === 'token'));
</script>

<section class="card flex flex-col gap-3 p-[18px]" aria-labelledby="vai-side-title">
	<h2 id="vai-side-title" class="font-display text-base font-bold">{m.vai_side_title()}</h2>
	<ul class="flex flex-col gap-3">
		{#each entries as e (e.id)}
			<li class="flex items-start gap-2.5">
				<VaultKindIcon kind={e.kind} size={28} />
				<div class="flex min-w-0 flex-1 flex-col gap-0.5">
					<div class="flex items-start justify-between gap-2">
						<b class="text-[13px] leading-snug break-words">{e.name}</b>
						<span class="vt-bd {e.aiAccess === 'write' ? 'vt-b-write' : 'vt-b-read'}">
							{e.aiAccess === 'write' ? m.vai_write() : m.vai_read()}
						</span>
					</div>
					<span class="text-xs text-ink-muted">
						{e.aiAccess === 'write'
							? m.vai_used_targets({ count: e.uses, targets: e.targets.join(', ') || '–' })
							: m.vai_used_read_only({ count: e.uses })}
					</span>
				</div>
			</li>
		{/each}
	</ul>
	<div class="vt-dark flex items-center gap-2.5 px-3.5 py-2.5 text-xs text-white">
		<EyeOff class="size-4 flex-none text-brand-cyan" aria-hidden="true" />{m.vai_values_never()}
	</div>
	{#if canVault && entries[0]}
		<a
			href={entries.length === 1
				? `/settings/tenant/tresor/${entries[0].id}`
				: '/settings/tenant/tresor'}
			class="text-[13px] font-semibold text-brand-blue hover:underline"
		>
			{m.vai_open_vault()}
		</a>
	{/if}
</section>

{#if github}
	<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="vai-rules-title">
		<h2 id="vai-rules-title" class="font-display text-base font-bold">{m.vai_rules_title()}</h2>
		<ul class="flex list-disc flex-col gap-1.5 pl-[18px] text-[13px] leading-relaxed">
			<li>
				{m.vai_rule_main_before()} <code class="vt-chip">{base}</code>
				{m.vai_rule_main_after()}
			</li>
			{#if github.targets.length}
				<li>{m.vai_rule_targets({ targets: joinNames(github.targets) })}</li>
			{/if}
			<li>{m.vai_rule_approval()}</li>
			<li>{m.vai_rule_audit()}</li>
		</ul>
		{#if canVault}
			<a
				href="/settings/tenant/tresor/{github.id}"
				class="text-[13px] font-semibold text-brand-blue hover:underline"
			>
				{m.vai_open_usage()}
			</a>
		{/if}
	</section>

	<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="vai-mcp-title">
		<h2 id="vai-mcp-title" class="font-display text-base font-bold">{m.vai_mcp_title()}</h2>
		<p class="text-[13px] leading-normal text-ink-muted">{m.vai_mcp_text()}</p>
		<div class="flex flex-wrap gap-1.5">
			{#each GITHUB_TOOLS as t (t)}<span class="vt-chip">{t}</span>{/each}
		</div>
	</section>
{/if}
