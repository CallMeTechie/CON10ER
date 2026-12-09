<script lang="ts">
	import { FlaskConical } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import {
		api,
		call,
		errorMessage,
		type IdentityProvider,
		type IdentityProviderTestResult
	} from '#lib/api/client.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		provider
	}: {
		open?: boolean;
		provider?: IdentityProvider;
	} = $props();

	const uid = $props.id();

	let username = $state('');
	let password = $state('');
	let busy = $state(false);
	let failure = $state('');
	let result = $state<IdentityProviderTestResult | undefined>();

	$effect(() => {
		if (!open) return;
		untrack(() => {
			username = '';
			password = '';
			failure = '';
			result = undefined;
		});
	});

	async function run(e: SubmitEvent) {
		e.preventDefault();
		if (!provider) return;
		busy = true;
		failure = '';
		result = undefined;
		try {
			result = await call(
				api.POST('/identity-providers/{providerId}/test', {
					params: { path: { providerId: provider.id } },
					body: username.trim() ? { username: username.trim(), password } : {}
				})
			);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
			password = '';
		}
	}
</script>

<Modal bind:open title={m.idp_test_title({ name: provider?.name ?? '' })} size="lg">
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={run}>
		<p class="text-sm text-ink-muted">
			{provider?.kind === 'ldap' ? m.idp_test_intro_ldap() : m.idp_test_intro_oidc()}
		</p>
		{#if provider?.kind === 'ldap'}
			<div class="grid gap-4 sm:grid-cols-2">
				<Field
					label={m.field_username()}
					bind:value={username}
					autocomplete="off"
					spellcheck={false}
				/>
				<Field
					label={m.field_password()}
					bind:value={password}
					type="password"
					autocomplete="off"
				/>
			</div>
		{/if}
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if result}
			<div role="status">
				{#if result.ok}
					<Notice kind="success" title={m.idp_test_ok()}>{result.message ?? ''}</Notice>
				{:else}
					<Notice kind="error" title={m.idp_test_failed()}>{result.error ?? ''}</Notice>
				{/if}
			</div>
			{#if result.identity}
				{@const id = result.identity}
				<dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm">
					<dt class="text-ink-muted">{m.idp_test_external_id()}</dt>
					<dd class="font-mono text-xs break-all">{id.externalId}</dd>
					<dt class="text-ink-muted">{m.field_username()}</dt>
					<dd>{id.username}</dd>
					<dt class="text-ink-muted">{m.idp_test_email()}</dt>
					<dd>{id.email || '–'}</dd>
					<dt class="text-ink-muted">{m.field_display_name()}</dt>
					<dd>{id.name || '–'}</dd>
					<dt class="text-ink-muted">{m.idp_test_groups()}</dt>
					<dd>{id.groups.length ? id.groups.join(', ') : '–'}</dd>
					<dt class="text-ink-muted">{m.idp_test_bindings()}</dt>
					<dd>
						{#if result.bindings?.length}
							{result.bindings
								.map(
									(b) =>
										`${roleLabel(b.role)} (${b.environmentName || b.environmentId || m.binding_scope_global()})`
								)
								.join(', ')}
						{:else}–{/if}
					</dd>
					<dt class="text-ink-muted">{m.idp_test_local_groups()}</dt>
					<dd>{result.groups?.length ? result.groups.join(', ') : '–'}</dd>
				</dl>
			{/if}
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_close()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy}>
			<FlaskConical class="size-4" aria-hidden="true" />
			{busy ? m.idp_test_running() : m.idp_test_run()}
		</button>
	{/snippet}
</Modal>
