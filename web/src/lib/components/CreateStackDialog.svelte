<script lang="ts">
	import { goto } from '$app/navigation';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { DEFAULT_COMPOSE, STACK_NAME_RE, stackHref } from '#lib/stacks.ts';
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
	const nameError = $derived(
		touched && name && !STACK_NAME_RE.test(name) ? m.stack_name_invalid() : undefined
	);

	onOpen(
		() => open,
		() => {
			name = adoptName ?? '';
			compose = DEFAULT_COMPOSE;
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
					body: { name, compose, adopt: adopt || undefined }
				})
			);
			toasts.success(adopt ? m.stack_adopted({ name }) : m.stack_created({ name }));
			open = false;
			if (stack.id) {
				const href = stackHref(stack.id);
				await goto(openTab ? `${href}?tab=${encodeURIComponent(openTab)}` : href);
			}
		} catch (err) {
			failure = errorMessage(err);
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
				{adopt ? m.stack_adopt_compose_hint() : m.stack_compose_hint()}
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
			disabled={busy || !name || !!nameError || !compose.trim()}
		>
			{adopt ? m.stack_adopt() : m.stack_create()}
		</button>
	{/snippet}
</Modal>
