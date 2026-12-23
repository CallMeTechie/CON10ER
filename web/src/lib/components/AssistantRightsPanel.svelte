<script lang="ts">
	import { pickable } from '#lib/cloudenv.ts';
	import { Save } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		autonomyLevels,
		autonomyName,
		autonomyText,
		type AutonomyLevel
	} from '#lib/assistantautonomy.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const canManage = $derived(session.can('assistant:manage'));
	/** The highest level people may choose; read also limits connected programs. */
	let max = $state<AutonomyLevel>('auto');
	let limit = $state(false);
	let chosen = $state<string[]>([]);
	let hosts = $state<Environment[]>([]);
	let loaded = $state(false);
	let failure = $state('');
	let busy = $state(false);

	async function load() {
		try {
			const [s, envs] = await Promise.all([
				call(api.GET('/assistant/settings')),
				call(api.GET('/environments'))
			]);
			max = s.access === 'read' ? 'read' : s.maxAutonomy;
			chosen = [...s.environmentIds];
			limit = s.environmentIds.length > 0;
			hosts = pickable(envs);
			loaded = true;
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		if (canManage) void load();
	});

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (limit && chosen.length === 0) {
			failure = m.asst_rights_hosts_none();
			return;
		}
		busy = true;
		failure = '';
		try {
			const s = await call(
				api.PUT('/assistant/settings', {
					body: {
						access: max === 'read' ? 'read' : 'propose',
						maxAutonomy: max === 'read' ? undefined : max,
						environmentIds: limit ? chosen : []
					}
				})
			);
			max = s.access === 'read' ? 'read' : s.maxAutonomy;
			chosen = [...s.environmentIds];
			toasts.success(m.ai_settings_saved());
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<form
	class="card flex flex-col gap-4 p-5"
	onsubmit={save}
	aria-labelledby="asst-rights-title"
	novalidate
>
	<div>
		<h3 id="asst-rights-title" class="font-display text-base font-bold">{m.asst_rights_title()}</h3>
		<p class="mt-1 text-[13px] text-ink-muted">{m.asst_rights_intro()}</p>
	</div>
	{#if !canManage}
		<p class="text-[13px] text-ink-muted">{m.asst_rights_no_permission()}</p>
	{:else if !loaded && !failure}
		<Spinner label={m.common_loading()} />
	{:else}
		<fieldset class="flex flex-col gap-2">
			<legend class="sr-only">{m.asst_rights_title()}</legend>
			{#each autonomyLevels as l (l)}
				<label
					class="flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-2.5 {max === l
						? 'border-brand-blue bg-select'
						: 'border-line hover:border-line-strong'}"
				>
					<input
						type="radio"
						name="asst-max-autonomy"
						value={l}
						bind:group={max}
						class="mt-0.5 size-4 accent-brand-blue"
					/>
					<span>
						<span class="block text-[13px] font-semibold">
							{autonomyName(l)}{#if l === 'auto'}<span
									class="ml-1.5 text-xs font-normal text-ink-muted"
								>
									{m.asst_rights_default()}
								</span>{/if}
						</span>
						<span class="block text-xs text-ink-muted">{autonomyText(l)}</span>
					</span>
				</label>
			{/each}
		</fieldset>
		<label class="flex items-center gap-2 text-[13px] font-semibold">
			<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={limit} />
			{m.asst_rights_hosts()}
		</label>
		{#if limit}
			<div
				class="flex max-h-56 flex-col gap-1.5 overflow-auto pl-6"
				data-testid="asst-rights-hosts"
			>
				{#each hosts as h (h.id)}
					<label class="flex items-center gap-2 text-[13px]">
						<input
							type="checkbox"
							class="size-4 accent-brand-blue"
							value={h.id}
							bind:group={chosen}
						/>
						{h.name}
					</label>
				{:else}
					<p class="text-xs text-ink-muted">{m.asst_rights_hosts_empty()}</p>
				{/each}
			</div>
		{/if}
		<p class="text-xs text-ink-muted">{m.asst_rights_applies()}</p>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div>
			<button type="submit" class="btn btn-primary btn-sm" disabled={busy}>
				<Save class="size-3.5" aria-hidden="true" />{m.common_save()}
			</button>
		</div>
	{/if}
</form>
