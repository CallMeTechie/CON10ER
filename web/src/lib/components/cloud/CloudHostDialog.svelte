<script lang="ts">
	import Field from '../Field.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage, ApiFailure } from '#lib/api/client.ts';
	import type { CloudHost, CloudHostCheck, CloudHostOverview } from '#lib/cloud.svelte.ts';
	import { cloudMessageText } from '#lib/cloudmessages.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/** Makes a host of the operator a cloud host after a check, or changes its number of places. */
	let {
		open = $bindable(false),
		host,
		candidates,
		preselect,
		onsetup,
		ondone
	}: {
		open?: boolean;
		/** Set: only the number of places changes. */
		host?: CloudHost;
		candidates: CloudHostOverview['candidates'];
		/** The host to choose first, e.g. one that was just set up. */
		preselect?: string;
		/** Opens the dialog for a new server. */
		onsetup: () => void;
		ondone: () => void;
	} = $props();
	const id = $props.id();

	let envId = $state('');
	let max = $state('50');
	let check = $state<CloudHostCheck | undefined>();
	let checking = $state(false);
	let again = $state(0);
	let busy = $state(false);
	let failure = $state('');

	onOpen(
		() => open,
		() => {
			const online = candidates.filter((c) => c.status === 'online');
			const first = online.find((c) => c.environmentId === preselect) ?? online[0];
			envId = host ? '' : (first?.environmentId ?? '');
			max = String(host?.maxStacks ?? 50);
			failure = '';
		}
	);

	$effect(() => {
		void again;
		check = undefined;
		if (!open || host || !envId) return;
		let gone = false;
		checking = true;
		failure = '';
		call(api.GET('/cloud/hosts/check', { params: { query: { environmentId: envId } } }))
			.then((c) => {
				if (!gone) check = c;
			})
			.catch((err) => {
				if (!gone) failure = errorMessage(err);
			})
			.finally(() => {
				if (!gone) checking = false;
			});
		return () => (gone = true);
	});

	const n = $derived(Number(max));
	const maxOk = $derived(Number.isInteger(n) && n >= 1 && n <= 5000);

	async function save() {
		busy = true;
		failure = '';
		try {
			if (host) {
				await call(
					api.PATCH('/cloud/hosts/{envId}', {
						params: { path: { envId: host.environmentId } },
						body: { maxStacks: n }
					})
				);
				toasts.success(m.cloud_ch_saved({ name: host.name }));
			} else {
				const h = await call(
					api.POST('/cloud/hosts', { body: { environmentId: envId, maxStacks: n } })
				);
				toasts.success(m.cloud_ch_added({ name: h.name }));
			}
			open = false;
			ondone();
		} catch (err) {
			// The check says in the language of the interface what is missing now.
			if (err instanceof ApiFailure && err.code === 'cloud_host_unfit') again++;
			else failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={host ? m.cloud_ch_places_title({ name: host.name }) : m.cloud_ch_add_title()}
	description={host ? undefined : m.cloud_ch_add_text()}
	size="plan"
>
	<form
		id="{id}-f"
		class="flex flex-col gap-4"
		onsubmit={(e) => {
			e.preventDefault();
			void save();
		}}
	>
		{#if !host}
			{#if candidates.length === 0}
				<Notice kind="info">
					{m.cloud_ch_no_candidates()}
					<button type="button" class="font-semibold text-brand-blue underline" onclick={onsetup}>
						{m.cloud_ch_new_title()}
					</button>
				</Notice>
			{:else}
				<div class="flex flex-col gap-1.5">
					<label for="{id}-e" class="text-sm font-medium">{m.containers_host()}</label>
					<select id="{id}-e" class="input" bind:value={envId}>
						<option value="" disabled>{m.cloud_ch_choose()}</option>
						{#each candidates as c (c.environmentId)}
							<option value={c.environmentId} disabled={c.status !== 'online'}>
								{c.name}{c.status === 'online' ? '' : ` · ${m.env_offline()}`}
							</option>
						{/each}
					</select>
					<p class="text-xs text-ink-faint">{m.cloud_ch_candidates_hint()}</p>
				</div>
				{#if checking}
					<Spinner label={m.cloud_ch_checking()} />
				{:else if check}
					{#if check.ok}
						<Notice kind="success" title={m.cloud_ch_check_ok()}>
							{check.isolation === 'runsc' ? m.cloud_ch_iso_runsc() : m.cloud_ch_iso_userns()}
						</Notice>
					{:else}
						<Notice kind="error" title={m.cloud_ch_check_bad()}>
							<ul class="list-disc pl-5">
								{#each check.problems as p, i (i)}<li>
										{cloudMessageText(check.problemDetails?.[i], p)}
									</li>{/each}
							</ul>
							<button
								type="button"
								class="mt-2 font-semibold text-brand-blue hover:underline"
								onclick={() => again++}
							>
								{m.cloud_ch_check_again()}
							</button>
						</Notice>
					{/if}
					{#if check.hints.length}
						<Notice kind="info" title={m.cloud_ch_hints()}>
							<ul class="list-disc pl-5">
								{#each check.hints as h, i (i)}<li>
										{cloudMessageText(check.hintDetails?.[i], h)}
									</li>{/each}
							</ul>
						</Notice>
					{/if}
				{/if}
			{/if}
		{/if}
		<Field
			label={m.cloud_ch_max()}
			hint={m.cloud_ch_max_hint()}
			error={maxOk ? undefined : m.cloud_ch_max_bad()}
			type="number"
			min={1}
			max={5000}
			bind:value={max}
		/>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-secondary text-ink" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{id}-f"
			class="btn btn-primary"
			disabled={busy || !maxOk || (!host && !check?.ok)}
		>
			{host ? m.common_save() : m.hosts_add()}
		</button>
	{/snippet}
</Modal>
