<script lang="ts">
	import { ArrowLeftRight, Eye, EyeOff, FileText, KeyRound } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { varInputId, type StackVariable, type VarPlace } from '#lib/stackvars.ts';
	import { m } from '#lib/i18n.ts';

	let {
		kind,
		vars,
		canWrite,
		onswitch,
		onsave
	}: {
		/** Tab the box is shown in: secrets (masked values) or .env. */
		kind: VarPlace;
		/** Missing variables whose value belongs here. */
		vars: StackVariable[];
		canWrite: boolean;
		/** Move a variable to the other tab. */
		onswitch: (name: string, to: VarPlace) => void;
		/** Store the filled-in values; throws on failure. */
		onsave: (values: { name: string; value: string }[]) => Promise<void>;
	} = $props();

	let values = $state<Record<string, string>>({});
	let shown = $state<Record<string, boolean>>({});
	let busy = $state(false);
	let failure = $state('');

	const filled = $derived(vars.filter((v) => (values[v.name] ?? '') !== ''));
	const other: VarPlace = $derived(kind === 'secret' ? 'env' : 'secret');

	async function saveAll(e: SubmitEvent) {
		e.preventDefault();
		if (!filled.length || busy) return;
		busy = true;
		failure = '';
		try {
			await onsave(filled.map((v) => ({ name: v.name, value: values[v.name] ?? '' })));
			for (const v of filled) {
				delete values[v.name];
				delete shown[v.name];
			}
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

{#if vars.length}
	<section
		class="card flex flex-col gap-3 border-[#f6ddb0] p-[18px]"
		aria-labelledby="expvars-{kind}-h"
	>
		<div class="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
			<h2 id="expvars-{kind}-h" class="font-display text-base font-bold">
				{m.v041_expected_title()}
			</h2>
			<p class="text-[13px] text-ink-muted">
				{kind === 'secret' ? m.v041_expected_hint_secret() : m.v041_expected_hint_env()}
			</p>
		</div>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<form class="flex flex-col gap-2" onsubmit={saveAll} novalidate>
			{#each vars as v (v.name)}
				{@const id = varInputId(v.name)}
				<div
					class="grid items-center gap-x-3 gap-y-1.5 rounded-lg border border-line px-3 py-2 md:grid-cols-[minmax(180px,260px)_minmax(0,1fr)_auto]"
				>
					<label for={id} class="flex min-w-0 items-center gap-2">
						{#if kind === 'secret'}
							<KeyRound class="size-3.5 shrink-0 text-ink-faint" aria-hidden="true" />
						{:else}
							<FileText class="size-3.5 shrink-0 text-ink-faint" aria-hidden="true" />
						{/if}
						<span class="truncate font-mono text-[13px] font-semibold" title={v.name}>
							{v.name}
						</span>
						{#if v.required}
							<span
								class="rounded bg-chip-error px-1.5 text-[11px] font-semibold text-danger-ink"
								title={m.v041_required_hint()}
							>
								{m.v041_required()}
							</span>
						{/if}
					</label>
					<div class="flex min-w-0 items-center gap-1.5">
						<input
							{id}
							class="input h-9 min-w-0 flex-1 font-mono text-[13px]"
							type={kind === 'secret' && !shown[v.name] ? 'password' : 'text'}
							autocomplete={kind === 'secret' ? 'new-password' : 'off'}
							spellcheck="false"
							placeholder={m.v041_value_placeholder()}
							disabled={!canWrite}
							bind:value={values[v.name]}
						/>
						{#if kind === 'secret'}
							<button
								type="button"
								class="btn btn-ghost size-9 shrink-0 p-0"
								aria-pressed={!!shown[v.name]}
								aria-label={shown[v.name]
									? m.v041_hide_value({ name: v.name })
									: m.v041_show_value({ name: v.name })}
								title={shown[v.name] ? m.v041_hide() : m.v041_show()}
								disabled={!canWrite}
								onclick={() => (shown[v.name] = !shown[v.name])}
							>
								{#if shown[v.name]}
									<EyeOff class="size-4" aria-hidden="true" />
								{:else}
									<Eye class="size-4" aria-hidden="true" />
								{/if}
							</button>
						{/if}
					</div>
					{#if canWrite}
						<button
							type="button"
							class="inline-flex items-center gap-1.5 justify-self-start text-xs font-semibold text-brand-blue hover:underline"
							onclick={() => onswitch(v.name, other)}
						>
							<ArrowLeftRight class="size-3.5" aria-hidden="true" />
							{other === 'env' ? m.v041_move_env() : m.v041_move_secret()}
							<span class="sr-only">: {v.name}</span>
						</button>
					{/if}
				</div>
			{/each}
			{#if canWrite}
				<div class="flex flex-wrap items-center justify-end gap-3 pt-1">
					<span class="text-xs text-ink-faint">
						{m.v041_filled({ filled: filled.length, total: vars.length })}
					</span>
					<button type="submit" class="btn btn-primary btn-sm" disabled={!filled.length || busy}>
						{m.v041_save_all()}
					</button>
				</div>
			{:else}
				<p class="text-[13px] text-ink-muted">{m.v041_read_only()}</p>
			{/if}
		</form>
	</section>
{/if}
