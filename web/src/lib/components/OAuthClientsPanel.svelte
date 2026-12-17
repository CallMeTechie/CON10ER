<script lang="ts">
	import { Plug, TerminalSquare, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type AssistantProgramToken,
		type OAuthGrant
	} from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let { mcpUrl }: { mcpUrl: string } = $props();

	/** One connected client: an OAuth grant or a program token. */
	type Row = {
		id: string;
		kind: 'oauth' | 'program';
		name: string;
		detail: string;
		logo?: string;
		since: string;
		by?: string;
		lastUsed?: string;
		lastIp?: string;
		until?: string;
		expired: boolean;
	};

	let rows = $state<Row[] | undefined>();
	let failure = $state('');
	let revoking = $state<Row | undefined>();
	let revokeOpen = $state(false);
	let busy = $state(false);
	const canTokens = $derived(session.can('token:manage'));

	const programLabel = (p: AssistantProgramToken['program']) =>
		({
			'claude-code': 'Claude Code',
			codex: 'Codex',
			cursor: 'Cursor',
			other: m.asst_prog_other()
		})[p];

	function fromGrant(g: OAuthGrant): Row {
		return {
			id: g.id,
			kind: 'oauth',
			name: g.client.name,
			detail: `${g.client.host} · ${m.oauth_redirect_to({ host: g.redirectHost })}`,
			logo: g.client.logo,
			since: g.createdAt,
			by: g.approvedBy,
			lastUsed: g.lastUsedAt,
			lastIp: g.lastUsedIp,
			until: g.expiresAt,
			expired: false
		};
	}
	function fromProgram(t: AssistantProgramToken): Row {
		return {
			id: t.tokenId,
			kind: 'program',
			name: programLabel(t.program),
			detail: m.asst_prog_row_detail({ name: t.name }),
			since: t.createdAt,
			lastUsed: t.lastUsedAt,
			until: t.expiresAt,
			expired: t.expired
		};
	}

	async function load() {
		try {
			const [grants, progs] = await Promise.all([
				call(api.GET('/oauth/grants')),
				call(api.GET('/assistant/access'))
			]);
			rows = [...grants.map(fromGrant), ...progs.map(fromProgram)].sort((a, b) =>
				b.since.localeCompare(a.since)
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		if (canTokens) void load();
	});

	function askRevoke(r: Row) {
		revoking = r;
		revokeOpen = true;
	}

	async function confirmRevoke() {
		const r = revoking;
		if (!r) return;
		busy = true;
		try {
			if (r.kind === 'oauth')
				await call(api.DELETE('/oauth/grants/{grantId}', { params: { path: { grantId: r.id } } }));
			else await call(api.DELETE('/api-tokens/{tokenId}', { params: { path: { tokenId: r.id } } }));
			toasts.success(m.oauth_revoked());
			revokeOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.oauth_revoke_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<div class="flex flex-col gap-3" aria-labelledby="oauth-clients-title">
	<div>
		<h4 id="oauth-clients-title" class="text-sm font-bold">{m.oauth_clients_title()}</h4>
		<p class="mt-0.5 text-[13px] text-ink-muted">{m.oauth_clients_intro()}</p>
	</div>
	{#if !canTokens}
		<p class="text-[13px] text-ink-muted">{m.oauth_clients_no_permission()}</p>
	{:else if failure}
		<Notice kind="error">{failure}</Notice>
	{:else if !rows}
		<Spinner label={m.common_loading()} />
	{:else}
		<div class="overflow-x-auto">
			<table class="data-table min-w-[720px]" data-testid="oauth-grants">
				<caption class="sr-only">{m.oauth_clients_title()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.oauth_col_client()}</th>
						<th scope="col">{m.oauth_col_approved()}</th>
						<th scope="col">{m.oauth_col_last_used()}</th>
						<th scope="col">{m.oauth_col_valid()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each rows as r (r.kind + r.id)}
						<tr>
							<td>
								<span class="flex items-center gap-3">
									{#if r.logo}
										<img
											src={r.logo}
											alt=""
											class="size-8 shrink-0 rounded-lg border border-line object-contain p-0.5"
										/>
									{:else}
										<span
											class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-line bg-page"
											aria-hidden="true"
										>
											{#if r.kind === 'oauth'}<Plug
													class="size-4 text-ink-muted"
												/>{:else}<TerminalSquare class="size-4 text-ink-muted" />{/if}
										</span>
									{/if}
									<span class="min-w-0">
										<span class="block font-medium">{r.name}</span>
										<span class="block text-xs text-ink-faint">{r.detail}</span>
									</span>
								</span>
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={r.since} title={formatDateTime(r.since)}>
									{formatRelative(r.since)}
								</time>
								{#if r.by}<span class="block text-xs">{m.oauth_by({ name: r.by })}</span>{/if}
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								{#if r.lastUsed}
									<time datetime={r.lastUsed} title={formatDateTime(r.lastUsed)}>
										{formatRelative(r.lastUsed)}
									</time>
									{#if r.lastIp}<span class="block font-mono text-xs">{r.lastIp}</span>{/if}
								{:else}
									{m.oauth_unused()}
								{/if}
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								{#if r.expired}
									<span class="text-danger-ink">{m.token_expired()}</span>
								{:else if r.until}
									<time datetime={r.until} title={formatDateTime(r.until)}>
										{formatRelative(r.until)}
									</time>
								{/if}
							</td>
							<td class="text-right">
								<button
									type="button"
									class="btn btn-secondary btn-sm"
									aria-label={m.oauth_revoke_label({ name: r.name })}
									onclick={() => askRevoke(r)}
								>
									<Trash2 class="size-3.5" aria-hidden="true" />{m.oauth_revoke()}
								</button>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="5" class="py-6 text-center text-ink-muted">
								{m.oauth_clients_empty({ url: mcpUrl })}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</div>

<ConfirmDialog
	bind:open={revokeOpen}
	title={m.oauth_revoke_title()}
	description={revoking ? m.oauth_revoke_text({ name: revoking.name }) : ''}
	confirmLabel={m.oauth_revoke()}
	danger
	{busy}
	onconfirm={confirmRevoke}
/>
