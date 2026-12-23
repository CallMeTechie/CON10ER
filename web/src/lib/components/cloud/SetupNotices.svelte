<script lang="ts">
	import StackEntryCard from './StackEntryCard.svelte';
	import { api, call, type StackSummary } from '#lib/api/client.ts';
	import { CLOUD_ID } from '#lib/cloudenv.ts';
	import { usePolling } from '#lib/polling.svelte.ts';

	/** Start page: apps in CON10ER Cloud that still wait for the account of their owner. */
	let waiting = $state<StackSummary[]>([]);
	const refresh = usePolling(async () => {
		const list = await call(
			api.GET('/environments/{envId}/stacks', {
				params: { path: { envId: CLOUD_ID } }
			})
		).catch(() => undefined);
		if (list) waiting = list.filter((s) => s.id && s.setupApp && !s.hold);
	}, 30_000);
</script>

{#each waiting as s (s.id)}
	<StackEntryCard
		look="setup"
		link
		stackId={s.id ?? ''}
		stackName={s.name}
		environmentId={s.environmentId}
		reload={s.status}
		ondecided={() => void refresh()}
	/>
{/each}
