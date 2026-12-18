<script lang="ts">
	import { Check, EyeOff, Info, Layers, RefreshCw } from '@lucide/svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { formatHint, isSshKind, type VaultEntry, type VaultReferences } from '#lib/vault.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import '#lib/vault.css';

	let {
		open = $bindable(false),
		entry,
		refs,
		ondone
	}: {
		open?: boolean;
		entry: VaultEntry;
		refs: VaultReferences | undefined;
		ondone: () => void;
	} = $props();

	const id = $props.id();
	let value = $state('');
	let reveal = $state(false);
	let expires = $state('');
	let chosen = $state<Record<string, boolean>>({});
	let busy = $state(false);
	let failure = $state('');

	/** One line per stack (a stack may use the entry in several secrets). */
	const stacks = $derived.by(() => {
		const out = new Map<
			string,
			{
				id: string;
				name: string;
				env: string;
				services: Set<string>;
				secrets: string[];
				running: boolean;
				deployed: boolean;
				envId: string;
			}
		>();
		for (const r of refs?.secrets ?? []) {
			let s = out.get(r.stackId);
			if (!s) {
				s = {
					id: r.stackId,
					name: r.stackName,
					env: r.environmentName,
					envId: r.environmentId,
					services: new Set(),
					secrets: [],
					running: r.running,
					deployed: r.deployed
				};
				out.set(r.stackId, s);
			}
			r.services.forEach((x) => s!.services.add(x));
			s.secrets.push(r.secretName);
		}
		return [...out.values()];
	});
	function stackLine(s: { env: string; services: Set<string>; secrets: string[] }): string {
		const svc = [...s.services].sort();
		return [
			s.env,
			svc.length === 1
				? m.v050_rotate_service({ name: svc[0] ?? '' })
				: svc.length
					? m.v050_rotate_services({ list: svc.join(', ') })
					: '',
			m.v050_rotate_secret({ list: s.secrets.join(', ') })
		]
			.filter(Boolean)
			.join(' · ');
	}
	const restartable = $derived(
		stacks.filter((s) => s.deployed && session.canEnv('stack:deploy', s.envId))
	);
	const selected = $derived(restartable.filter((s) => chosen[s.id]));
	const allChosen = $derived(restartable.length > 0 && selected.length === restartable.length);
	const hint = $derived(value ? formatHint(value) : undefined);
	const ssh = $derived(isSshKind(entry.kind, entry.authMode));

	onOpen(
		() => open,
		() => {
			value = '';
			reveal = false;
			failure = '';
			expires = '';
			chosen = Object.fromEntries(restartable.filter((s) => s.running).map((s) => [s.id, true]));
		}
	);

	async function save(restart: boolean) {
		busy = true;
		failure = '';
		try {
			const res = await call(
				api.POST('/vault/{entryId}/rotate', {
					params: { path: { entryId: entry.id } },
					body: {
						value,
						...(expires ? { expiresAt: new Date(expires + 'T23:59:59').toISOString() } : {}),
						restartStacks: restart ? selected.map((s) => s.id) : []
					}
				})
			);
			const failed = res.restarts.filter((r) => r.error);
			if (failed.length)
				toasts.error(
					m.v050_rotate_restart_failed(),
					failed.map((r) => `${r.stackName}: ${r.error}`).join('\n')
				);
			else if (res.restarts.length)
				toasts.success(m.v050_rotate_done_restart({ count: res.restarts.length }));
			else toasts.success(m.v050_rotate_done());
			value = '';
			open = false;
			ondone();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.v050_rotate_title({ name: entry.name })} size="lg">
	<div class="flex flex-col gap-5">
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div class="flex items-center gap-2.5">
			<span class="vt-step">1</span><b class="text-[13px]" id="{id}-v">{m.v050_rotate_step1()}</b>
		</div>
		<div class="-mt-2 ml-9 flex flex-col gap-2">
			{#if ssh}
				<textarea
					class="input h-28 resize-y py-2 font-mono text-[12.5px]"
					bind:value
					aria-labelledby="{id}-v"
					spellcheck="false"></textarea>
			{:else}
				<div class="relative">
					<input
						class="input pr-28 font-mono"
						type={reveal ? 'text' : 'password'}
						bind:value
						aria-labelledby="{id}-v"
						autocomplete="new-password"
						spellcheck="false"
					/>
					<button
						type="button"
						class="absolute top-1/2 right-3 flex -translate-y-1/2 items-center gap-1.5 text-xs text-[#6b7488]"
						onclick={() => (reveal = !reveal)}
						aria-pressed={reveal}
					>
						<EyeOff class="size-[15px]" aria-hidden="true" />{reveal
							? m.v050_form_shown()
							: m.v050_form_hidden()}
					</button>
				</div>
			{/if}
			<div class="mt-1 flex flex-wrap items-center gap-4">
				<label class="flex items-center gap-1.5 text-[13px] font-medium text-ink-muted">
					{m.v050_rotate_expires()}
					<input class="input h-8 w-auto text-[13px]" type="date" bind:value={expires} />
				</label>
				{#if hint}
					<span class="flex items-center gap-1.5 text-[13px] text-[#166534]">
						<Check class="size-3.5" aria-hidden="true" />{hint}
					</span>
				{/if}
			</div>
		</div>

		<div class="flex flex-wrap items-center gap-2.5">
			<span class="vt-step">2</span>
			<b class="text-[13px]">{m.v050_rotate_step2()}</b>
			{#if stacks.length}<span class="text-xs text-[#6b7488]">
					{m.v050_rotate_step2_hint()}
				</span>{/if}
		</div>
		{#if stacks.length}
			<div class="card -mt-2 ml-9 overflow-hidden">
				<label
					class="flex items-center gap-3 bg-[#f8fafc] px-3.5 py-2.5 text-xs font-semibold tracking-[.05em] text-ink-muted uppercase"
				>
					<input
						type="checkbox"
						class="size-4 accent-brand-blue"
						checked={allChosen}
						disabled={!restartable.length}
						onchange={(ev) => {
							const on = (ev.currentTarget as HTMLInputElement).checked;
							chosen = Object.fromEntries(restartable.map((s) => [s.id, on]));
						}}
					/>
					{m.v050_rotate_restart_col()}
					<span class="ml-auto">{m.v050_rotate_state_col()}</span>
				</label>
				{#each stacks as s (s.id)}
					{@const can = restartable.includes(s)}
					<label class="flex items-center gap-3 border-t border-line-soft px-3.5 py-3">
						<input
							type="checkbox"
							class="size-4 accent-brand-blue"
							bind:checked={chosen[s.id]}
							disabled={!can}
						/>
						<span class="vt-kt vt-k-neutral size-7">
							<Layers class="size-[15px]" aria-hidden="true" />
						</span>
						<span class="flex grow flex-col gap-1">
							<b class="text-[13px]">{s.name}</b>
							<span class="text-xs text-[#6b7488]">
								{stackLine(s)}
							</span>
						</span>
						<span class="text-right text-xs text-ink-muted">
							{!s.deployed
								? m.v050_rotate_not_deployed()
								: s.running
									? m.v050_rotate_running()
									: m.v050_rotate_stopped()}
						</span>
					</label>
				{/each}
			</div>
			<div class="vt-info ml-9">
				<Info class="mt-0.5 size-4 shrink-0 text-[#075985]" aria-hidden="true" />
				<span>{m.v050_rotate_info()}</span>
			</div>
		{:else}
			<p class="-mt-2 ml-9 text-[13px] text-ink-muted">
				{refs?.gitSources.length
					? m.v050_rotate_git_only({ count: refs.gitSources.length })
					: refs?.imagePulls
						? m.v050_rotate_pulls_only()
						: m.v050_rotate_nothing()}
			</p>
		{/if}
	</div>
	{#snippet footer()}
		<button
			type="button"
			class="btn btn-neutral h-[38px] font-semibold"
			onclick={() => (open = false)}
		>
			{m.common_cancel()}
		</button>
		{#if stacks.length}
			<button
				type="button"
				class="btn btn-neutral h-[38px] font-semibold"
				disabled={busy || !value}
				onclick={() => save(false)}
			>
				{m.v050_rotate_save_only()}
			</button>
			<button
				type="button"
				class="btn btn-primary h-[38px]"
				disabled={busy || !value || !selected.length}
				onclick={() => save(true)}
			>
				<RefreshCw class="size-4" aria-hidden="true" />{m.v050_rotate_save_restart()}
			</button>
		{:else}
			<button
				type="button"
				class="btn btn-primary h-[38px]"
				disabled={busy || !value}
				onclick={() => save(false)}
			>
				{m.v050_rotate_save()}
			</button>
		{/if}
	{/snippet}
</Modal>
