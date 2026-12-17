<script lang="ts">
	import { Eye, KeyRound, Pencil, Plus, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StackExpectedVars from './StackExpectedVars.svelte';
	import { api, call, errorMessage, type StackSecret } from '#lib/api/client.ts';
	import type { StackVariable, VarPlace } from '#lib/stackvars.ts';
	import { SECRET_NAME_RE } from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		stackId,
		canWrite,
		canReveal,
		expected = [],
		onswitchvar,
		onchanged
	}: {
		stackId: string;
		canWrite: boolean;
		canReveal: boolean;
		/** Variables of the Compose file without value whose value belongs in a secret. */
		expected?: StackVariable[];
		/** Move an expected variable to the .env tab. */
		onswitchvar?: (name: string, to: VarPlace) => void;
		/** Secrets changed: the stack's validation may change too. */
		onchanged?: () => void;
	} = $props();

	/** Saves the values filled in the "expected by the Compose file" box. */
	async function saveExpected(values: { name: string; value: string }[]) {
		const saved: string[] = [];
		try {
			for (const { name, value } of values) {
				await call(
					api.PUT('/stacks/{stackId}/secrets/{name}', {
						params: { path: { stackId, name } },
						body: { value }
					})
				);
				saved.push(name);
			}
		} finally {
			if (saved.length) {
				toasts.success(m.v041_secrets_saved({ names: saved.join(', ') }));
				await load();
				onchanged?.();
			}
		}
	}

	const usageExample = 'environment:\n  DB_PASSWORD: ${DB_PASSWORD}';

	let secrets = $state<StackSecret[] | undefined>();
	let failure = $state('');

	async function load() {
		try {
			secrets = await call(api.GET('/stacks/{stackId}/secrets', { params: { path: { stackId } } }));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void stackId;
		void load();
	});

	// Add / replace
	let editOpen = $state(false);
	let editName = $state('');
	let editFixed = $state(false);
	let editValue = $state('');
	let multiline = $state(false);
	let showValue = $state(false);
	let editBusy = $state(false);
	let editFailure = $state('');
	let nameTouched = $state(false);

	const nameError = $derived(
		nameTouched && editName && !SECRET_NAME_RE.test(editName) ? m.secret_name_invalid() : undefined
	);
	const nameExists = $derived(!editFixed && !!secrets?.some((s) => s.name === editName));

	function openEdit(name?: string) {
		editName = name ?? '';
		editFixed = !!name;
		editValue = '';
		multiline = false;
		showValue = false;
		editFailure = '';
		nameTouched = false;
		editOpen = true;
	}

	async function saveSecret(e: SubmitEvent) {
		e.preventDefault();
		nameTouched = true;
		if (!SECRET_NAME_RE.test(editName)) return;
		editBusy = true;
		editFailure = '';
		try {
			await call(
				api.PUT('/stacks/{stackId}/secrets/{name}', {
					params: { path: { stackId, name: editName } },
					body: { value: editValue }
				})
			);
			toasts.success(m.secret_saved({ name: editName }));
			editOpen = false;
			editValue = '';
			await load();
			onchanged?.();
		} catch (err) {
			editFailure = errorMessage(err);
		} finally {
			editBusy = false;
		}
	}

	// Delete
	let deleteTarget = $state('');
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);

	async function confirmDelete() {
		deleteBusy = true;
		try {
			await call(
				api.DELETE('/stacks/{stackId}/secrets/{name}', {
					params: { path: { stackId, name: deleteTarget } }
				})
			);
			toasts.success(m.secret_deleted({ name: deleteTarget }));
			deleteOpen = false;
			await load();
			onchanged?.();
		} catch (err) {
			toasts.error(m.secret_delete_failed({ name: deleteTarget }), errorMessage(err));
		} finally {
			deleteBusy = false;
		}
	}

	// Reveal
	let revealOpen = $state(false);
	let revealName = $state('');
	let revealed = $state<string | undefined>();
	let revealBusy = $state(false);
	let revealFailure = $state('');

	function openReveal(name: string) {
		revealName = name;
		revealed = undefined;
		revealFailure = '';
		revealOpen = true;
	}

	async function reveal() {
		revealBusy = true;
		revealFailure = '';
		try {
			const v = await call(
				api.POST('/stacks/{stackId}/secrets/{name}/reveal', {
					params: { path: { stackId, name: revealName } }
				})
			);
			revealed = v.value;
		} catch (err) {
			revealFailure = errorMessage(err);
		} finally {
			revealBusy = false;
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex flex-wrap items-start justify-between gap-4">
		<div class="max-w-2xl text-sm text-ink-muted">
			<p>{m.secrets_intro()}</p>
			<p class="mt-2">
				{m.secrets_usage_prefix()}
				<code class="rounded bg-line-soft px-1.5 py-0.5 font-mono text-[13px] text-ink">
					{'${NAME}'}
				</code>
			</p>
			<pre
				class="mt-2 inline-block rounded-md bg-line-soft px-3 py-2 font-mono text-[12.5px] text-ink">{usageExample}</pre>
		</div>
		{#if canWrite}
			<button type="button" class="btn btn-primary" onclick={() => openEdit()}>
				<Plus class="size-4" aria-hidden="true" />{m.secret_add()}
			</button>
		{/if}
	</div>

	{#if failure}
		<Notice kind="error" title={m.secrets_load_failed()}>{failure}</Notice>
	{/if}

	<StackExpectedVars
		kind="secret"
		vars={expected}
		{canWrite}
		onswitch={(name, to) => onswitchvar?.(name, to)}
		onsave={saveExpected}
	/>

	<div class="card overflow-x-auto">
		{#if !secrets}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[640px]">
				<caption class="sr-only">{m.secrets_table_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.secrets_col_updated()}</th>
						<th scope="col">{m.secrets_col_updated_by()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each secrets as s (s.name)}
						<tr>
							<td>
								<span class="inline-flex items-center gap-2 font-mono font-semibold">
									<KeyRound class="size-3.5 text-ink-faint" aria-hidden="true" />{s.name}
								</span>
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={s.updatedAt} title={formatDateTime(s.updatedAt)}>
									{formatRelative(s.updatedAt)}
								</time>
							</td>
							<td>{s.updatedBy ?? '–'}</td>
							<td class="text-right whitespace-nowrap">
								<div class="inline-flex flex-wrap justify-end gap-1.5">
									{#if canReveal}
										<button
											type="button"
											class="btn btn-ghost btn-sm"
											onclick={() => openReveal(s.name)}
										>
											<Eye class="size-3.5" aria-hidden="true" />{m.secret_reveal()}
											<span class="sr-only">: {s.name}</span>
										</button>
									{/if}
									{#if canWrite}
										<button
											type="button"
											class="btn btn-ghost btn-sm"
											onclick={() => openEdit(s.name)}
										>
											<Pencil class="size-3.5" aria-hidden="true" />{m.secret_replace()}
											<span class="sr-only">: {s.name}</span>
										</button>
										<button
											type="button"
											class="btn btn-ghost btn-sm text-danger-ink"
											onclick={() => {
												deleteTarget = s.name;
												deleteOpen = true;
											}}
										>
											<Trash2 class="size-3.5" aria-hidden="true" />{m.common_delete()}
											<span class="sr-only">: {s.name}</span>
										</button>
									{/if}
								</div>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="4" class="py-10 text-center text-ink-muted">{m.secrets_empty()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</div>
</div>

<Modal
	bind:open={editOpen}
	title={editFixed ? m.secret_replace_title({ name: editName }) : m.secret_add_title()}
	description={m.secret_dialog_description()}
>
	<form id="secret-form" class="flex flex-col gap-4" onsubmit={saveSecret} novalidate>
		{#if editFailure}<Notice kind="error">{editFailure}</Notice>{/if}
		<Field
			label={m.secret_field_name()}
			hint={nameExists ? m.secret_name_exists() : m.secret_name_rule()}
			error={nameError}
			bind:value={editName}
			readonly={editFixed}
			autocomplete="off"
			autocapitalize="none"
			spellcheck={false}
			maxlength={128}
			required
			oninput={() => (nameTouched = true)}
		/>
		<div class="flex flex-col gap-1.5">
			<label for="secret-value" class="text-sm font-medium">{m.secret_field_value()}</label>
			{#if multiline}
				<textarea
					id="secret-value"
					class="input h-36 resize-y py-2 font-mono text-[13px]"
					autocomplete="off"
					spellcheck="false"
					aria-describedby="secret-value-hint"
					bind:value={editValue}></textarea>
			{:else}
				<input
					id="secret-value"
					class="input font-mono"
					type={showValue ? 'text' : 'password'}
					autocomplete="new-password"
					spellcheck="false"
					aria-describedby="secret-value-hint"
					bind:value={editValue}
				/>
			{/if}
			<p id="secret-value-hint" class="text-xs text-ink-faint">{m.secret_value_hint()}</p>
			<div class="flex flex-wrap gap-x-5 gap-y-2 text-sm">
				{#if !multiline}
					<label class="flex items-center gap-2">
						<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={showValue} />
						{m.secret_show_input()}
					</label>
				{/if}
				<label class="flex items-center gap-2">
					<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={multiline} />
					{m.secret_multiline()}
				</label>
			</div>
		</div>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (editOpen = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="secret-form"
			class="btn btn-primary"
			disabled={editBusy || !editName || !!nameError}
		>
			{nameExists || editFixed ? m.secret_replace() : m.common_save()}
		</button>
	{/snippet}
</Modal>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.secret_delete_title({ name: deleteTarget })}
	description={m.secret_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	busy={deleteBusy}
	onconfirm={confirmDelete}
/>

<Modal
	bind:open={revealOpen}
	title={m.secret_reveal_title({ name: revealName })}
	onclose={() => (revealed = undefined)}
>
	<div class="flex flex-col gap-4">
		<Notice kind="warning">{m.secret_reveal_audited()}</Notice>
		{#if revealFailure}<Notice kind="error">{revealFailure}</Notice>{/if}
		{#if revealed !== undefined}
			<div class="flex flex-col gap-2">
				<span class="text-sm font-medium" id="secret-revealed-label">{m.secret_field_value()}</span>
				<pre
					class="max-h-60 overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[13px] break-all whitespace-pre-wrap"
					aria-labelledby="secret-revealed-label">{revealed || m.secret_empty_value()}</pre>
				<div><CopyButton text={revealed} /></div>
			</div>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (revealOpen = false)}>
			{m.common_close()}
		</button>
		{#if revealed === undefined}
			<button type="button" class="btn btn-primary" disabled={revealBusy} onclick={reveal}>
				<Eye class="size-4" aria-hidden="true" />{m.secret_reveal()}
			</button>
		{/if}
	{/snippet}
</Modal>
