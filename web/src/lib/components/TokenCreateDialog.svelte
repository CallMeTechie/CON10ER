<script lang="ts">
	import { tick } from 'svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import PermissionPicker from './PermissionPicker.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type ApiTokenCreated,
		type CreateTokenRequest,
		type PermissionInfo
	} from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		title,
		description,
		create,
		allowed,
		ondone
	}: {
		open?: boolean;
		title: string;
		description?: string;
		create: (body: CreateTokenRequest) => Promise<ApiTokenCreated>;
		/** Only offer these permissions for the restriction (e.g. the own ones). */
		allowed?: string[];
		ondone: () => void;
	} = $props();

	type Expiry = '30' | '90' | '365' | 'never' | 'custom';
	let name = $state('');
	let expiry = $state<Expiry>('90');
	let customDate = $state('');
	let restrict = $state(false);
	let permissions = $state<string[]>([]);
	let catalog = $state<PermissionInfo[] | undefined>();
	let catalogFailure = $state('');
	let busy = $state(false);
	let failure = $state('');
	let created = $state<ApiTokenCreated | undefined>();
	let secretHeading: HTMLHeadingElement | undefined = $state();
	const id = $props.id();

	const offered = $derived((catalog ?? []).filter((p) => !allowed || allowed.includes(p.name)));
	const minDate = new Date(Date.now() + 86_400_000).toISOString().slice(0, 10);

	async function loadCatalog() {
		if (catalog) return;
		try {
			catalog = await call(api.GET('/permissions'));
		} catch (err) {
			catalogFailure = errorMessage(err);
		}
	}

	onOpen(
		() => open,
		() => {
			name = '';
			expiry = '90';
			customDate = '';
			restrict = false;
			permissions = [];
			failure = '';
			created = undefined;
			void loadCatalog();
		}
	);

	function expiresAt(): string | undefined {
		if (expiry === 'never') return undefined;
		if (expiry === 'custom') {
			if (!customDate) return undefined;
			const d = new Date(`${customDate}T23:59:59`);
			return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
		}
		return new Date(Date.now() + Number(expiry) * 86_400_000).toISOString();
	}

	const invalid = $derived(
		!name.trim() || (expiry === 'custom' && !customDate) || (restrict && permissions.length === 0)
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (invalid) return;
		busy = true;
		failure = '';
		try {
			created = await create({
				name: name.trim(),
				expiresAt: expiresAt(),
				permissions: restrict ? permissions : undefined
			});
			toasts.success(m.token_created({ name: created.token.name }));
			ondone();
			await tick();
			secretHeading?.focus();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open {title} description={created ? undefined : description} size="lg">
	{#if created}
		<div class="flex flex-col gap-4">
			<h3 bind:this={secretHeading} tabindex="-1" class="font-semibold">
				{m.token_secret_heading({ name: created.token.name })}
			</h3>
			<Notice kind="warning" title={m.token_secret_once_title()}>{m.token_secret_once()}</Notice>
			<code
				class="rounded-md border border-line bg-page px-3 py-2.5 font-mono text-[13px] break-all select-all"
				aria-label={m.token_secret_label()}
			>
				{created.secret}
			</code>
			<div><CopyButton text={created.secret} label={m.token_copy()} /></div>
			<p class="text-xs text-ink-faint">
				{m.token_usage()}
				<code class="font-mono">Authorization: Bearer {created.token.prefix}…</code>
			</p>
		</div>
	{:else}
		<form id="{id}-form" class="flex flex-col gap-5" onsubmit={submit} novalidate>
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<Field
				label={m.token_name()}
				hint={m.token_name_hint()}
				bind:value={name}
				maxlength={64}
				autocomplete="off"
				required
			/>
			<div class="grid gap-4 sm:grid-cols-2">
				<div class="flex flex-col gap-1.5">
					<label for="{id}-expiry" class="text-sm font-medium">{m.token_expiry()}</label>
					<select id="{id}-expiry" class="input" bind:value={expiry}>
						<option value="30">{m.token_expiry_days({ days: 30 })}</option>
						<option value="90">{m.token_expiry_days({ days: 90 })}</option>
						<option value="365">{m.token_expiry_days({ days: 365 })}</option>
						<option value="custom">{m.token_expiry_custom()}</option>
						<option value="never">{m.token_expiry_never()}</option>
					</select>
				</div>
				{#if expiry === 'custom'}
					<div class="flex flex-col gap-1.5">
						<label for="{id}-date" class="text-sm font-medium">{m.token_expiry_date()}</label>
						<input id="{id}-date" type="date" class="input" min={minDate} bind:value={customDate} />
					</div>
				{/if}
			</div>
			{#if expiry === 'never'}<Notice kind="warning">{m.token_expiry_never_warning()}</Notice>{/if}
			<label class="flex items-start gap-3 text-sm">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={restrict} />
				<span>
					<span class="font-medium">{m.token_restrict()}</span>
					<span class="block text-ink-muted">{m.token_restrict_hint()}</span>
				</span>
			</label>
			{#if restrict}
				{#if catalogFailure}
					<Notice kind="error">{catalogFailure}</Notice>
				{:else if !catalog}
					<Spinner label={m.common_loading()} />
				{:else}
					<PermissionPicker
						catalog={offered}
						bind:value={permissions}
						legend={m.token_permissions()}
					/>
				{/if}
			{/if}
		</form>
	{/if}
	{#snippet footer()}
		{#if created}
			<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
				{m.common_done()}
			</button>
		{:else}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			<button type="submit" form="{id}-form" class="btn btn-primary" disabled={busy || invalid}>
				{m.token_create()}
			</button>
		{/if}
	{/snippet}
</Modal>
