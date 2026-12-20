<script lang="ts">
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type ScanModuleQuote,
		type StackSummary
	} from '#lib/api/client.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { euro, moduleName } from '#lib/scanmods.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Starts a scan of a module. The price of a paid scan is shown before it starts and sent
	 * along (`acceptPriceCents`), so a changed price is refused instead of billed.
	 */
	let {
		open = $bindable(false),
		module,
		environments,
		preset = {},
		onstarted
	}: {
		open?: boolean;
		module: string;
		environments: Environment[];
		preset?: { envId?: string; stackId?: string; image?: string };
		onstarted?: () => void;
	} = $props();

	const uid = $props.id();
	let envId = $state('');
	let target = $state<'stack' | 'image' | 'all'>('stack');
	let stackId = $state('');
	let image = $state('');
	let stacks = $state<StackSummary[]>([]);
	let quote = $state<ScanModuleQuote | undefined>();
	let busy = $state(false);
	let failure = $state('');

	// The Kubernetes check runs on clusters, every other module on Docker hosts.
	const docker = $derived(
		environments.filter((e) =>
			module === 'kubernetes' ? e.runtime === 'kubernetes' : e.runtime !== 'kubernetes'
		)
	);
	const needsStack = $derived(module === 'config');
	const hostOnly = $derived(module === 'host' || module === 'kubernetes');

	onOpen(
		() => open,
		() => {
			envId = preset.envId ?? docker[0]?.id ?? '';
			stackId = preset.stackId ?? '';
			image = preset.image ?? '';
			target = preset.image ? 'image' : module === 'images' ? 'all' : 'stack';
			failure = '';
			quote = undefined;
		}
	);

	// Stacks of the chosen host.
	$effect(() => {
		const id = envId;
		if (!open || !id || hostOnly || module === 'images') return;
		void call(api.GET('/environments/{envId}/stacks', { params: { path: { envId: id } } }))
			.then((list) => {
				stacks = list;
				if (!stackId || !list.some((s) => s.id === stackId)) stackId = list[0]?.id ?? '';
			})
			.catch(() => (stacks = []));
	});

	// Price of this scan.
	$effect(() => {
		const id = envId;
		const sid = target === 'stack' ? stackId : '';
		if (!open || !id || module === 'images') return;
		void call(
			api.GET('/scan-modules/{module}/quote', {
				params: {
					path: { module: module as 'secrets' },
					query: { environmentId: id, stackId: sid || undefined }
				}
			})
		)
			.then((q) => (quote = q))
			.catch(() => (quote = undefined));
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		failure = '';
		busy = true;
		try {
			if (module === 'images') {
				if (target === 'image') {
					await call(
						api.POST('/environments/{envId}/scans', {
							params: { path: { envId } },
							body: { image: image.trim() }
						})
					);
				} else {
					await call(
						api.POST('/jobs', {
							body: { type: 'scan', environmentId: envId, target: { allImages: true } }
						})
					);
				}
			} else {
				await call(
					api.POST('/scan-modules/{module}/scans', {
						params: { path: { module: module as 'secrets' } },
						body: {
							environmentId: envId,
							stackId: !hostOnly && target === 'stack' ? stackId || undefined : undefined,
							image: target === 'image' ? image.trim() : undefined,
							acceptPriceCents: quote?.billable ? quote.priceCents : undefined
						}
					})
				);
			}
			toasts.success(m.sm_scan_started({ module: moduleName(module) }));
			open = false;
			onstarted?.();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.sm_scan_title({ module: moduleName(module) })} size="md">
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={submit}>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">
				{module === 'kubernetes' ? m.k8x_cluster() : m.sm_scan_host()}
			</span>
			<select class="input" bind:value={envId} required>
				{#each docker as e (e.id)}<option value={e.id}>{e.name}</option>{/each}
			</select>
		</label>
		{#if !hostOnly}
			{#if !needsStack}
				<fieldset class="flex flex-wrap gap-4 text-sm">
					<legend class="mb-1.5 font-medium">{m.sm_scan_target()}</legend>
					{#if module === 'images'}
						<label class="flex items-center gap-2">
							<input type="radio" bind:group={target} value="all" />{m.sm_scan_all_images()}
						</label>
					{:else}
						<label class="flex items-center gap-2">
							<input type="radio" bind:group={target} value="stack" />{m.sm_scan_stack()}
						</label>
					{/if}
					<label class="flex items-center gap-2">
						<input type="radio" bind:group={target} value="image" />{m.sm_scan_image()}
					</label>
				</fieldset>
			{/if}
			{#if target === 'stack' || needsStack}
				<label class="flex flex-col gap-1.5 text-sm">
					<span class="font-medium">{m.sm_scan_stack()}</span>
					<select class="input" bind:value={stackId} required>
						{#each stacks as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
					</select>
				</label>
			{:else if target === 'image'}
				<label class="flex flex-col gap-1.5 text-sm">
					<span class="font-medium">{m.sm_scan_image()}</span>
					<input
						class="input font-mono"
						bind:value={image}
						required
						placeholder="nextcloud:30.0.4-apache"
						autocomplete="off"
					/>
				</label>
			{/if}
		{/if}
		{#if quote}
			{#if !quote.allowed}
				<Notice kind="warning">{quote.message}</Notice>
			{:else}
				<p class="rounded-lg border border-line-soft bg-[#f8fafc] px-3 py-2.5 text-sm">
					{#if quote.free}
						{m.sm_scan_free()}
					{:else if quote.billable}
						{m.sm_scan_price({ price: euro(quote.priceCents) })}
					{:else}
						{m.sm_scan_included()}
					{/if}
					{#if quote.remaining >= 0}
						<span class="text-ink-faint"> · {m.sm_scan_quota({ n: quote.remaining })}</span>
					{/if}
				</p>
			{/if}
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{uid}-form"
			class="btn btn-primary"
			disabled={busy || !envId || (module !== 'images' && quote !== undefined && !quote.allowed)}
		>
			{quote?.billable
				? m.sm_scan_start_price({ price: euro(quote.priceCents) })
				: m.sm_scan_start()}
		</button>
	{/snippet}
</Modal>
