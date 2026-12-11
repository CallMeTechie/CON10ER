<script lang="ts">
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import type { SwarmNetwork, SwarmPort, SwarmServiceDetail } from '#lib/swarm.ts';

	let {
		open = $bindable(false),
		envId,
		oncreated
	}: { open?: boolean; envId: string; oncreated: (d: SwarmServiceDetail) => void } = $props();

	const uid = $props.id();
	let name = $state('');
	let image = $state('');
	let mode = $state<'replicated' | 'global'>('replicated');
	let replicas = $state(1);
	let port = $state('');
	let env = $state('');
	let networks = $state<SwarmNetwork[]>([]);
	let chosen = $state<string[]>([]);
	let busy = $state(false);
	let failure = $state('');

	$effect(() => {
		if (!open) return;
		name = image = port = env = failure = '';
		mode = 'replicated';
		replicas = 1;
		chosen = [];
		call(api.GET('/environments/{envId}/swarm/networks', { params: { path: { envId } } }))
			.then((n) => (networks = n.filter((x) => !x.ingress)))
			.catch(() => (networks = []));
	});

	/** "8080:80", "80" or "8080:80/udp". */
	function parsePort(v: string): SwarmPort | undefined | null {
		const s = v.trim();
		if (!s) return undefined;
		const match = /^(?:(\d{1,5}):)?(\d{1,5})(?:\/(tcp|udp|sctp))?$/.exec(s);
		if (!match) return null;
		const target = Number(match[2]);
		const published = match[1] ? Number(match[1]) : target;
		return { target, published, protocol: match[3] ?? 'tcp', mode: 'ingress' };
	}

	const portValue = $derived(parsePort(port));
	const valid = $derived(!!name.trim() && !!image.trim() && portValue !== null);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!valid || busy) return;
		busy = true;
		failure = '';
		try {
			const d = await call(
				api.POST('/environments/{envId}/swarm/services', {
					params: { path: { envId } },
					body: {
						name: name.trim(),
						image: image.trim(),
						mode,
						replicas: mode === 'replicated' ? replicas : 1,
						ports: portValue ? [portValue] : undefined,
						env: env
							.split('\n')
							.map((l) => l.trim())
							.filter(Boolean),
						networks: chosen
					}
				})
			);
			toasts.success(m.swarm_created({ name: d.name }));
			open = false;
			oncreated(d);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.swarm_create_title()}
	description={m.swarm_create_description()}
	size="form"
>
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		<div class="grid gap-3 sm:grid-cols-2">
			<label class="flex flex-col gap-1.5">
				<span class="text-xs font-semibold text-ink-muted">{m.swarm_field_name()}</span>
				<input class="input" bind:value={name} maxlength={63} autocomplete="off" required />
			</label>
			<label class="flex flex-col gap-1.5">
				<span class="text-xs font-semibold text-ink-muted">{m.swarm_field_image()}</span>
				<input
					class="input font-mono text-[13px]"
					bind:value={image}
					placeholder="nginx:1.27-alpine"
					autocomplete="off"
					spellcheck="false"
					required
				/>
			</label>
		</div>
		<div class="grid gap-3 sm:grid-cols-2">
			<fieldset class="flex flex-col gap-1.5">
				<legend class="mb-1.5 text-xs font-semibold text-ink-muted">{m.swarm_field_mode()}</legend>
				<div class="inline-flex gap-0.5 self-start rounded-[9px] bg-[#f1f3f7] p-[3px]">
					{#each [['replicated', m.swarm_mode_replicated()], ['global', m.swarm_mode_global()]] as [v, label] (v)}
						<label
							class="h-8 cursor-pointer rounded-[7px] px-3.5 text-[13px] leading-8 {mode === v
								? 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
								: 'font-medium text-ink-muted'}"
						>
							<input type="radio" class="sr-only" value={v} bind:group={mode} />{label}
						</label>
					{/each}
				</div>
			</fieldset>
			{#if mode === 'replicated'}
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.swarm_field_replicas()}</span>
					<input class="input" type="number" min="0" max="1000" bind:value={replicas} />
				</label>
			{/if}
		</div>
		<label class="flex flex-col gap-1.5">
			<span class="text-xs font-semibold text-ink-muted">{m.swarm_field_port()}</span>
			<input
				class="input font-mono text-[13px]"
				bind:value={port}
				placeholder="8080:80"
				aria-invalid={portValue === null}
				autocomplete="off"
			/>
			<span class="text-xs {portValue === null ? 'text-danger-ink' : 'text-ink-muted'}">
				{portValue === null ? m.swarm_port_invalid() : m.swarm_field_port_hint()}
			</span>
		</label>
		<label class="flex flex-col gap-1.5">
			<span class="text-xs font-semibold text-ink-muted">{m.swarm_field_env()}</span>
			<textarea
				class="input h-auto min-h-20 py-2 font-mono text-[13px]"
				rows="3"
				bind:value={env}
				placeholder="TZ=Europe/Berlin"
				spellcheck="false"></textarea>
			<span class="text-xs text-ink-muted">{m.swarm_field_env_hint()}</span>
		</label>
		{#if networks.length}
			<fieldset class="flex flex-col gap-1.5">
				<legend class="mb-1.5 text-xs font-semibold text-ink-muted">
					{m.swarm_field_networks()}
				</legend>
				<div class="flex flex-wrap gap-x-4 gap-y-1.5">
					{#each networks as n (n.id)}
						<label class="flex items-center gap-2 text-sm">
							<input type="checkbox" value={n.name} bind:group={chosen} />{n.name}
						</label>
					{/each}
				</div>
			</fieldset>
		{/if}
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={!valid || busy}>
			{m.swarm_create_submit()}
		</button>
	{/snippet}
</Modal>
