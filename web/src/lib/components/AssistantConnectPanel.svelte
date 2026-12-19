<script lang="ts">
	import { KeyRound } from '@lucide/svelte';
	import CopyButton from './CopyButton.svelte';
	import Notice from './Notice.svelte';
	import OAuthClientsPanel from './OAuthClientsPanel.svelte';
	import {
		api,
		call,
		errorMessage,
		type AssistantProgram,
		type AssistantProgramAccess
	} from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let { mcpUrl }: { mcpUrl: string } = $props();

	const canTokens = $derived(session.can('token:manage'));
	const programs: { id: AssistantProgram; label: () => string }[] = [
		{ id: 'claude-code', label: () => 'Claude Code' },
		{ id: 'codex', label: () => 'Codex' },
		{ id: 'cursor', label: () => 'Cursor' },
		{ id: 'other', label: m.asst_prog_other }
	];
	let program = $state<AssistantProgram>('claude-code');
	let busy = $state(false);
	let failure = $state('');
	let created = $state<AssistantProgramAccess | undefined>();
	let reload = $state(0);

	async function createAccess() {
		busy = true;
		failure = '';
		try {
			created = await call(api.POST('/assistant/access', { body: { program } }));
			reload++;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	function snippet(a: AssistantProgramAccess): string {
		const t = a.secret;
		switch (a.program) {
			case 'claude-code':
				return `claude mcp add --transport http con10er ${mcpUrl} --header "Authorization: Bearer ${t}"`;
			case 'codex':
				return `# ~/.codex/config.toml\n[mcp_servers.con10er]\nurl = "${mcpUrl}"\nbearer_token_env_var = "CON10ER_TOKEN"\n\n# ${m.asst_prog_codex_env()}\nexport CON10ER_TOKEN=${t}`;
			case 'cursor':
				return JSON.stringify(
					{ mcpServers: { con10er: { url: mcpUrl, headers: { Authorization: `Bearer ${t}` } } } },
					null,
					2
				);
			default:
				return JSON.stringify(
					{
						mcpServers: {
							con10er: { type: 'http', url: mcpUrl, headers: { Authorization: `Bearer ${t}` } }
						}
					},
					null,
					2
				);
		}
	}
	const where: Record<AssistantProgram, () => string> = {
		'claude-code': m.asst_prog_where_claude_code,
		codex: m.asst_prog_where_codex,
		cursor: m.asst_prog_where_cursor,
		other: m.asst_prog_where_other
	};
</script>

<section class="card flex flex-col gap-5 p-5" aria-labelledby="asst-connect-title">
	<div>
		<h3 id="asst-connect-title" class="font-display text-base font-bold">
			{m.asst_connect_title()}
		</h3>
		<p class="mt-1 text-[13px] text-ink-muted">{m.asst_connect_intro()}</p>
	</div>
	<div
		class="on-dark flex items-center gap-2 rounded-lg bg-brand-anthracite py-1.5 pr-1.5 pl-3 font-mono text-xs text-[#e2e8f0]"
	>
		<span class="min-w-0 flex-1 truncate" data-testid="mcp-url">{mcpUrl}</span>
		<CopyButton
			text={mcpUrl}
			label={m.asst_set_copy()}
			class="btn btn-sm h-7 shrink-0 bg-white/10 px-2 text-xs text-white hover:bg-white/20"
		/>
	</div>

	<div class="grid gap-4 @main-xl:grid-cols-2">
		<div class="flex flex-col gap-2 rounded-xl border border-line p-4" data-testid="asst-claude-ai">
			<h4 class="text-sm font-bold">{m.asst_connect_claude_title()}</h4>
			<ol class="flex list-decimal flex-col gap-1.5 pl-5 text-[13px] leading-[1.55]">
				<li>{m.asst_connect_claude_1()}</li>
				<li>{m.asst_connect_claude_2()}</li>
				<li>{m.asst_connect_claude_3()}</li>
				<li>{m.asst_connect_claude_4()}</li>
			</ol>
			<p class="text-xs text-ink-muted">{m.asst_connect_claude_note()}</p>
		</div>

		<div class="flex flex-col gap-3 rounded-xl border border-line p-4" data-testid="asst-programs">
			<h4 class="text-sm font-bold">{m.asst_prog_title()}</h4>
			{#if !canTokens}
				<p class="text-[13px] text-ink-muted">{m.asst_prog_no_permission()}</p>
			{:else}
				<div class="flex flex-wrap gap-1.5" role="radiogroup" aria-label={m.asst_prog_title()}>
					{#each programs as x (x.id)}
						<button
							type="button"
							role="radio"
							aria-checked={program === x.id}
							class="inline-flex h-8 items-center rounded-full border px-3 text-[13px] {program ===
							x.id
								? 'border-brand-blue bg-[#eaf1fc] font-semibold text-brand-blue'
								: 'border-line bg-card font-medium text-ink hover:border-line-strong'}"
							onclick={() => {
								program = x.id;
								created = undefined;
							}}
						>
							{x.label()}
						</button>
					{/each}
				</div>
				<button
					type="button"
					class="btn btn-primary btn-sm self-start"
					disabled={busy}
					onclick={createAccess}
					data-testid="asst-prog-create"
				>
					<KeyRound class="size-3.5" aria-hidden="true" />{m.asst_prog_create()}
				</button>
				<p class="text-xs text-ink-muted">{m.asst_prog_hint()}</p>
				{#if failure}<Notice kind="error">{failure}</Notice>{/if}
				{#if created && created.program === program}
					<div class="flex flex-col gap-2" data-testid="asst-prog-result">
						<div class="flex items-center justify-between gap-2">
							<p class="text-[13px] font-semibold">{where[created.program]()}</p>
							<CopyButton text={snippet(created)} />
						</div>
						<pre
							class="max-h-64 overflow-auto rounded-lg border border-line bg-page px-3 py-2 font-mono text-[12px] whitespace-pre-wrap">{snippet(
								created
							)}</pre>
						<Notice kind="warning">
							{m.asst_prog_once({ date: formatDateTime(created.expiresAt) })}
						</Notice>
					</div>
				{/if}
			{/if}
		</div>
	</div>

	{#key reload}
		<OAuthClientsPanel {mcpUrl} />
	{/key}
</section>
