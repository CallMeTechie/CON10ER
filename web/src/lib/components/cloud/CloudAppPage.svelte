<script lang="ts">
	import Notice from '../Notice.svelte';
	import PageHeader from '../PageHeader.svelte';
	import Spinner from '../Spinner.svelte';
	import CloudAppForm from './CloudAppForm.svelte';
	import { api, call, errorMessage, type Environment, type StackSummary } from '#lib/api/client.ts';
	import type { AppSummary } from '#lib/apps.ts';
	import { limitReached, workspace } from '#lib/cloud.svelte.ts';
	import { CLOUD_ID } from '#lib/cloudenv.ts';
	import { m } from '#lib/i18n.ts';

	/** "Stack starten" with a chosen app. */
	let { app }: { app: AppSummary } = $props();

	let environments = $state<Environment[]>([]);
	let stacks = $state<StackSummary[]>([]);
	let loaded = $state(false);
	let failure = $state('');
	const ws = $derived(workspace.value);

	$effect(() => {
		void Promise.all([
			call(api.GET('/environments')),
			// Without rights for the whole workspace there is no list; the server checks the name.
			call(
				api.GET('/environments/{envId}/stacks', { params: { path: { envId: CLOUD_ID } } })
			).catch(() => []),
			workspace.refresh()
		])
			.then(([e, s]) => {
				environments = e;
				stacks = s;
				loaded = true;
			})
			.catch((err) => (failure = errorMessage(err)));
	});

	const subtitle = $derived.by(() => {
		if (!ws || limitReached(ws, 'stacks')) return undefined;
		const next = ws.usage.stacks + 1;
		return ws.limits.stacks < 0
			? undefined
			: m.cloud_new_text({ used: next, limit: ws.limits.stacks });
	});
</script>

<div class="flex flex-col gap-5">
	<PageHeader title={m.cloud_new()} {subtitle} />
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if ws && loaded}
		<CloudAppForm {app} {ws} {stacks} {environments} />
	{:else if !failure}
		<Spinner label={m.common_loading()} />
	{/if}
</div>
