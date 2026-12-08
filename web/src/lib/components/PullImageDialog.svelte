<script lang="ts">
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		envId,
		hostName,
		onpulled
	}: {
		open?: boolean;
		envId: string;
		hostName: string;
		onpulled: () => void;
	} = $props();

	let image = $state('');
	let busy = $state(false);
	let failure = $state('');

	$effect(() => {
		if (open && !busy) {
			image = '';
			failure = '';
		}
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		const ref = image.trim();
		if (!ref) return;
		busy = true;
		failure = '';
		try {
			const res = await call(
				api.POST('/environments/{envId}/images/pull', {
					params: { path: { envId } },
					body: { image: ref }
				})
			);
			toasts.success(m.image_pulled({ image: res.image }), res.status);
			open = false;
			onpulled();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.image_pull_title()}
	description={m.image_pull_description({ host: hostName })}
>
	<form id="pull-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error" title={m.image_pull_failed()}>{failure}</Notice>{/if}
		<Field
			label={m.image_field_reference()}
			hint={m.image_reference_hint()}
			placeholder="nginx:1.27-alpine"
			bind:value={image}
			readonly={busy}
			autocomplete="off"
			autocapitalize="none"
			spellcheck={false}
			required
		/>
		{#if busy}
			<Spinner label={m.image_pulling({ image: image.trim() })} />
			<p class="text-xs text-ink-faint">{m.image_pulling_hint()}</p>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{busy ? m.image_pull_background() : m.common_cancel()}
		</button>
		<button type="submit" form="pull-form" class="btn btn-primary" disabled={busy || !image.trim()}>
			{m.image_pull()}
		</button>
	{/snippet}
</Modal>
