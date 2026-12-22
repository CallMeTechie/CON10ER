<script lang="ts">
	import { goto } from '$app/navigation';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import AddressField from './cloud/AddressField.svelte';
	import { planLimit, workspace } from '#lib/cloud.svelte.ts';
	import { CLOUD_ID } from '#lib/cloudenv.ts';
	import { CLOUD_COMPOSE, DEFAULT_COMPOSE, STACK_NAME_RE, stackHref } from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		envId,
		hostName,
		adoptName,
		openTab
	}: {
		open?: boolean;
		envId: string;
		hostName: string;
		/** Name of an unmanaged Compose project to take over. */
		adoptName?: string;
		/** Tab of the stack page to open after creating, e.g. "git". */
		openTab?: string;
	} = $props();

	let name = $state('');
	let compose = $state('');
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);

	const adopt = $derived(!!adoptName);
	/** CON10ER Cloud: with an address, without a host. */
	const cloud = $derived(envId === CLOUD_ID);
	let domain = $state('');
	let addressReady = $state(false);
	let custom = $state(false);
	const nameError = $derived(
		touched && name && !STACK_NAME_RE.test(name) ? m.stack_name_invalid() : undefined
	);

	onOpen(
		() => open,
		() => {
			name = adoptName ?? '';
			compose = cloud ? CLOUD_COMPOSE : DEFAULT_COMPOSE;
			custom = false;
			failure = '';
			touched = false;
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		if (!STACK_NAME_RE.test(name) || !compose.trim()) return;
		busy = true;
		failure = '';
		try {
			const stack = await call(
				api.POST('/environments/{envId}/stacks', {
					params: { path: { envId } },
					body: {
						name,
						compose,
						adopt: adopt || undefined,
						domain: cloud && addressReady && domain ? domain : undefined
					}
				})
			);
			toasts.success(adopt ? m.stack_adopted({ name }) : m.stack_created({ name }));
			open = false;
			if (stack.id) {
				const href = stackHref(stack.id);
				await goto(openTab ? `${href}?tab=${encodeURIComponent(openTab)}` : href);
			}
		} catch (err) {
			if (planLimit.handle(err)) open = false;
			else failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	size="lg"
	title={adopt ? m.stack_adopt_title({ name: adoptName ?? '' }) : m.stack_create_title()}
	description={adopt
		? m.stack_adopt_description({ host: hostName })
		: cloud
			? m.cloud_create_text()
			: m.stack_create_description({ host: hostName })}
>
	<form id="create-stack-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field
			label={m.stack_field_name()}
			hint={m.stack_name_rule()}
			error={nameError}
			bind:value={name}
			readonly={adopt}
			autocomplete="off"
			autocapitalize="none"
			spellcheck={false}
			maxlength={63}
			required
			oninput={() => (touched = true)}
		/>
		{#if cloud && name}
			<AddressField
				suggestion={name}
				suffix={workspace.value?.addressSuffix}
				bind:domain
				bind:ready={addressReady}
				bind:custom
			/>
		{/if}
		<div class="flex flex-col gap-1.5">
			<label for="create-stack-compose" class="text-sm font-medium">
				{m.stack_field_compose()}
			</label>
			<textarea
				id="create-stack-compose"
				class="input h-56 resize-y py-2 font-mono text-[13px] leading-[1.6]"
				spellcheck="false"
				aria-describedby="create-stack-compose-hint"
				bind:value={compose}></textarea>
			<p id="create-stack-compose-hint" class="text-xs text-ink-faint">
				{adopt
					? m.stack_adopt_compose_hint()
					: cloud
						? m.cloud_compose_hint()
						: m.stack_compose_hint()}
			</p>
		</div>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="create-stack-form"
			class="btn btn-primary"
			disabled={busy || !name || !!nameError || !compose.trim() || (cloud && !addressReady)}
		>
			{adopt ? m.stack_adopt() : m.stack_create()}
		</button>
	{/snippet}
</Modal>
