<script lang="ts">
	import HostEnrollPanel from '../HostEnrollPanel.svelte';
	import Modal from '../Modal.svelte';
	import { api, call, type Environment } from '#lib/api/client.ts';
	import type { CloudHostOverview } from '#lib/cloud.svelte.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** Turns an empty Linux server into a cloud host with one command and waits until it is connected. */
	let {
		open = $bindable(false),
		candidates,
		onchange,
		onconnected
	}: {
		open?: boolean;
		candidates: CloudHostOverview['candidates'];
		/** The list of hosts may have changed. */
		onchange: () => void;
		onconnected: (env: Environment) => void;
	} = $props();

	let target = $state<Environment | undefined>();
	let waiting = $state<Environment[]>([]);
	let started = $state(false);

	// Hosts created here before that never connected: their command can be shown again.
	onOpen(
		() => open,
		() => {
			target = undefined;
			started = false;
			waiting = [];
			void load();
		}
	);
	async function load() {
		if (!candidates.some((c) => c.status === 'offline')) return;
		try {
			const ids = new Set(candidates.map((c) => c.environmentId));
			const all = await call(api.GET('/environments'));
			waiting = all.filter((e) => e.status === 'pending' && ids.has(e.id));
		} catch {
			// Only a shortcut; a new host works without it.
		}
	}
</script>

<Modal bind:open title={m.cloud_ch_new_title()} description={m.cloud_ch_new_text()} size="lg">
	{#if open}
		{#if waiting.length && !started}
			<div class="mb-5 flex flex-col gap-1.5 text-[13px]">
				<p class="text-ink-muted">{m.cloud_ch_new_waiting()}</p>
				<ul class="flex flex-col gap-1.5">
					{#each waiting as e (e.id)}
						<li class="flex items-center justify-between gap-3">
							<span class="min-w-0 truncate font-semibold">{e.name}</span>
							<button
								type="button"
								class="btn btn-secondary btn-sm shrink-0 text-ink"
								onclick={() => {
									target = e;
									started = true;
								}}
							>
								{m.cloud_ch_new_show()}
							</button>
						</li>
					{/each}
				</ul>
			</div>
		{/if}
		<HostEnrollPanel
			cloudHost
			{target}
			onchange={() => {
				started = true;
				onchange();
			}}
			{onconnected}
			onreset={() => (open = false)}
		/>
	{/if}
</Modal>
