<script lang="ts">
	import type { Environment } from '#lib/api/client.ts';
	import { shownEnvironments } from '#lib/cloudenv.ts';
	import { envStatusLabel } from '#lib/environments.ts';
	import { m } from '#lib/i18n.ts';

	let {
		environments,
		value,
		onpick
	}: {
		environments: Environment[] | undefined;
		value: string;
		onpick: (envId: string) => void;
	} = $props();

	// CON10ER Cloud is one entry, however many places the customer has there.
	const shown = $derived(shownEnvironments(environments ?? []));
</script>

<!-- Hosts that are offline or still pending cannot be selected. -->
{#if shown.length > 1}
	<label class="flex items-center gap-2 text-sm">
		<span class="font-medium">{m.containers_host()}</span>
		<select class="input h-9 w-auto" {value} onchange={(e) => onpick(e.currentTarget.value)}>
			{#each shown as e (e.id)}
				<option value={e.id} disabled={e.status !== 'online' && e.id !== value}>
					{e.name}{e.status !== 'online' ? ` (${envStatusLabel(e)})` : ''}
				</option>
			{/each}
		</select>
	</label>
	{#if shown.some((e) => e.status !== 'online')}
		<span class="text-xs text-ink-faint">{m.containers_host_unavailable_hint()}</span>
	{/if}
{/if}
