<script lang="ts">
	import { KeyRound, Trash2, Webhook } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import CopyButton from './CopyButton.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import StatusChip from './StatusChip.svelte';
	import Tabs, { tabIds, type TabItem } from './Tabs.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		GENERIC_SIGNATURE_HEADER,
		GENERIC_TIMESTAMP_HEADER,
		genericWebhookExample,
		type StackGit
	} from '#lib/git.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		stackId,
		git,
		canManage,
		onchanged
	}: {
		stackId: string;
		git: StackGit;
		canManage: boolean;
		onchanged: () => void;
	} = $props();

	let busy = $state(false);
	let rotateConfirmOpen = $state(false);
	let deleteOpen = $state(false);

	// The secret is only known right after creating it.
	let secretOpen = $state(false);
	let secret = $state('');
	let secretUrl = $state('');

	const providers: TabItem[] = $derived([
		{ id: 'github', label: 'GitHub' },
		{ id: 'gitea', label: 'Gitea / Forgejo' },
		{ id: 'gitlab', label: 'GitLab' },
		{ id: 'generic', label: m.git_webhook_provider_generic() }
	]);
	let provider = $state('github');
	let setupProvider = $state('github');
	const setupIds = $derived(tabIds('wh-setup', setupProvider));
	const secretIds = $derived(tabIds('wh', provider));

	const url = $derived(secretUrl || git.webhookUrl);
	const localUrl = $derived(/^https?:\/\/(localhost|127\.|\[::1\])/.test(git.webhookUrl));

	async function rotate() {
		rotateConfirmOpen = false;
		busy = true;
		try {
			const res = await call(
				api.POST('/stacks/{stackId}/git/webhook-secret', { params: { path: { stackId } } })
			);
			secret = res.secret;
			secretUrl = res.url;
			provider = 'github';
			secretOpen = true;
			onchanged();
		} catch (err) {
			toasts.error(m.git_webhook_rotate_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function remove() {
		busy = true;
		try {
			await call(
				api.DELETE('/stacks/{stackId}/git/webhook-secret', { params: { path: { stackId } } })
			);
			deleteOpen = false;
			toasts.success(m.git_webhook_deleted());
			onchanged();
		} catch (err) {
			toasts.error(m.git_webhook_delete_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	function closeSecret() {
		secret = '';
		secretUrl = '';
	}
</script>

{#snippet setup(which: string, withSecret: boolean)}
	<div class="flex flex-col gap-2 text-sm">
		{#if which === 'github'}
			<ol class="flex list-decimal flex-col gap-1 pl-5">
				<li>{m.git_webhook_github_1()}</li>
				<li>
					{m.git_webhook_field_url()} <code class="font-mono text-[13px] break-all">{url}</code>
				</li>
				<li>
					{m.git_webhook_field_content_type()} <code class="font-mono">application/json</code>
				</li>
				<li>{withSecret ? m.git_webhook_field_secret_above() : m.git_webhook_field_secret()}</li>
				<li>{m.git_webhook_github_events()}</li>
			</ol>
		{:else if which === 'gitea'}
			<ol class="flex list-decimal flex-col gap-1 pl-5">
				<li>{m.git_webhook_gitea_1()}</li>
				<li>
					{m.git_webhook_field_url()} <code class="font-mono text-[13px] break-all">{url}</code>
				</li>
				<li>{m.git_webhook_gitea_method()}</li>
				<li>{withSecret ? m.git_webhook_field_secret_above() : m.git_webhook_field_secret()}</li>
				<li>{m.git_webhook_gitea_events()}</li>
			</ol>
		{:else if which === 'gitlab'}
			<ol class="flex list-decimal flex-col gap-1 pl-5">
				<li>{m.git_webhook_gitlab_1()}</li>
				<li>
					{m.git_webhook_field_url()} <code class="font-mono text-[13px] break-all">{url}</code>
				</li>
				<li>
					{withSecret ? m.git_webhook_gitlab_token_above() : m.git_webhook_gitlab_token()}
				</li>
				<li>{m.git_webhook_gitlab_events()}</li>
			</ol>
		{:else}
			<p>{m.git_webhook_generic_intro()}</p>
			<ul class="flex list-disc flex-col gap-1 pl-5">
				<li>
					<code class="font-mono text-[13px]">{GENERIC_TIMESTAMP_HEADER}</code>:
					{m.git_webhook_generic_ts()}
				</li>
				<li>
					<code class="font-mono text-[13px]">{GENERIC_SIGNATURE_HEADER}</code>:
					<code class="font-mono text-[13px]">sha256=HMAC-SHA256(secret, "timestamp.body")</code>
				</li>
				<li>{m.git_webhook_generic_delivery()}</li>
			</ul>
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<pre
				tabindex="0"
				aria-label={m.git_webhook_generic_example()}
				class="overflow-x-auto rounded-md bg-line-soft px-3 py-2 font-mono text-[12px] leading-[1.6]">{genericWebhookExample(
					url
				)}</pre>
		{/if}
		<p class="text-xs text-ink-muted">{m.git_webhook_behaviour()}</p>
	</div>
{/snippet}

<section class="card flex flex-col gap-4 p-5" aria-labelledby="git-webhook-heading">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0">
			<h2 id="git-webhook-heading" class="flex items-center gap-2 font-semibold">
				<Webhook class="size-4 text-ink-muted" aria-hidden="true" />{m.git_webhook_title()}
			</h2>
			<p class="mt-1 text-sm text-ink-muted">{m.git_webhook_intro()}</p>
		</div>
		<StatusChip
			tone={git.webhookConfigured ? 'ok' : 'neutral'}
			label={git.webhookConfigured ? m.git_webhook_active() : m.git_webhook_inactive()}
		/>
	</div>

	<div class="flex flex-col gap-1.5">
		<span class="text-sm font-medium" id="git-webhook-url-label">{m.git_webhook_url()}</span>
		<div class="flex flex-wrap items-center gap-2">
			<code
				class="min-w-0 flex-1 rounded-md border border-line bg-line-soft px-3 py-2 font-mono text-[13px] break-all"
				aria-labelledby="git-webhook-url-label"
			>
				{git.webhookUrl}
			</code>
			<CopyButton text={git.webhookUrl} label={m.git_webhook_copy_url()} />
		</div>
		{#if localUrl}
			<p class="text-xs text-warning-ink">{m.git_webhook_local_url()}</p>
		{/if}
	</div>

	{#if canManage}
		<div class="flex flex-wrap gap-2">
			<button
				type="button"
				class="btn btn-secondary"
				disabled={busy}
				onclick={() => (git.webhookConfigured ? (rotateConfirmOpen = true) : rotate())}
			>
				<KeyRound class="size-4" aria-hidden="true" />
				{git.webhookConfigured ? m.git_webhook_rotate() : m.git_webhook_create()}
			</button>
			{#if git.webhookConfigured}
				<button
					type="button"
					class="btn btn-ghost text-danger-ink"
					disabled={busy}
					onclick={() => (deleteOpen = true)}
				>
					<Trash2 class="size-4" aria-hidden="true" />{m.git_webhook_delete()}
				</button>
			{/if}
		</div>
	{/if}

	<details class="rounded-lg border border-line">
		<summary class="cursor-pointer px-4 py-2.5 text-sm font-medium">
			{m.git_webhook_setup_title()}
		</summary>
		<div class="flex flex-col gap-3 border-t border-line px-4 py-3">
			<Tabs
				items={providers}
				bind:value={setupProvider}
				prefix="wh-setup"
				label={m.git_webhook_providers()}
			/>
			<div id={setupIds.panel} role="tabpanel" aria-labelledby={setupIds.tab}>
				{@render setup(setupProvider, false)}
			</div>
		</div>
	</details>
</section>

<ConfirmDialog
	bind:open={rotateConfirmOpen}
	title={m.git_webhook_rotate_title()}
	description={m.git_webhook_rotate_description()}
	confirmLabel={m.git_webhook_rotate()}
	{busy}
	onconfirm={rotate}
/>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.git_webhook_delete_title()}
	description={m.git_webhook_delete_description()}
	confirmLabel={m.git_webhook_delete()}
	danger
	{busy}
	onconfirm={remove}
/>

<Modal bind:open={secretOpen} size="lg" title={m.git_webhook_secret_title()} onclose={closeSecret}>
	<div class="flex flex-col gap-4">
		<Notice kind="warning">{m.git_webhook_secret_once()}</Notice>
		<div class="flex flex-col gap-1.5">
			<span class="text-sm font-medium" id="git-webhook-secret-label">
				{m.git_webhook_secret()}
			</span>
			<div class="flex flex-wrap items-center gap-2">
				<code
					class="min-w-0 flex-1 rounded-md border border-line bg-line-soft px-3 py-2 font-mono text-[13px] break-all"
					aria-labelledby="git-webhook-secret-label"
				>
					{secret}
				</code>
				<CopyButton text={secret} label={m.git_webhook_copy_secret()} />
			</div>
		</div>
		<div class="flex flex-col gap-1.5">
			<span class="text-sm font-medium" id="git-webhook-secret-url-label">
				{m.git_webhook_url()}
			</span>
			<div class="flex flex-wrap items-center gap-2">
				<code
					class="min-w-0 flex-1 rounded-md border border-line bg-line-soft px-3 py-2 font-mono text-[13px] break-all"
					aria-labelledby="git-webhook-secret-url-label"
				>
					{url}
				</code>
				<CopyButton text={url} label={m.git_webhook_copy_url()} />
			</div>
		</div>
		<div class="flex flex-col gap-3">
			<h3 class="text-sm font-semibold">{m.git_webhook_setup_title()}</h3>
			<Tabs items={providers} bind:value={provider} prefix="wh" label={m.git_webhook_providers()} />
			<div id={secretIds.panel} role="tabpanel" aria-labelledby={secretIds.tab}>
				{@render setup(provider, true)}
			</div>
		</div>
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-primary" onclick={() => (secretOpen = false)}>
			{m.git_webhook_secret_done()}
		</button>
	{/snippet}
</Modal>
