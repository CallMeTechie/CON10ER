<script lang="ts">
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { CloudHost } from '#lib/cloud.svelte.ts';
	import { backupWhen } from '#lib/cloudbackup.ts';
	import type { CloudHostStacks, CloudMoveKind } from '#lib/cloudmoves.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/** Starts a move: one stack, everything on a host, or a host that is gone. */
	let {
		open = $bindable(false),
		kind,
		host,
		hosts,
		ondone
	}: {
		open?: boolean;
		kind: CloudMoveKind;
		host?: CloudHost;
		/** All cloud hosts, to choose where a stack goes. */
		hosts: CloudHost[];
		ondone: () => void;
	} = $props();
	const id = $props.id();

	let data = $state<CloudHostStacks | undefined>();
	let stackId = $state('');
	let target = $state('');
	let empty = $state(false);
	let busy = $state(false);
	let failure = $state('');

	onOpen(
		() => open,
		() => {
			data = undefined;
			stackId = target = failure = '';
			empty = false;
			const envId = host?.environmentId;
			if (!envId) return;
			call(api.GET('/cloud/hosts/{envId}/stacks', { params: { path: { envId } } }))
				.then((d) => {
					if (host?.environmentId !== envId) return;
					data = d;
					stackId = d.stacks[0]?.id ?? '';
				})
				.catch((err) => (failure = errorMessage(err)));
		}
	);

	const name = $derived(host?.name ?? '');
	const chosen = $derived(data?.stacks.find((s) => s.id === stackId));
	const targets = $derived(
		hosts.filter(
			(h) =>
				h.environmentId !== host?.environmentId &&
				h.status === 'online' &&
				!h.drain &&
				h.stacks < h.maxStacks
		)
	);
	const without = $derived(data?.stacks.filter((s) => s.backup === 'none').length ?? 0);
	const nothing = $derived(!!data && !data.stacks.length && !data.looseVolumes);
	const ready = $derived(
		!!data &&
			(kind === 'stack' ? !!stackId : !nothing) &&
			(kind !== 'lost' || empty || without < (data?.stacks.length ?? 0))
	);

	const title = $derived(
		kind === 'stack'
			? m.cloud_mv_stack_title({ name })
			: kind === 'host'
				? m.cloud_mv_host_title({ name })
				: m.cloud_mv_lost_title({ name })
	);

	async function start() {
		if (!host) return;
		busy = true;
		failure = '';
		try {
			await call(
				api.POST('/cloud/moves', {
					body:
						kind === 'stack'
							? { kind, stackId, targetHostId: target || undefined }
							: {
									kind,
									hostId: host.environmentId,
									withoutBackup: kind === 'lost' ? empty : undefined
								}
				})
			);
			toasts.success(m.cloud_mv_started());
			open = false;
			ondone();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open {title} size="plan">
	<div class="flex flex-col gap-4">
		<p class="text-sm text-ink-muted">
			{kind === 'stack'
				? m.cloud_mv_stack_text()
				: kind === 'host'
					? m.cloud_mv_host_text()
					: m.cloud_mv_lost_text()}
		</p>
		{#if !data}
			{#if !failure}<Spinner label={m.common_loading()} />{/if}
		{:else if nothing || (kind === 'stack' && !data.stacks.length)}
			<Notice kind="info">{m.cloud_mv_nothing()}</Notice>
		{:else if kind === 'stack'}
			<div class="flex flex-col gap-1.5">
				<label for="{id}-s" class="text-[13px] font-semibold">{m.cloud_mv_which()}</label>
				<select id="{id}-s" class="input" bind:value={stackId}>
					{#each data.stacks as s (s.id)}
						<option value={s.id}>{s.name} · {s.customerName}</option>
					{/each}
				</select>
				{#if chosen?.with.length}
					<p class="text-xs text-ink-muted">
						{m.cloud_mv_with({ names: chosen.with.join(', ') })}
					</p>
				{/if}
			</div>
			<div class="flex flex-col gap-1.5">
				<label for="{id}-t" class="text-[13px] font-semibold">{m.cloud_mv_where()}</label>
				<select id="{id}-t" class="input" bind:value={target}>
					<option value="">{m.cloud_mv_auto()}</option>
					{#each targets as h (h.environmentId)}
						<option value={h.environmentId}>{h.name}</option>
					{/each}
				</select>
			</div>
		{:else if kind === 'host'}
			<p class="text-sm font-semibold">{m.cloud_mv_host_count({ count: data.stacks.length })}</p>
			{#if data.looseVolumes}
				<p class="text-sm">{m.cloud_mv_loose({ count: data.looseVolumes })}</p>
			{/if}
		{:else}
			<ul class="flex max-h-[38vh] flex-col gap-2 overflow-y-auto">
				{#each data.stacks as s (s.id)}
					<li class="rounded-lg border border-line px-3 py-2.5 text-sm">
						<span class="flex flex-wrap justify-between gap-x-3">
							<b class="min-w-0 font-semibold break-words">{s.name}</b>
							<span
								class={s.backup === 'none' ? 'font-semibold text-danger-ink' : 'text-ink-muted'}
							>
								{s.backup === 'none'
									? m.cloud_mv_backup_none()
									: s.backupAt
										? m.cloud_mv_backup_at({ when: backupWhen(s.backupAt) })
										: m.cloud_mv_backup_unneeded()}
							</span>
						</span>
						<span class="block text-xs break-words text-ink-muted">{s.customerName}</span>
					</li>
				{/each}
			</ul>
			{#if without}
				<label class="flex items-start gap-3 text-sm">
					<input type="checkbox" bind:checked={empty} class="mt-0.5 size-4 accent-brand-blue" />
					<span>
						{m.cloud_mv_empty_too()}
						<span class="block text-xs text-ink-muted">{m.cloud_mv_empty_too_hint()}</span>
					</span>
				</label>
			{/if}
			<Notice kind="warning">{m.cloud_mv_lost_back()}</Notice>
		{/if}
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-secondary text-ink" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="button"
			class="btn {kind === 'lost' ? 'btn-danger' : 'btn-primary'}"
			disabled={busy || !ready}
			onclick={start}
		>
			{kind === 'stack'
				? m.cloud_mv_start()
				: kind === 'host'
					? m.cloud_mv_host_do()
					: m.cloud_mv_lost_do()}
		</button>
	{/snippet}
</Modal>
