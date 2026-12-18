<script lang="ts">
	import AppIcon from './AppIcon.svelte';
	import DiffView from '../DiffView.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import { ApiFailure, api, call, errorMessage, type StackOperation } from '#lib/api/client.ts';
	import type { StackApp } from '#lib/apps.ts';
	import { m } from '#lib/i18n.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * The template a stack was installed from (M33): a hint when a new version of the
	 * template is there, with the diff of compose.yaml and .env and "take over" as a new
	 * revision (deployed the normal way, four-eyes rule included).
	 */
	let {
		stackId,
		canUpdate,
		autoOpen = false,
		onstarted,
		onchanged
	}: {
		stackId: string;
		canUpdate: boolean;
		autoOpen?: boolean;
		onstarted: (op: StackOperation) => void;
		onchanged: () => void;
	} = $props();

	let info = $state<StackApp | null | undefined>();
	let open = $state(false);
	let busy = $state(false);
	let failure = $state('');

	async function load() {
		try {
			info = await call(api.GET('/stacks/{stackId}/app', { params: { path: { stackId } } }));
			if (autoOpen && info.update) open = true;
		} catch (err) {
			info = err instanceof ApiFailure && err.status === 404 ? null : undefined;
		}
	}
	$effect(() => {
		void stackId;
		void load();
	});

	async function apply(deploy: boolean) {
		busy = true;
		failure = '';
		try {
			const res = await call(
				api.POST('/stacks/{stackId}/app/update', {
					params: { path: { stackId } },
					body: { deploy }
				})
			);
			open = false;
			if (res.approvalId) toasts.success(m.app_upd_approval());
			else toasts.success(m.app_upd_done({ version: info?.update?.toVersion ?? '' }));
			if (res.operation) onstarted(res.operation);
			onchanged();
			await load();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

{#if info?.update}
	{@const u = info.update}
	<div
		class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-select-line bg-select px-4 py-3 text-sm"
		role="status"
	>
		<span class="flex items-center gap-3">
			<AppIcon text={info.icon.text} color={info.icon.color} logo={info.icon.logoUrl} size="sm" />
			<span>
				<b>{m.app_upd_title({ app: info.appName })}</b>
				{info.appVersion} → {u.toVersion} · {m.app_upd_source({ source: info.sourceName })}
			</span>
		</span>
		<button type="button" class="btn btn-secondary btn-sm" onclick={() => (open = true)}>
			{m.app_upd_show()}
		</button>
	</div>

	<Modal bind:open title={m.app_upd_dialog({ app: info.appName, version: u.toVersion })} size="xl">
		<div class="flex flex-col gap-3">
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			{#if u.problems?.length}
				{#each u.problems as p, i (i)}<Notice kind="error">{p.message}</Notice>{/each}
			{/if}
			{#if u.edited}<Notice kind="warning" title={m.app_upd_edited_title()}>
					{m.app_upd_edited()}
				</Notice>{/if}
			{#if u.newSecrets.length}
				<Notice kind="info">{m.app_upd_secrets({ names: u.newSecrets.join(', ') })}</Notice>
			{/if}
			<DiffView
				before={u.currentCompose}
				after={u.newCompose}
				label="compose.yaml"
				beforeLabel={m.app_upd_current()}
				afterLabel={m.app_upd_new({ version: u.toVersion })}
			/>
			<DiffView
				before={u.currentEnv}
				after={u.newEnv}
				label=".env"
				beforeLabel={m.app_upd_current()}
				afterLabel={m.app_upd_new({ version: u.toVersion })}
			/>
		</div>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			{#if canUpdate}
				<button
					type="button"
					class="btn btn-secondary"
					disabled={busy || !!u.problems?.length}
					onclick={() => apply(false)}
				>
					{m.app_upd_draft()}
				</button>
				<button
					type="button"
					class="btn btn-primary"
					disabled={busy || !!u.problems?.length}
					onclick={() => apply(true)}
				>
					{m.app_upd_apply()}
				</button>
			{/if}
		{/snippet}
	</Modal>
{/if}
